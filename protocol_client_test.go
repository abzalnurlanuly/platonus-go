package platonus

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

type clientReply struct {
	status  int
	body    string
	headers http.Header
	err     error
}
type capturedRequest struct {
	method, path, rawPath, query, body string
	headers                            http.Header
	getBody                            bool
}
type fixtureTransport struct {
	replies  []clientReply
	requests []capturedRequest
}

func (t *fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var raw []byte
	if req.Body != nil {
		raw, _ = io.ReadAll(req.Body)
	}
	t.requests = append(t.requests, capturedRequest{req.Method, req.URL.Path, req.URL.EscapedPath(), req.URL.RawQuery, string(raw), req.Header.Clone(), req.GetBody != nil})
	if len(t.replies) == 0 {
		return nil, errors.New("unexpected fixture request")
	}
	reply := t.replies[0]
	t.replies = t.replies[1:]
	if reply.err != nil {
		return nil, reply.err
	}
	headers := reply.headers
	if headers == nil {
		headers = make(http.Header)
	}
	return &http.Response{StatusCode: reply.status, Header: headers, Body: io.NopCloser(strings.NewReader(reply.body)), Request: req}, nil
}
func fixtureClient(t *testing.T, replies ...clientReply) (*Client, *fixtureTransport) {
	t.Helper()
	transport := &fixtureTransport{replies: replies}
	c, e := newClient(ClientConfig{Origin: "https://university.test", MiniappOrigin: "https://miniapp.test", Language: 1}, transport)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c, transport
}
func loginReply() clientReply {
	return clientReply{status: 200, body: `{"auth_token":"session","refresh_token":"renew"}`}
}
func loginFixture(t *testing.T, c *Client) {
	t.Helper()
	if e := c.Login(context.Background(), "private-user", "private-password"); e != nil {
		t.Fatal(e)
	}
}
func fixtureQR(t *testing.T, code string, flag bool) AttendanceQR {
	t.Helper()
	l := 0
	if flag {
		l = 1
	}
	raw := `{"a":"j","c":` + pythonJSONString(code) + `,"l":` + string(rune('0'+l)) + `}`
	qr, e := ParseQR(raw)
	if e != nil {
		t.Fatal(e)
	}
	return qr
}
func errorCode(t *testing.T, e error, want string) {
	t.Helper()
	pe, ok := e.(*PlatonusError)
	if !ok || pe.Code != want {
		t.Fatalf("error=%v want=%s", e, want)
	}
}
func TestClientObservedMobileProtocol(t *testing.T) {
	c, tr := fixtureClient(t, loginReply(), clientReply{status: 200, body: `{"name":"  Test   Student  ","studentID":42}`}, clientReply{status: 200, body: `{"success":"true","scan_date":"2026-11-06 10:30:00"}`})
	loginFixture(t, c)
	profile, e := c.GetProfile(context.Background())
	if e != nil || profile.Name != "Test Student" || profile.StudentID == nil || *profile.StudentID != "42" {
		t.Fatalf("profile=%+v err=%v", profile, e)
	}
	result, e := c.Submit(context.Background(), fixtureQR(t, "123_456", false))
	if e != nil || !result.Success || result.ScannedAt == nil || *result.ScannedAt != "2026-11-06T10:30:00" {
		t.Fatalf("result=%+v err=%v", result, e)
	}
	if len(tr.requests) != 3 {
		t.Fatal(len(tr.requests))
	}
	login, profileReq, submit := tr.requests[0], tr.requests[1], tr.requests[2]
	var payload map[string]string
	if e = json.Unmarshal([]byte(login.body), &payload); e != nil {
		t.Fatal(e)
	}
	if payload["login"] != "private-user" || payload["icNumber"] != "private-user" || payload["iin"] != "" || payload["password"] != "private-password" || len(payload) != 4 {
		t.Fatal("login schema")
	}
	if login.path != authPath+"/login" || profileReq.path != "/rest/mobile/personInfo/ru" || submit.path != qrPath+"/journalAttendance" || submit.body != "123_456" || submit.query != "lang=1" {
		t.Fatal("mobile endpoint/body/query drift")
	}
	for _, r := range tr.requests {
		if r.headers.Get("Accept") != "application/json, text/plain, */*" || r.headers.Get("Accept-Encoding") != "identity" || r.headers.Get("Origin") != "https://miniapp.test" || r.headers.Get("Referer") != "https://miniapp.test/" || r.headers.Get("User-Agent") != "python-httpx/0.28.1" || r.headers.Get("Cookie") != "" || r.getBody {
			t.Fatalf("unsafe request metadata %+v", r.headers)
		}
	}
	if submit.headers.Get("Token") != "session" || submit.headers.Get("Content-Type") != "text/plain" {
		t.Fatal("attendance headers")
	}
}
func TestClientOpaqueLocationPathAndExactBody(t *testing.T) {
	for _, code := range []string{".", "..", "a/B?%+=", " точный🔑 ", "<>&\u2028\u2029"} {
		t.Run(code, func(t *testing.T) {
			c, tr := fixtureClient(t, loginReply(), clientReply{status: 200, body: `{"locationRequired":false}`}, clientReply{status: 200, body: `{"success":true}`})
			loginFixture(t, c)
			result, e := c.Submit(context.Background(), fixtureQR(t, code, true))
			if e != nil || !result.Success {
				t.Fatal(e)
			}
			expected := qrPath + "/locationRequired/" + escapedCode(code)
			if tr.requests[1].rawPath != expected || tr.requests[2].body != code {
				t.Fatalf("path=%s want=%s body preserved=%v", tr.requests[1].rawPath, expected, tr.requests[2].body == code)
			}
		})
	}
}
func TestClientLocationFailClosed(t *testing.T) {
	for _, reply := range []clientReply{{status: 200, body: `{"locationRequired":true}`}, {status: 200, body: `{}`}, {status: 200, body: `{"locationRequired":0.0}`}, {status: 404, body: `{}`}, {status: 200, body: `invalid`}} {
		c, tr := fixtureClient(t, loginReply(), reply)
		loginFixture(t, c)
		_, e := c.Submit(context.Background(), fixtureQR(t, "code", true))
		errorCode(t, e, "needs_location")
		if len(tr.requests) != 2 {
			t.Fatal("location failure caused attendance request")
		}
	}
}
func TestClientExplicit401RefreshOnly(t *testing.T) {
	for _, location := range []bool{false, true} {
		t.Run(map[bool]string{false: "write", true: "location"}[location], func(t *testing.T) {
			replies := []clientReply{loginReply(), {status: 401}, {status: 200, body: `{"auth_token":"new-session"}`}}
			if location {
				replies = append(replies, clientReply{status: 200, body: `{"locationRequired":false}`})
			}
			replies = append(replies, clientReply{status: 200, body: `{"success":true}`})
			c, tr := fixtureClient(t, replies...)
			loginFixture(t, c)
			result, e := c.Submit(context.Background(), fixtureQR(t, "code", location))
			if e != nil || !result.Success {
				t.Fatal(e)
			}
			refresh := tr.requests[2]
			if refresh.path != authPath+"/refresh" || refresh.query != "" || refresh.headers.Get("Authorization") != "Bearer renew" || refresh.body != "{}" {
				t.Fatal("refresh wire drift")
			}
			if tr.requests[3].headers.Get("Token") != "new-session" {
				t.Fatal("old token reused")
			}
		})
	}
	c, tr := fixtureClient(t, loginReply(), clientReply{status: 401}, clientReply{status: 200, body: `{"auth_token":"new"}`}, clientReply{status: 401})
	loginFixture(t, c)
	_, e := c.Submit(context.Background(), fixtureQR(t, "code", false))
	errorCode(t, e, "session_expired")
	if len(tr.requests) != 4 {
		t.Fatal("repeated refresh")
	}
}
func TestClientUnknownWritesNeverReplay(t *testing.T) {
	for _, reply := range []clientReply{{status: 503, body: `{"message":"QR expired"}`}, {status: 302, headers: http.Header{"Location": {"https://other.test"}}}, {status: 200, body: `{"success":1.0}`}, {status: 200, body: `{"success":1e0}`}, {status: 200, body: `{"changed":true}`}, {err: errors.New("secret reset after commit")}, {status: 200, body: `{`}, {status: 200, body: `{"success":true}`, headers: http.Header{"Content-Encoding": {"gzip"}}}, {status: 200, body: strings.Repeat(" ", maxResponseBytes+1)}} {
		c, tr := fixtureClient(t, loginReply(), reply)
		loginFixture(t, c)
		_, e := c.Submit(context.Background(), fixtureQR(t, "code", false))
		errorCode(t, e, "submission_unknown")
		if len(tr.requests) != 2 {
			t.Fatal("ambiguous write replayed")
		}
		if strings.Contains(e.Error(), "secret") {
			t.Fatal("transport secret leaked")
		}
	}
}
func TestClientReasonsAndHTTPStatusPrecedence(t *testing.T) {
	cases := []struct {
		status     int
		body, want string
		result     bool
	}{{200, `{"success":false,"errorDescription":"Срок действия QR-кода истёк"}`, "qr_expired", true}, {200, `{"success":false,"reason":"QR кодтың мерзімі аяқталды"}`, "qr_expired", true}, {200, `{"success":false,"error_code":"SESSION_EXPIRED","message":"QR expired already recorded"}`, "session_expired", true}, {400, `{"error":{"message":"Attendance already recorded"}}`, "already_recorded", true}, {429, `{"message":"QR code expired"}`, "qr_expired", true}, {429, `{"message":"private unknown"}`, "rate_limited", false}, {503, `{"message":"QR expired"}`, "submission_unknown", false}, {200, `{"success":false,"message":"private unknown"}`, "attendance_rejected", true}}
	for _, tt := range cases {
		c, tr := fixtureClient(t, loginReply(), clientReply{status: tt.status, body: tt.body})
		loginFixture(t, c)
		result, e := c.Submit(context.Background(), fixtureQR(t, "private-code", false))
		if tt.result {
			if e != nil || result.Success || result.ReasonCode == nil || *result.ReasonCode != tt.want {
				t.Fatalf("result=%+v error=%v want=%s", result, e, tt.want)
			}
			wire, _ := json.Marshal(result)
			if strings.Contains(string(wire), "private") {
				t.Fatal("response body leaked")
			}
		} else {
			errorCode(t, e, tt.want)
		}
		if len(tr.requests) != 2 {
			t.Fatal("unexpected retry")
		}
	}
}
func TestClientSafeReadRetry(t *testing.T) {
	c, tr := fixtureClient(t, loginReply(), clientReply{status: 503}, clientReply{status: 200, body: `{"name":"Student"}`})
	loginFixture(t, c)
	start := time.Now()
	p, e := c.GetProfile(context.Background())
	if e != nil || p.Name != "Student" || len(tr.requests) != 3 {
		t.Fatal(e)
	}
	if time.Since(start) < 190*time.Millisecond {
		t.Fatal("missing bounded error backoff")
	}
}
func TestClientTokenBooleanAndProfileStrictness(t *testing.T) {
	for _, value := range []any{true, false, json.Number("1"), json.Number("0"), json.Number("-0"), " TRUE ", "0"} {
		if _, ok := booleanValue(value); !ok {
			t.Fatalf("rejected supported bool %v", value)
		}
	}
	for _, value := range []any{json.Number("1.0"), json.Number("1e0"), json.Number("2"), nil, "yes", 1.0} {
		if _, ok := booleanValue(value); ok {
			t.Fatalf("accepted ambiguous bool %v", value)
		}
	}
	for _, token := range []any{"", "null", "undefined", "has space", "line\nbreak", "қазақ", strings.Repeat("a", 8193), nil} {
		if tokenValue(token) != "" {
			t.Fatal("unsafe token accepted")
		}
	}
	for _, body := range []string{`{"auth_token":"null"}`, `{"auth_token":true}`, `{"auth_token":"has space"}`, `{}`, `{"login_status":"invalid"}`} {
		c, _ := fixtureClient(t, clientReply{status: 200, body: body})
		e := c.Login(context.Background(), "name", "pass")
		if e == nil {
			t.Fatal("missing auth error")
		}
	}
	for _, lang := range []int{1, 2, 3} {
		c, tr := fixtureClient(t, loginReply(), clientReply{status: 200, body: `{"name":"Student","studentID":1.0}`})
		c.config.Language = lang
		loginFixture(t, c)
		p, e := c.GetProfile(context.Background())
		if e != nil || p.StudentID != nil {
			t.Fatal("float ID accepted")
		}
		want := map[int]string{1: "ru", 2: "kz", 3: "en"}[lang]
		if tr.requests[1].path != "/rest/mobile/personInfo/"+want {
			t.Fatal("language path")
		}
	}
}
func TestClientTLSProxyAndCookieIsolation(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("SSL_CERT_FILE", "/missing/forged.pem")
	c, e := NewClient(ClientConfig{Origin: "https://university.test", MiniappOrigin: "https://miniapp.test"})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	tr := c.transport.(*http.Transport)
	if tr.Proxy != nil || tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.RootCAs == nil || tr.MaxConnsPerHost != 1 || c.http.Jar != nil {
		t.Fatal("unsafe TLS/session transport")
	}
	c2, tr2 := fixtureClient(t, clientReply{status: 200, body: `{"auth_token":"session"}`, headers: http.Header{"Set-Cookie": {"session=private; Path=/"}}}, clientReply{status: 200, body: `{"success":true}`})
	loginFixture(t, c2)
	_, e = c2.Submit(context.Background(), fixtureQR(t, "code", false))
	if e != nil || tr2.requests[1].headers.Get("Cookie") != "" {
		t.Fatal("upstream cookie forwarded")
	}
	for _, origin := range []string{"http://university.test", "https://user:pass@university.test", "https://university.test/path", "https://university.test?x=1", "https://university.test/#fragment"} {
		if ValidateClientConfig(ClientConfig{Origin: origin, MiniappOrigin: "https://miniapp.test"}) == nil {
			t.Fatal("invalid origin accepted")
		}
	}
}
func TestClientQRStrictCanonicalUnicode(t *testing.T) {
	for _, code := range []string{"123_456", "a/B?%+=", " точный🔑 ", "<>&\u2028\u2029", strings.Repeat("x", 1024)} {
		raw := ` { "l":0, "c":` + pythonJSONString(code) + `, "a":"j" } `
		qr, e := ParseQR(raw)
		if e != nil || qr.Code != code || qr.Raw != `{"a":"j","c":`+pythonJSONString(code)+`,"l":0}` {
			t.Fatalf("QR code lost exact Unicode: %v", e)
		}
		other := qr
		other.LocationFlag = true
		other.Raw = strings.TrimSuffix(qr.Raw, "0}") + "1}"
		if Fingerprint(qr) != Fingerprint(other) {
			t.Fatal("fingerprint includes location flag")
		}
	}
	invalid := []string{`{"a":"j","c":"x","l":true}`, `{"a":"j","c":"x","l":1.0}`, `{"a":"j","c":"x","l":1e0}`, `{"a":"j","c":"x","l":"1"}`, `{"a":"j","c":"x","l":0,"l":1}`, `{"a":"j","c":"x","l":0,"extra":0}`, `{"a":"j","c":"\ud800","l":0}`, `{"a":"j","c":"\udc00","l":0}`, `{"a":"j","c":"\u009f","l":0}`, `{"a":"j","c":" ","l":0}`, `{"a":"j","c":"x","l":NaN}`, string([]byte{'{', '"', 'c', '"', ':', '"', 0xff, '"', '}'})}
	for _, raw := range invalid {
		if _, e := ParseQR(raw); e == nil {
			t.Fatalf("unsafe QR accepted %q", raw)
		}
	}
	if _, e := ParseQR(`{"a":"j","c":"\ud83d\udd11","l":0}`); e != nil {
		t.Fatal("valid surrogate pair rejected")
	}
	if _, e := DecodeStrictJSON([]byte(`{"a":{"b":1,"b":2}}`)); e == nil {
		t.Fatal("nested duplicate accepted")
	}
}
func TestClientPythonISODateGolden(t *testing.T) {
	cases := map[string]string{"2026-11-06 10:30:00": "2026-11-06T10:30:00", "2026-11-06T10:30:00Z": "2026-11-06T10:30:00+00:00", "2026-11-06T10:30:00.1+05:00": "2026-11-06T10:30:00.100000+05:00", "20261106T103000,1234567": "2026-11-06T10:30:00.123456", "2026-11-06": "2026-11-06T00:00:00", "2026-W45-5T10:30": "2026-11-06T10:30:00", "2026W455T1030": "2026-11-06T10:30:00", "2026-11-06🔑10:30:00+05:30:04.5": "2026-11-06T10:30:00+05:30:04.500000"}
	for raw, want := range cases {
		got := scannedAt(raw)
		if got == nil || *got != want {
			t.Fatalf("date %q got=%v want=%s", raw, got, want)
		}
	}
	for _, raw := range []any{nil, 1, "not-a-date", "2026-02-30T10:00:00", "2026-11-06T24:00:00", "2026-11-06T10:00:60", "2026-11-06T", "2026-11-06T10:00:00+24:00", "2026-W455T10:30", "2026W45-5T10:30", "9999-W52-7T10:30"} {
		if scannedAt(raw) != nil {
			t.Fatalf("invalid date accepted %v", raw)
		}
	}
}
func TestClientProcessRequestValidationDoesNotSendCredentials(t *testing.T) {
	config := ClientConfig{Origin: "https://university.test", MiniappOrigin: "https://miniapp.test"}
	for _, raw := range []string{`{"username":"a","password":"b","extra":0}`, `{"username":"a","password":"b","qr":"bad"}`, `{"username":"a","username":"b","password":"c","qr":"bad"}`} {
		got := ProcessOperation(context.Background(), config, "/submit", []byte(raw))
		if got["ok"] != false {
			t.Fatal("invalid body accepted")
		}
		wire, _ := json.Marshal(got)
		if strings.Contains(string(wire), "password") {
			t.Fatal("credentials in envelope")
		}
	}
	got := ProcessOperation(context.Background(), config, "/status", []byte(`{}`))
	if got["ok"] != true || got["mode"] != "direct" {
		t.Fatal(got)
	}
}

