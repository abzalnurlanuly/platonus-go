package platonus

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const authPath = "/rest/api/mobile/authentication"
const qrPath = "/rest/mobile/qr-code"
const maxResponseBytes = 256 * 1024
const maxProfileBytes = 2 * 1024 * 1024
const maxDiagnosticResponseBytes = 8 * 1024

var sharedRoots struct {
	sync.Once
	pool *x509.CertPool
	err  error
}

func certificateBundle(filename string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(filename)
	if err != nil {
		return nil, errors.New("trusted certificate bundle unavailable")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("trusted certificate bundle invalid")
	}
	return pool, nil
}
func platformRoots() (*x509.CertPool, error) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return x509.SystemCertPool()
	}
	for _, path := range []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/pki/tls/certs/ca-bundle.crt",
		"/etc/ssl/ca-bundle.pem",
		"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
		"/usr/local/share/certs/ca-root-nss.crt",
		"/etc/ssl/cert.pem",
	} {
		if roots, err := certificateBundle(path); err == nil {
			return roots, nil
		}
	}
	return nil, errors.New("trusted certificate bundle unavailable")
}
func trustedRoots(filename string) (*x509.CertPool, error) {
	if filename != "" {
		return certificateBundle(filename)
	}
	sharedRoots.Do(func() {
		sharedRoots.pool, sharedRoots.err = platformRoots()
	})
	return sharedRoots.pool, sharedRoots.err
}
func ValidateClientConfig(c ClientConfig) error {
	if c.CAFile != "" && (!filepath.IsAbs(c.CAFile) || strings.ContainsAny(c.CAFile, "\x00\r\n")) {
		return errors.New("CAFile must be an absolute local path")
	}
	if c.Language != 0 && (c.Language < 1 || c.Language > 3) {
		return errors.New("invalid language")
	}
	for _, value := range []string{c.Origin, c.MiniappOrigin} {
		u, e := url.Parse(value)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(value, "\r\n\t") {
			return errors.New("valid HTTPS origins required")
		}
		if _, e = url.ParseRequestURI(value); e != nil {
			return errors.New("invalid origin")
		}
	}
	return nil
}

type Client struct {
	config          ClientConfig
	http            *http.Client
	transport       http.RoundTripper
	access, refresh string
	closed          bool
	mu              sync.Mutex
}

func NewClient(c ClientConfig) (*Client, error) { return newClient(c, nil) }
func newClient(c ClientConfig, transport http.RoundTripper) (*Client, error) {
	if e := ValidateClientConfig(c); e != nil {
		return nil, apiError("operation_failed", "Invalid upstream configuration.", 0, false)
	}
	if c.Language == 0 {
		c.Language = 1
	}
	c.Origin = strings.TrimRight(c.Origin, "/")
	c.MiniappOrigin = strings.TrimRight(c.MiniappOrigin, "/")
	if transport == nil {
		roots, e := trustedRoots(c.CAFile)
		if e != nil {
			return nil, apiError("operation_failed", "Trusted TLS certificates are unavailable.", 0, false)
		}
		transport = &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 8 * time.Second, IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 1, MaxIdleConns: 1, MaxIdleConnsPerHost: 1, DisableCompression: true, ForceAttemptHTTP2: false}
	}
	return &Client{config: c, transport: transport, http: &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.clearSession()
	if closer, ok := c.transport.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}
func (c *Client) clearSession() { c.access = ""; c.refresh = "" }
func (c *Client) ensureOpen() error {
	if c.closed {
		return apiError("client_closed", "The Platonus session is closed.", 0, false)
	}
	return nil
}
func (c *Client) ensureSession() error {
	if e := c.ensureOpen(); e != nil {
		return e
	}
	if c.access == "" {
		return apiError("not_authenticated", "Sign in to Platonus first.", 0, false)
	}
	return nil
}
func (c *Client) expired() *PlatonusError {
	c.clearSession()
	return apiError("session_expired", "Your Platonus session expired. Sign in again.", 401, false)
}

