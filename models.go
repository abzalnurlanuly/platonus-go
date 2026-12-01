package platonus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ClientConfig struct {
	Origin        string `json:"origin"`
	MiniappOrigin string `json:"miniapp_origin"`
	Language      int    `json:"language,omitempty"`
	CAFile        string `json:"ca_file,omitempty"`
}
type PlatonusError struct {
	Code           string
	Message        string
	Retryable      bool
	UpstreamStatus *int
}

func (e *PlatonusError) Error() string { return e.Message }
func apiError(code, message string, status int, retryable bool) *PlatonusError {
	var ptr *int
	if status > 0 {
		v := status
		ptr = &v
	}
	return &PlatonusError{code, message, retryable, ptr}
}

type AttendanceQR struct {
	Raw          string `json:"raw"`
	Code         string `json:"code"`
	Action       string `json:"action"`
	LocationFlag bool   `json:"location_flag"`
}
type AttendanceResult struct {
	Success        bool    `json:"success"`
	Message        string  `json:"message"`
	ScannedAt      *string `json:"scanned_at"`
	Discipline     any     `json:"discipline"`
	ReasonCode     *string `json:"reason_code"`
	UpstreamStatus *int    `json:"upstream_status"`
}
type AccountProfile struct {
	Name       string
	StudentID  *string
	PersonType *string
	FirstName  *string
	LastName   *string
	FullName   *string
	Patronymic *string
}

