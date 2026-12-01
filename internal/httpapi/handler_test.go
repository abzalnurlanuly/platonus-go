package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	platonus "github.com/abzalnurlanuly/platonus-go"
)

const testToken = "test_token_only_01234567890123456789"
const qrBody = `{"a":"j","c":"fixture-code","l":0}`

type mockClient struct {
	login    func(context.Context, string, string) error
	profile  func(context.Context) (platonus.AccountProfile, error)
	location func(context.Context, platonus.AttendanceQR) (bool, error)
	submit   func(context.Context, platonus.AttendanceQR) (platonus.AttendanceResult, error)
	close    func()
}

func (client *mockClient) Login(ctx context.Context, username, password string) error {
	if client.login != nil {
		return client.login(ctx, username, password)
	}
	return nil
}
func (client *mockClient) GetProfile(ctx context.Context) (platonus.AccountProfile, error) {
	if client.profile != nil {
		return client.profile(ctx)
	}
	return platonus.AccountProfile{Name: "Test Student"}, nil
}
func (client *mockClient) LocationRequired(ctx context.Context, qr platonus.AttendanceQR) (bool, error) {
	if client.location != nil {
		return client.location(ctx, qr)
	}
	return true, nil
}
func (client *mockClient) Submit(ctx context.Context, qr platonus.AttendanceQR) (platonus.AttendanceResult, error) {
	if client.submit != nil {
		return client.submit(ctx, qr)
	}
	return platonus.AttendanceResult{Success: true, Message: "Confirmed"}, nil
}
func (client *mockClient) Close() {
	if client.close != nil {
		client.close()
	}
}
func config() Config {
	return Config{Token: testToken, Client: platonus.ClientConfig{Origin: "https://university.test", MiniappOrigin: "https://miniapp.test", Language: 1}}
}
func newHandler(t *testing.T, config Config, factory Factory) *Handler {
	t.Helper()
	handler, err := New(config, factory)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}