// exchange never follows redirects, forwards cookies, logs a payload, or replays
// a POST. In particular GetBody=nil disables net/http's automatic replay path.
func (c *Client) exchange(ctx context.Context, method, path string, query url.Values, headers map[string]string, body []byte, submission bool, limit int) (int, map[string]any, error) {
	if e := c.ensureOpen(); e != nil {
		return 0, nil, e
	}
	u, e := url.Parse(c.config.Origin + path)
	if e != nil {
		return 0, nil, apiError("operation_failed", "Invalid upstream path.", 0, false)
	}
	u.RawQuery = query.Encode()
	requestContext, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, e := http.NewRequestWithContext(requestContext, method, u.String(), reader)
	if e != nil {
		return 0, nil, apiError("operation_failed", "Could not prepare upstream request.", 0, false)
	}
	req.GetBody = nil
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Origin", c.config.MiniappOrigin)
	req.Header.Set("Referer", c.config.MiniappOrigin+"/")
	req.Header.Set("User-Agent", "python-httpx/0.28.1")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, e := c.http.Do(req)
	if e != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
			resp.Body.Close()
		}
		return status, nil, exchangeError(submission, true, status)
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	read := status >= 200 && status < 300
	if !read && submission && status >= 400 && status < 500 && status != 401 && status != 408 {
		read = true
		limit = maxDiagnosticResponseBytes
	}
	if !read {
		return status, nil, nil
	}
	data, e := readResponse(resp, limit)
	if e != nil {
		if status < 200 || status >= 300 {
			return status, nil, nil
		} // malformed diagnostics cannot change the HTTP classification
		transportFailure := !errors.Is(e, errResponseFormat)
		return status, nil, exchangeError(submission, transportFailure, status)
	}
	return status, data, nil
}
func exchangeError(submission, transport bool, status int) *PlatonusError {
	if submission {
		message := "Platonus returned an unrecognized result. Check the journal before trying again."
		if transport {
			message = "The submission outcome is unknown. Check the journal before trying again."
		}
		return apiError("submission_unknown", message, status, false)
	}
	if transport {
		return apiError("upstream_unavailable", "Could not reach the Platonus mobile API.", status, true)
	}
	return apiError("api_changed", "Platonus returned an unrecognized response.", status, false)
}

var errResponseFormat = errors.New("unrecognized response format")