// DecodeStrictJSON keeps numeric lexemes, rejects duplicate keys at every depth,
// and refuses invalid UTF-8 or unpaired UTF-16 escapes rather than replacing them.
func DecodeStrictJSON(raw []byte) (any, error) {
	if !utf8.Valid(raw) || !validSurrogates(raw) {
		return nil, errors.New("invalid Unicode")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	value, err := decodeJSONValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	return value, nil
}
func decodeJSONValue(dec *json.Decoder, depth int) (any, error) {
	if depth > 1000 {
		return nil, errors.New("JSON nesting limit")
	}
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	d, ok := t.(json.Delim)
	if !ok {
		return t, nil
	}
	switch d {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			k, e := dec.Token()
			if e != nil {
				return nil, e
			}
			key, ok := k.(string)
			if !ok {
				return nil, errors.New("invalid object")
			}
			if _, exists := obj[key]; exists {
				return nil, errors.New("duplicate key")
			}
			v, e := decodeJSONValue(dec, depth+1)
			if e != nil {
				return nil, e
			}
			obj[key] = v
		}
		end, e := dec.Token()
		if e != nil || end != json.Delim('}') {
			return nil, errors.New("invalid object")
		}
		return obj, nil
	case '[':
		arr := []any{}
		for dec.More() {
			v, e := decodeJSONValue(dec, depth+1)
			if e != nil {
				return nil, e
			}
			arr = append(arr, v)
		}
		end, e := dec.Token()
		if e != nil || end != json.Delim(']') {
			return nil, errors.New("invalid array")
		}
		return arr, nil
	}
	return nil, errors.New("unexpected delimiter")
}
func validSurrogates(raw []byte) bool {
	in := false
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			in = !in
			continue
		}
		if !in || raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		n, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if n >= 0xd800 && n <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if e != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		} else if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
	}
	return true
}
func booleanValue(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return false, false
		}
		n, e := strconv.ParseInt(string(x), 10, 64)
		if e == nil && (n == 0 || n == 1) {
			return n == 1, true
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1":
			return true, true
		case "false", "0":
			return false, true
		}
	}
	return false, false
}
func tokenValue(v any) string {
	s, ok := v.(string)
	if !ok || len(s) < 1 || len(s) > 8192 || s == "undefined" || s == "null" {
		return ""
	}
	for _, r := range s {
		if r < '!' || r > '~' {
			return ""
		}
	}
	return s
}
func profileText(v any, limit int) *string {
	s, ok := v.(string)
	if !ok || utf8.RuneCountInString(s) > limit {
		return nil
	}
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return nil
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return nil
		}
	}
	return &s
}
func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return utf8.ValidString(s)
}
func errorEnvelope(err error, submission bool) map[string]any {
	e, ok := err.(*PlatonusError)
	if !ok {
		e = apiError("operation_failed", "The operation failed.", 0, false)
		if submission {
			e = apiError("submission_unknown", "The submission outcome is unknown.", 0, false)
		}
	}
	detail := map[string]any{"code": e.Code, "retryable": e.Retryable && !submission}
	if e.UpstreamStatus != nil {
		detail["upstream_status"] = *e.UpstreamStatus
	}
	return map[string]any{"ok": false, "error": detail}
}
func invalidRequest() *PlatonusError {
	return apiError("invalid_request", "Invalid request fields.", 0, false)
}
func credentialValues(body map[string]any, submission bool) (string, string, error) {
	count := 2
	if submission {
		count = 3
	}
	if len(body) != count {
		return "", "", invalidRequest()
	}
	for key := range body {
		if key != "username" && key != "password" && (!submission || key != "qr") {
			return "", "", invalidRequest()
		}
	}
	user, uok := body["username"].(string)
	pass, pok := body["password"].(string)
	trim := strings.TrimSpace(user)
	if !uok || !pok || utf8.RuneCountInString(trim) < 1 || utf8.RuneCountInString(trim) > 256 || !printable(user) || utf8.RuneCountInString(pass) < 1 || utf8.RuneCountInString(pass) > 1024 || !printable(pass) {
		return "", "", apiError("invalid_credentials", "Invalid credentials.", 0, false)
	}
	return trim, pass, nil
}
func ProcessOperation(ctx context.Context, config ClientConfig, path string, rawBody []byte) map[string]any {
	return processOperationWithClient(ctx, config, path, rawBody, NewClient)
}
func processOperationWithClient(ctx context.Context, config ClientConfig, path string, rawBody []byte, factory func(ClientConfig) (*Client, error)) (result map[string]any) {
	submission := path == "/submit"
	defer func() {
		if recover() != nil {
			result = errorEnvelope(fmt.Errorf("operation panic"), submission)
		}
	}()
	parsed, err := DecodeStrictJSON(rawBody)
	if err != nil {
		return errorEnvelope(invalidRequest(), submission)
	}
	body, ok := parsed.(map[string]any)
	if !ok {
		return errorEnvelope(invalidRequest(), submission)
	}
	if path == "/status" {
		if len(body) != 0 {
			return errorEnvelope(invalidRequest(), false)
		}
		return map[string]any{"ok": true, "mode": "direct"}
	}
	if path != "/profile" && !submission {
		return errorEnvelope(invalidRequest(), false)
	}
	username, password, err := credentialValues(body, submission)
	if err != nil {
		return errorEnvelope(err, submission)
	}
	var qr AttendanceQR
	if submission {
		raw, ok := body["qr"].(string)
		if !ok {
			return errorEnvelope(unsupportedQR(), true)
		}
		qr, err = ParseQR(raw)
		if err != nil {
			return errorEnvelope(err, true)
		}
	}
	client, err := factory(config)
	if err != nil {
		return errorEnvelope(err, submission)
	}
	defer client.Close()
	if err = client.Login(ctx, username, password); err != nil {
		return errorEnvelope(err, submission)
	}
	username, password = "", ""
	delete(body, "username")
	delete(body, "password")
	if path == "/profile" {
		profile, err := client.GetProfile(ctx)
		if err != nil {
			return errorEnvelope(err, false)
		}
		publicProfile := map[string]any{"display_name": profile.Name}
		if profile.FirstName != nil && profile.LastName != nil {
			publicProfile["first_name"] = *profile.FirstName
			publicProfile["last_name"] = *profile.LastName
		}
		return map[string]any{"ok": true, "profile": publicProfile}
	}
	attendance, err := client.Submit(ctx, qr)
	if err != nil {
		return errorEnvelope(err, true)
	}
	return map[string]any{"ok": true, "result": attendance}
}