func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
func object(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}
func code(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	return object(t, response)["error"].(map[string]any)["code"].(string)
}
func input(qr bool) string {
	body := map[string]string{"username": "fixture-user", "password": "fixture-password"}
	if qr {
		body["qr"] = qrBody
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

func TestHealthReadinessAndParseStayLocal(t *testing.T) {
	var calls atomic.Int32
	handler := newHandler(t, config(), func(platonus.ClientConfig) (AccountClient, error) { calls.Add(1); return &mockClient{}, nil })
	for _, operation := range []struct{ method, path, body string }{
		{http.MethodGet, "/health", ""}, {http.MethodPost, "/status", "{}"},
		{http.MethodPost, "/qr/parse", `{"qr":"{\"a\":\"j\",\"c\":\"fixture-code\",\"l\":0}"}`},
	} {
		response := request(handler, operation.method, operation.path, operation.body)
		if response.Code != 200 || object(t, response)["ok"] != true {
			t.Fatal(response.Code, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("private response cache policy missing")
		}
	}
	parsed := object(t, request(handler, "POST", "/qr/parse", `{"qr":"{\"a\":\"j\",\"c\":\"fixture-code\",\"l\":0}"}`))
	qr, _ := platonus.ParseQR(qrBody)
	if parsed["fingerprint"] != platonus.Fingerprint(qr) || calls.Load() != 0 {
		t.Fatal("local operation contacted upstream")
	}
}

type forbiddenBody struct{ read bool }

func (body *forbiddenBody) Read([]byte) (int, error) {
	body.read = true
	return 0, errors.New("body was read")
}
func (*forbiddenBody) Close() error { return nil }

func TestAuthenticationBeforeBodyRead(t *testing.T) {
	handler := newHandler(t, config(), nil)
	for _, auth := range [][]string{nil, {"Bearer wrong"}, {"Bearer " + testToken, "Bearer " + testToken}} {
		body := &forbiddenBody{}
		r := httptest.NewRequest("POST", "/profile", nil)
		r.Body, r.ContentLength = body, 20
		for _, value := range auth {
			r.Header.Add("Authorization", value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 401 || body.read {
			t.Fatal(w.Code, body.read)
		}
	}
}

func TestStrictInputNeverCreatesUpstreamClient(t *testing.T) {
	var calls atomic.Int32
	handler := newHandler(t, config(), func(platonus.ClientConfig) (AccountClient, error) { calls.Add(1); return &mockClient{}, nil })
	for _, body := range []string{
		`{"username":"a","username":"b","password":"p"}`, `[]`, `{`,
		`{"username":"a","password":"p","origin":"https://evil.test"}`,
		`{"username":"a","password":"\n"}`, `{"username":1,"password":"p"}`,
		`{"username":"a","password":"p","qr":"not-json"}`,
	} {
		path := "/profile"
		if strings.Contains(body, `"qr"`) {
			path = "/submit"
		}
		response := request(handler, "POST", path, body)
		if object(t, response)["ok"] != false {
			t.Fatal(body, response.Body.String())
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input reached the client factory")
	}
	for _, item := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/profile", 405}, {"POST", "/health", 405}, {"POST", "/unknown", 404},
		{"POST", "/status?x=1", 404}, {"POST", "/qr%2Fparse", 404},
	} {
		if result := request(handler, item.method, item.path, "{}"); result.Code != item.want {
			t.Fatal(item.path, result.Code)
		}
	}
}

func TestBodyTypeEncodingAndSizeLimits(t *testing.T) {
	handler := newHandler(t, config(), nil)
	for _, testCase := range []struct {
		size                  int
		contentType, encoding string
		length                int64
		want                  int
	}{
		{MaxBodyBytes + 1, "application/json", "", MaxBodyBytes + 1, 413},
		{2, "text/plain", "", 2, 415}, {2, "application/json", "gzip", 2, 400},
		{2, "application/json", "", -1, 400}, {2, "application/json", "", 3, 400},
	} {
		r := httptest.NewRequest("POST", "/status", strings.NewReader(strings.Repeat(" ", testCase.size)))
		r.ContentLength = testCase.length
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set("Content-Type", testCase.contentType)
		r.Header.Set("Content-Encoding", testCase.encoding)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != testCase.want {
			t.Fatal(testCase, w.Code, w.Body.String())
		}
	}
}

func TestLoginProfileLocationAndSubmitContracts(t *testing.T) {
	var logins, closed atomic.Int32
	first, last, id, kind := "Test", "Student", "42", "student"
	full, patronymic := "Student Test Example", "Example"
	handler := newHandler(t, config(), func(got platonus.ClientConfig) (AccountClient, error) {
		if got.Origin != "https://university.test" {
			t.Fatal("configuration changed")
		}
		return &mockClient{login: func(_ context.Context, username, password string) error {
			if username != "fixture-user" || password != "fixture-password" {
				t.Fatal("credentials changed")
			}
			logins.Add(1)
			return nil
		}, profile: func(context.Context) (platonus.AccountProfile, error) {
			return platonus.AccountProfile{Name: "Test Student", FirstName: &first, LastName: &last, StudentID: &id, PersonType: &kind, FullName: &full, Patronymic: &patronymic}, nil
		}, close: func() { closed.Add(1) }}, nil
	})
	login := object(t, request(handler, "POST", "/login", input(false)))
	if login["authenticated"] != true || len(login) != 2 {
		t.Fatal(login)
	}
	profile := object(t, request(handler, "POST", "/profile", input(false)))["profile"].(map[string]any)
	if profile["display_name"] != "Test Student" || profile["first_name"] != first || profile["student_id"] != "42" {
		t.Fatal(profile)
	}
	if profile["full_name"] != full || profile["patronymic"] != patronymic || len(profile) != 7 {
		t.Fatal(profile)
	}
	location := object(t, request(handler, "POST", "/location-required", input(true)))
	if location["location_required"] != true {
		t.Fatal(location)
	}
	submission := object(t, request(handler, "POST", "/submit", input(true)))
	if submission["result"].(map[string]any)["success"] != true {
		t.Fatal(submission)
	}
	if logins.Load() != 4 || closed.Load() != 4 {
		t.Fatal(logins.Load(), closed.Load())
	}
}

func TestLocationRequirementErrorIsPreserved(t *testing.T) {
	var submits atomic.Int32
	handler := newHandler(t, config(), func(platonus.ClientConfig) (AccountClient, error) {
		return &mockClient{submit: func(context.Context, platonus.AttendanceQR) (platonus.AttendanceResult, error) {
			submits.Add(1)
			return platonus.AttendanceResult{}, &platonus.PlatonusError{Code: "needs_location", Message: "private text"}
		}}, nil
	})
	response := request(handler, "POST", "/submit", input(true))
	if code(t, response) != "needs_location" || submits.Load() != 1 || strings.Contains(response.Body.String(), "private text") {
		t.Fatal(response.Body.String())
	}
}

func TestProfileDoesNotInventMissingNameParts(t *testing.T) {
	handler := newHandler(t, config(), func(platonus.ClientConfig) (AccountClient, error) {
		return &mockClient{}, nil
	})
	value := object(t, request(handler, "POST", "/profile", input(false)))["profile"].(map[string]any)
	for _, key := range []string{"full_name", "patronymic", "first_name", "last_name", "token", "auth_token", "photo"} {
		if _, exists := value[key]; exists {
			t.Fatal("unexpected profile field", key)
		}
	}
	if len(value) != 3 || value["display_name"] != "Test Student" {
		t.Fatal(value)
	}
}

func TestWriteUncertaintyAndNoRetry(t *testing.T) {
	for _, err := range []error{
		errors.New("private network details"),
		&platonus.PlatonusError{Code: "rate_limited", Retryable: true},
		&platonus.PlatonusError{Code: "private-upstream-code", Message: "private response"},
	} {
		var submits atomic.Int32
		handler := newHandler(t, config(), func(platonus.ClientConfig) (AccountClient, error) {
			return &mockClient{submit: func(context.Context, platonus.AttendanceQR) (platonus.AttendanceResult, error) {
				submits.Add(1)
				return platonus.AttendanceResult{}, err
			}}, nil
		})
		response := request(handler, "POST", "/submit", input(true))
		detail := object(t, response)["error"].(map[string]any)
		if submits.Load() != 1 || detail["retryable"] != false || strings.Contains(response.Body.String(), "private") {
			t.Fatal(response.Body.String())
		}
		if _, ok := err.(*platonus.PlatonusError); !ok && detail["code"] != "submission_unknown" {
			t.Fatal(detail)
		}
	}
}

func TestConcurrencyAdmissionAndProfileReservation(t *testing.T) {
	entered, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan *httptest.ResponseRecorder, 1)
	cfg := config()
	cfg.Concurrency = 2
	var factories atomic.Int32
	handler := newHandler(t, cfg, func(platonus.ClientConfig) (AccountClient, error) {
		factories.Add(1)
		return &mockClient{submit: func(context.Context, platonus.AttendanceQR) (platonus.AttendanceResult, error) {
			entered <- struct{}{}
			<-release
			return platonus.AttendanceResult{Success: true}, nil
		}}, nil
	})
	go func() { done <- request(handler, "POST", "/submit", input(true)) }()
	<-entered
	response := request(handler, "POST", "/profile", input(false))
	if response.Code != 503 || code(t, response) != "worker_busy" || factories.Load() != 1 {
		t.Fatal(response.Code, response.Body.String())
	}
	if request(handler, "POST", "/status", "{}").Code != 200 {
		t.Fatal("failed reservation leaked capacity")
	}
	close(release)
	<-done
	if request(handler, "POST", "/profile", input(false)).Code != 200 || factories.Load() != 2 {
		t.Fatal("capacity was not released")
	}
}

func TestOperationDeadlinePreservesUnknownWrite(t *testing.T) {
	cfg := config()
	cfg.OperationTimeout = 20 * time.Millisecond
	var closed atomic.Int32
	handler := newHandler(t, cfg, func(platonus.ClientConfig) (AccountClient, error) {
		return &mockClient{submit: func(ctx context.Context, _ platonus.AttendanceQR) (platonus.AttendanceResult, error) {
			<-ctx.Done()
			return platonus.AttendanceResult{}, ctx.Err()
		}, close: func() { closed.Add(1) }}, nil
	})
	started := time.Now()
	response := request(handler, "POST", "/submit", input(true))
	if time.Since(started) > time.Second || code(t, response) != "submission_unknown" || closed.Load() != 1 {
		t.Fatal(response.Body.String())
	}
}

func TestRealHTTPRoundTripAndHeaderLimits(t *testing.T) {
	handler := newHandler(t, config(), nil)
	server := httptest.NewServer(handler)
	defer server.Close()
	r, _ := http.NewRequest("POST", server.URL+"/status", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if response.StatusCode != 200 || !strings.Contains(string(data), `"max_concurrency":4`) {
		t.Fatal(response.StatusCode, string(data))
	}
	configured := Server("127.0.0.1:8090", handler)
	if configured.ReadHeaderTimeout != 5*time.Second || configured.ReadTimeout != 15*time.Second || configured.WriteTimeout != 50*time.Second {
		t.Fatal("missing HTTP deadlines")
	}
}

func TestConfigurationValidation(t *testing.T) {
	for _, mutate := range []func(*Config){
		func(c *Config) { c.Token = "" }, func(c *Config) { c.Token = strings.Repeat("x", 257) },
		func(c *Config) { c.Concurrency = 29 }, func(c *Config) { c.Concurrency = -1 },
		func(c *Config) { c.Client.Origin = "http://university.test" }, func(c *Config) { c.OperationTimeout = time.Minute },
	} {
		c := config()
		mutate(&c)
		if _, err := New(c, nil); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