func readResponse(resp *http.Response, limit int) (map[string]any, error) {
	encoding := strings.ToLower(resp.Header.Get("Content-Encoding"))
	if encoding != "" && encoding != "identity" {
		return nil, errResponseFormat
	}
	if raw := resp.Header.Get("Content-Length"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n > int64(limit) {
			return nil, errResponseFormat
		}
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if e != nil {
		return nil, e
	}
	if len(raw) > limit || !utf8.Valid(raw) {
		return nil, errResponseFormat
	}
	// Python upstream json.loads accepts repeated object keys with the last value.
	// Retain numeric lexemes to preserve its bool/int/float distinctions.
	decoder := json.NewDecoder(bytes.NewReader(pythonJSONConstants(raw)))
	decoder.UseNumber()
	var value any
	if e = decoder.Decode(&value); e != nil {
		return nil, errResponseFormat
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, errResponseFormat
	}
	data, ok := value.(map[string]any)
	if !ok {
		return nil, errResponseFormat
	}
	return data, nil
}
func httpError(status int, submission bool) *PlatonusError {
	if status == 429 {
		return apiError("rate_limited", "Platonus is limiting requests. Wait before trying again.", status, true)
	}
	if submission && ((status >= 300 && status < 400) || status == 408 || status >= 500) {
		return apiError("submission_unknown", "The submission outcome is unknown. Check the journal before trying again.", status, false)
	}
	if status == 408 || (status >= 500 && status != 501) {
		return apiError("upstream_unavailable", "Platonus is temporarily unavailable.", status, true)
	}
	if status == 404 || status == 405 || status == 410 || status == 415 || status == 501 || (status >= 300 && status < 400) {
		return apiError("api_changed", "The mobile API endpoint or request format may have changed.", status, false)
	}
	return apiError("upstream_rejected", fmt.Sprintf("Platonus rejected the request (HTTP %d).", status), status, false)
}
func (c *Client) Login(ctx context.Context, username, password string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.login(ctx, username, password)
}
func (c *Client) login(ctx context.Context, username, password string) error {
	if e := c.ensureOpen(); e != nil {
		return e
	}
	c.clearSession()
	if strings.TrimSpace(username) == "" || password == "" {
		return apiError("invalid_credentials", "Enter your Platonus username and password.", 0, false)
	}
	username = strings.TrimSpace(username)
	body, _ := json.Marshal(map[string]string{"login": username, "iin": "", "icNumber": username, "password": password})
	defer func() {
		for i := range body {
			body[i] = 0
		}
	}()
	q := url.Values{"language": {strconv.Itoa(c.config.Language)}, "lang": {strconv.Itoa(c.config.Language)}}
	status, data, e := c.exchange(ctx, "POST", authPath+"/login", q, map[string]string{"Content-Type": "application/json"}, body, false, maxResponseBytes)
	if e != nil {
		return e
	}
	if status == 401 || status == 403 || data != nil && data["login_status"] == "invalid" {
		return apiError("invalid_credentials", "Platonus did not accept the username or password.", status, false)
	}
	if data == nil {
		return httpError(status, false)
	}
	access := tokenValue(data["auth_token"])
	if access == "" {
		return apiError("api_changed", "Platonus did not return a session token. The sign-in flow may have changed.", status, false)
	}
	c.access = access
	c.refresh = tokenValue(data["refresh_token"])
	return nil
}
func (c *Client) refreshSession(ctx context.Context) error {
	if c.refresh == "" {
		return c.expired()
	}
	status, data, e := c.exchange(ctx, "POST", authPath+"/refresh", nil, map[string]string{"Authorization": "Bearer " + c.refresh, "Content-Type": "application/json"}, []byte("{}"), false, maxResponseBytes)
	if e != nil {
		return c.expired()
	}
	if status == 429 {
		return httpError(status, false)
	}
	if data == nil {
		return c.expired()
	}
	access := tokenValue(data["auth_token"])
	if access == "" {
		c.clearSession()
		return apiError("api_changed", "Platonus did not return a renewed session token.", 0, false)
	}
	c.access = access
	if refresh := tokenValue(data["refresh_token"]); refresh != "" {
		c.refresh = refresh
	}
	return nil
}
func (c *Client) Refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSession(); err != nil {
		return err
	}
	return c.refreshSession(ctx)
}
func (c *Client) authorized(ctx context.Context, method, path string, body []byte, submission bool, limit int) (int, map[string]any, error) {
	if e := c.ensureSession(); e != nil {
		return 0, nil, e
	}
	q := url.Values{"lang": {strconv.Itoa(c.config.Language)}}
	headers := map[string]string{"token": c.access}
	if submission {
		headers["Content-Type"] = "text/plain"
	}
	status, data, e := c.exchange(ctx, method, path, q, headers, body, submission, limit)
	if e != nil {
		return status, data, e
	}
	if status == 401 {
		if e = c.refreshSession(ctx); e != nil {
			return 0, nil, e
		}
		headers["token"] = c.access
		status, data, e = c.exchange(ctx, method, path, q, headers, body, submission, limit)
		if e == nil && status == 401 {
			return status, nil, c.expired()
		}
	}
	return status, data, e
}
func transient(status int) bool {
	return status == 408 || status == 500 || status == 502 || status == 503 || status == 504
}
func (c *Client) readAuthorized(ctx context.Context, path string, limit int) (int, map[string]any, error) {
	status, data, e := c.authorized(ctx, "GET", path, nil, false, limit)
	retry := e == nil && transient(status)
	if pe, ok := e.(*PlatonusError); ok && pe.Code == "upstream_unavailable" {
		retry = true
	}
	if !retry {
		return status, data, e
	}
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, nil, exchangeError(false, true, 0)
	case <-timer.C:
	}
	return c.authorized(ctx, "GET", path, nil, false, limit)
}
func (c *Client) GetProfile(ctx context.Context) (AccountProfile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	language := map[int]string{1: "ru", 2: "kz", 3: "en"}[c.config.Language]
	status, data, e := c.readAuthorized(ctx, "/rest/mobile/personInfo/"+language, maxProfileBytes)
	if e != nil {
		return AccountProfile{}, e
	}
	if data == nil {
		return AccountProfile{}, httpError(status, false)
	}
	name := profileText(data["name"], 256)
	if name == nil {
		return AccountProfile{}, apiError("api_changed", "Platonus did not return a recognized account name.", 0, false)
	}
	student := data["studentID"]
	if number, ok := student.(json.Number); ok && !strings.ContainsAny(string(number), ".eE") {
		if n, e := strconv.ParseInt(string(number), 10, 64); e == nil && n >= 0 {
			student = strconv.FormatInt(n, 10)
		}
	}
	// Structured names are optional presentation metadata. Use only the root
	// fields observed in this API, never infer their meaning from the full name.
	firstName, lastName := profileText(data["firstName"], 200), profileText(data["lastName"], 200)
	if firstName == nil || lastName == nil {
		firstName, lastName = nil, nil
	}
	return AccountProfile{
		Name: *name, StudentID: profileText(student, 64), PersonType: profileText(data["personType"], 64),
		FirstName: firstName, LastName: lastName,
		FullName: profileText(data["fullName"], 512), Patronymic: profileText(data["patronymic"], 200),
	}, nil
}
func escapedCode(code string) string {
	escaped := url.PathEscape(code)
	escaped = strings.ReplaceAll(escaped, "+", "%2B")
	escaped = strings.ReplaceAll(escaped, "=", "%3D")
	escaped = strings.ReplaceAll(escaped, ":", "%3A")
	escaped = strings.ReplaceAll(escaped, "@", "%40")
	escaped = strings.ReplaceAll(escaped, "$", "%24")
	escaped = strings.ReplaceAll(escaped, "&", "%26")
	if escaped == "." || escaped == ".." {
		escaped = strings.ReplaceAll(escaped, ".", "%2E")
	}
	return escaped
}
func (c *Client) LocationRequired(ctx context.Context, qr AttendanceQR) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.locationRequired(ctx, qr)
}
func (c *Client) locationRequired(ctx context.Context, qr AttendanceQR) (bool, error) {
	if e := validateQR(qr); e != nil {
		return false, e
	}
	if e := c.ensureOpen(); e != nil {
		return false, e
	}
	if !qr.LocationFlag {
		return false, nil
	}
	status, data, e := c.readAuthorized(ctx, qrPath+"/locationRequired/"+escapedCode(qr.Code), maxResponseBytes)
	if e != nil {
		pe, ok := e.(*PlatonusError)
		if ok && (pe.Code == "api_changed" || pe.Code == "upstream_unavailable") {
			return true, nil
		}
		return false, e
	}
	if status == 429 {
		return false, httpError(status, false)
	}
	if data == nil {
		return true, nil
	}
	required, recognized := booleanValue(data["locationRequired"])
	return !recognized || required, nil
}
func (c *Client) Submit(ctx context.Context, qr AttendanceQR) (AttendanceResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := validateQR(qr); e != nil {
		return AttendanceResult{}, e
	}
	if e := c.ensureSession(); e != nil {
		return AttendanceResult{}, e
	}
	required, e := c.locationRequired(ctx, qr)
	if e != nil {
		return AttendanceResult{}, e
	}
	if required {
		return AttendanceResult{}, apiError("needs_location", "This attendance code requires your current location.", 0, false)
	}
	status, data, e := c.authorized(ctx, "POST", qrPath+"/journalAttendance", []byte(qr.Code), true, maxResponseBytes)
	if e != nil {
		return AttendanceResult{}, e
	}
	if status < 200 || status >= 300 {
		if status >= 400 && status < 500 && status != 401 && status != 408 {
			reason := attendanceReason(data)
			if reason != "attendance_rejected" {
				return AttendanceResult{false, "Platonus did not confirm attendance.", nil, nil, &reason, &status}, nil
			}
		}
		return AttendanceResult{}, httpError(status, true)
	}
	success, ok := booleanValue(data["success"])
	if !ok {
		return AttendanceResult{}, apiError("submission_unknown", "Platonus returned an unrecognized result. Check the journal before trying again.", status, false)
	}
	message := "Platonus confirmed attendance."
	var reason *string
	if !success {
		message = "Platonus did not confirm attendance. Check the code and the official journal."
		r := attendanceReason(data)
		reason = &r
	}
	return AttendanceResult{success, message, scannedAt(data["scan_date"]), nil, reason, &status}, nil
}