// Fixtures are generated by the retained Python client with httpx.MockTransport.
// No university endpoint or credentials are involved in this differential test.
func TestClientPythonDifferentialFixtures(t *testing.T) {
	raw, e := os.ReadFile("testdata/client_parity_fixtures.json")
	if e != nil {
		t.Fatal(e)
	}
	type goldenReply struct {
		Status  int               `json:"status"`
		Body    string            `json:"body"`
		Headers map[string]string `json:"headers"`
	}
	type golden struct {
		Name      string         `json:"name"`
		Operation string         `json:"operation"`
		Config    ClientConfig   `json:"config"`
		Body      map[string]any `json:"body"`
		Replies   []goldenReply  `json:"replies"`
		Expected  any            `json:"expected"`
		Requests  any            `json:"requests"`
	}
	var fixtures []golden
	if e = json.Unmarshal(raw, &fixtures); e != nil {
		t.Fatal(e)
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			tr := &fixtureTransport{}
			for _, r := range f.Replies {
				headers := http.Header{}
				for k, v := range r.Headers {
					headers.Set(k, v)
				}
				tr.replies = append(tr.replies, clientReply{status: r.Status, body: r.Body, headers: headers})
			}
			body, _ := json.Marshal(f.Body)
			got := processOperationWithClient(context.Background(), f.Config, f.Operation, body, func(config ClientConfig) (*Client, error) { return newClient(config, tr) })
			actual, _ := json.Marshal(got)
			expected, _ := json.Marshal(f.Expected)
			var a, b any
			_ = json.Unmarshal(actual, &a)
			_ = json.Unmarshal(expected, &b)
			if !reflect.DeepEqual(a, b) {
				t.Errorf("Python/Go envelope differs\nGo %s\nPy %s", actual, expected)
			}
			requests := []any{}
			for _, r := range tr.requests {
				headers := map[string]string{}
				for _, k := range []string{"accept", "accept-encoding", "origin", "referer", "user-agent", "content-type", "token", "authorization", "cookie"} {
					headers[k] = r.headers.Get(k)
				}
				q, _ := url.ParseQuery(r.query)
				query := map[string]string{}
				for k := range q {
					query[k] = q.Get(k)
				}
				var content any = r.body
				if headers["content-type"] == "application/json" {
					_ = json.Unmarshal([]byte(r.body), &content)
				}
				requests = append(requests, map[string]any{"method": r.method, "path": r.path, "raw_path": r.rawPath, "query": query, "body": content, "headers": headers})
			}
			ar, _ := json.Marshal(requests)
			er, _ := json.Marshal(f.Requests)
			_ = json.Unmarshal(ar, &a)
			_ = json.Unmarshal(er, &b)
			if !reflect.DeepEqual(a, b) {
				t.Errorf("Python/Go requests differ\nGo %s\nPy %s", ar, er)
			}
		})
	}
}