var reasonWhitespace = regexp.MustCompile(`[_\-]+`)

func attendanceReason(data map[string]any) string {
	sources := []map[string]any{data}
	if nested, ok := data["error"].(map[string]any); ok {
		sources = append(sources, nested)
	}
	fields := []string{"message", "errorDescription", "error_description", "reason", "detail", "error", "errorCode", "error_code", "code"}
	texts := []string{}
	for _, source := range sources {
		for _, key := range fields {
			if value, ok := source[key].(string); ok {
				runes := []rune(value)
				if len(runes) > 2048 {
					runes = runes[:2048]
				}
				value = strings.ToLower(string(runes))
				value = strings.Join(strings.Fields(reasonWhitespace.ReplaceAllString(value, " ")), " ")
				texts = append(texts, value)
			}
		}
	}
	for _, s := range texts {
		if containsAny(s, []string{"session expired", "token expired", "expired session", "expired token"}) || (strings.Contains(s, "сесси") && containsAny(s, []string{"истек", "истёк", "заверш"})) || (strings.Contains(s, "сессия") && containsAny(s, []string{"аяқтал", "өтті"})) {
			return "session_expired"
		}
	}
	for _, s := range texts {
		if containsAny(s, []string{"already recorded", "already marked", "already scanned", "already registered", "attendance already", "уже отмеч", "уже отмет", "уже зарегистрирован", "отметка уже", "ранее отмеч", "бұрын белгілен", "бұрын тіркел", "әлдеқашан тіркел", "қатысу тіркелген"}) {
			return "already_recorded"
		}
	}
	for _, s := range texts {
		if containsAny(s, []string{"qr", "код", "code"}) && containsAny(s, []string{"expired", "no longer valid", "истек", "истёк", "просроч", "мерзімі аяқтал", "мерзімі өтті", "уақыты аяқтал"}) {
			return "qr_expired"
		}
	}
	return "attendance_rejected"
}
func containsAny(s string, phrases []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(s, phrase) {
			return true
		}
	}
	return false
}

// Python datetime.fromisoformat accepts extended/basic calendar and ISO-week
// dates, arbitrary single-character separators, and second-resolution offsets.
// Normalize to datetime.isoformat's seconds/microseconds precision.
func scannedAt(value any) *string {
	s, ok := value.(string)
	if !ok || utf8.RuneCountInString(s) < 8 || utf8.RuneCountInString(s) > 40 {
		return nil
	}
	date, rest, ok := parseISODate(s)
	if !ok {
		return nil
	}
	hour, minute, second, micro := 0, 0, 0, 0
	offset := ""
	if rest != "" {
		_, size := utf8.DecodeRuneInString(rest)
		rest = rest[size:]
		if rest == "" {
			return nil
		}
		clock := rest
		zone := ""
		if strings.HasSuffix(clock, "Z") {
			zone = "Z"
			clock = strings.TrimSuffix(clock, "Z")
		} else {
			for i := 1; i < len(clock); i++ {
				if clock[i] == '+' || clock[i] == '-' {
					zone = clock[i:]
					clock = clock[:i]
					break
				}
			}
		}
		var valid bool
		hour, minute, second, micro, valid = parseISOClock(clock)
		if !valid || hour > 23 || minute > 59 || second > 59 {
			return nil
		}
		if zone != "" {
			if zone == "Z" {
				offset = "+00:00"
			} else {
				oh, om, os, ou, valid := parseISOClock(zone[1:])
				if !valid {
					return nil
				}
				seconds := oh*3600 + om*60 + os
				if seconds >= 24*3600 {
					return nil
				}
				oh = seconds / 3600
				om = (seconds % 3600) / 60
				os = seconds % 60
				if oh == 0 && om == 0 && os == 0 && ou == 0 {
					offset = "+00:00"
				} else {
					offset = fmt.Sprintf("%c%02d:%02d", zone[0], oh, om)
					if os != 0 || ou != 0 {
						offset += fmt.Sprintf(":%02d", os)
						if ou != 0 {
							offset += fmt.Sprintf(".%06d", ou)
						}
					}
				}
			}
		}
	}
	output := fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d", date.Year(), int(date.Month()), date.Day(), hour, minute, second)
	if micro != 0 {
		output += fmt.Sprintf(".%06d", micro)
	}
	output += offset
	return &output
}
func decimal(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := range s {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, e := strconv.Atoi(s)
	return n, e == nil
}
func parseISODate(s string) (time.Time, string, bool) {
	if len(s) < 8 {
		return time.Time{}, "", false
	}
	year, ok := decimal(s[:4])
	if !ok || year < 1 {
		return time.Time{}, "", false
	}
	month, day, used := 0, 0, 0
	if len(s) > 5 && (s[4] == 'W' || (s[4] == '-' && s[5] == 'W')) {
		prefix := 5
		if s[4] == '-' {
			prefix = 6
		}
		if len(s) < prefix+2 {
			return time.Time{}, "", false
		}
		week, valid := decimal(s[prefix : prefix+2])
		if !valid || week < 1 || week > 53 {
			return time.Time{}, "", false
		}
		used = prefix + 2
		weekday := 1
		if prefix == 6 && used < len(s) && s[used] == '-' {
			if used+1 >= len(s) {
				return time.Time{}, "", false
			}
			wd, v := decimal(s[used+1 : used+2])
			if !v || wd < 1 || wd > 7 {
				return time.Time{}, "", false
			}
			weekday = wd
			used += 2
		} else if prefix == 5 && used < len(s) && s[used] >= '0' && s[used] <= '9' {
			weekday = int(s[used] - '0')
			if weekday < 1 || weekday > 7 {
				return time.Time{}, "", false
			}
			used++
		}
		jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
		wd := int(jan4.Weekday())
		if wd == 0 {
			wd = 7
		}
		date := jan4.AddDate(0, 0, -wd+1+(week-1)*7+weekday-1)
		iy, iw := date.ISOWeek()
		if iy != year || iw != week || date.Year() < 1 || date.Year() > 9999 {
			return time.Time{}, "", false
		}
		return date, s[used:], true
	}
	if s[4] == '-' {
		if len(s) < 10 || s[7] != '-' {
			return time.Time{}, "", false
		}
		month, ok = decimal(s[5:7])
		if !ok {
			return time.Time{}, "", false
		}
		day, ok = decimal(s[8:10])
		used = 10
	} else {
		month, ok = decimal(s[4:6])
		if !ok {
			return time.Time{}, "", false
		}
		day, ok = decimal(s[6:8])
		used = 8
	}
	if !ok || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, "", false
	}
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if date.Year() != year || int(date.Month()) != month || date.Day() != day {
		return time.Time{}, "", false
	}
	return date, s[used:], true
}
func parseISOClock(s string) (int, int, int, int, bool) {
	frac := ""
	for i := range s {
		if s[i] == '.' || s[i] == ',' {
			frac = s[i+1:]
			s = s[:i]
			if frac == "" {
				return 0, 0, 0, 0, false
			}
			for j := range frac {
				if frac[j] < '0' || frac[j] > '9' {
					return 0, 0, 0, 0, false
				}
			}
			break
		}
	}
	parts := []string{}
	if strings.Contains(s, ":") {
		parts = strings.Split(s, ":")
		if len(parts) > 3 {
			return 0, 0, 0, 0, false
		}
	} else {
		if len(s) != 2 && len(s) != 4 && len(s) != 6 {
			return 0, 0, 0, 0, false
		}
		for i := 0; i < len(s); i += 2 {
			parts = append(parts, s[i:i+2])
		}
	}
	values := []int{0, 0, 0}
	for i, p := range parts {
		if len(p) != 2 {
			return 0, 0, 0, 0, false
		}
		v, ok := decimal(p)
		if !ok {
			return 0, 0, 0, 0, false
		}
		values[i] = v
	}
	micro := 0
	if frac != "" {
		if len(frac) > 6 {
			frac = frac[:6]
		}
		frac += strings.Repeat("0", 6-len(frac))
		micro, _ = strconv.Atoi(frac)
	}
	return values[0], values[1], values[2], micro, true
}

// Python's upstream json.loads accepts NaN/Infinity constants. They cannot be
// booleans, tokens, profile strings, or reason strings; nil preserves those
// semantic checks without allowing such constants in incoming worker/QR JSON.
func pythonJSONConstants(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	quoted, escaped := false, false
	for i := 0; i < len(raw); {
		c := raw[i]
		if quoted {
			out = append(out, c)
			i++
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
			out = append(out, c)
			i++
			continue
		}
		replaced := false
		if i == 0 || strings.ContainsRune("[: ,\t\r\n", rune(raw[i-1])) {
			for _, word := range []string{"NaN", "Infinity", "-Infinity"} {
				if bytes.HasPrefix(raw[i:], []byte(word)) {
					end := i + len(word)
					if end == len(raw) || strings.ContainsRune(",]} \t\r\n", rune(raw[end])) {
						out = append(out, []byte("null")...)
						i = end
						replaced = true
						break
					}
				}
			}
		}
		if !replaced {
			out = append(out, c)
			i++
		}
	}
	return out
}
