package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	platonus "github.com/abzalnurlanuly/platonus-go"
)

const MaxBodyBytes = 16 * 1024
const MaxImageBodyBytes = 8 * 1024 * 1024

type ImageDecoder func(context.Context, []byte) (platonus.DecodedQR, error)

type AccountClient interface {
	Login(context.Context, string, string) error
	GetProfile(context.Context) (platonus.AccountProfile, error)
	LocationRequired(context.Context, platonus.AttendanceQR) (bool, error)
	Submit(context.Context, platonus.AttendanceQR) (platonus.AttendanceResult, error)
	Close()
}

type Factory func(platonus.ClientConfig) (AccountClient, error)

type Config struct {
	Client           platonus.ClientConfig
	Token            string
	Concurrency      int
	OperationTimeout time.Duration
	DecodeImage      ImageDecoder
}

type Handler struct {
	config  Config
	clients Factory
	slots   chan struct{}
}

func New(config Config, factory Factory) (*Handler, error) {
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`).MatchString(config.Token) {
		return nil, errors.New("PLATONUS_WORKER_TOKEN must contain 32–256 URL-safe characters")
	}
	if err := platonus.ValidateClientConfig(config.Client); err != nil {
		return nil, errors.New("valid university and mini-app HTTPS origins are required")
	}
	if config.Concurrency == 0 {
		config.Concurrency = 4
	}
	if config.Concurrency < 1 || config.Concurrency > 28 {
		return nil, errors.New("concurrency must be between 1 and 28")
	}
	if config.OperationTimeout == 0 {
		config.OperationTimeout = 30 * time.Second
	}
	if config.OperationTimeout < 0 || config.OperationTimeout > 30*time.Second {
		return nil, errors.New("operation timeout must not exceed 30 seconds")
	}
	if factory == nil {
		factory = func(config platonus.ClientConfig) (AccountClient, error) { return platonus.NewClient(config) }
	}
	if config.DecodeImage == nil {
		config.DecodeImage = platonus.DecodeImage
	}
	return &Handler{config: config, clients: factory, slots: make(chan struct{}, config.Concurrency)}, nil
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func failure(code string) map[string]any {
	return map[string]any{"ok": false, "error": map[string]any{"code": code, "retryable": false}}
}

var safeCodes = map[string]bool{
	"qr_expired": true, "already_recorded": true, "session_expired": true,
	"attendance_rejected": true, "needs_location": true, "invalid_credentials": true,
	"invalid_request": true, "unsupported_qr": true, "invalid_qr": true,
	"submission_unknown": true, "upstream_unavailable": true, "upstream_rejected": true,
	"rate_limited": true, "api_changed": true, "operation_failed": true,
	"client_closed": true, "not_authenticated": true,
	"invalid_image": true, "image_too_large": true, "no_qr_found": true,
	"decode_timeout": true, "decode_failed": true,
	"ambiguous_qr": true,
}

func operationError(err error, submission bool) map[string]any {
	code := "operation_failed"
	if submission {
		code = "submission_unknown"
	}
	detail := map[string]any{"code": code, "retryable": false}
	var upstream *platonus.PlatonusError
	if errors.As(err, &upstream) && safeCodes[upstream.Code] {
		detail["code"] = upstream.Code
		detail["retryable"] = upstream.Retryable && !submission
		if upstream.UpstreamStatus != nil && *upstream.UpstreamStatus >= 100 && *upstream.UpstreamStatus <= 599 {
			detail["upstream_status"] = *upstream.UpstreamStatus
		}
	}
	return map[string]any{"ok": false, "error": detail}
}

func (handler *Handler) acquire(count int) bool {
	for i := 0; i < count; i++ {
		select {
		case handler.slots <- struct{}{}:
		default:
			for j := 0; j < i; j++ {
				<-handler.slots
			}
			return false
		}
	}
	return true
}

func printable(value string) bool {
	for _, character := range value {
		if !unicode.IsPrint(character) {
			return false
		}
	}
	return utf8.ValidString(value)
}

func credentials(body map[string]any) (string, string, bool) {
	username, uok := body["username"].(string)
	password, pok := body["password"].(string)
	trimmed := strings.TrimSpace(username)
	return trimmed, password, uok && pok && utf8.RuneCountInString(trimmed) >= 1 &&
		utf8.RuneCountInString(trimmed) <= 256 && utf8.RuneCountInString(password) >= 1 &&
		utf8.RuneCountInString(password) <= 1024 && printable(username) && printable(password)
}

func fields(body map[string]any, names ...string) bool {
	if len(body) != len(names) {
		return false
	}
	for _, name := range names {
		if _, exists := body[name]; !exists {
			return false
		}
	}
	return true
}

func (handler *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	submission := request.URL.Path == "/submit"
	defer func() {
		if recover() != nil {
			writeJSON(response, http.StatusOK, operationError(errors.New("operation failed"), submission))
		}
	}()
	if request.URL.RawQuery != "" || request.URL.EscapedPath() != request.URL.Path {
		writeJSON(response, http.StatusNotFound, failure("not_found"))
		return
	}
	if request.URL.Path == "/health" {
		if request.Method != http.MethodGet {
			response.Header().Set("Allow", http.MethodGet)
			writeJSON(response, http.StatusMethodNotAllowed, failure("method_not_allowed"))
		} else {
			writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		}
		return
	}
	path := request.URL.Path
	if path != "/status" && path != "/login" && path != "/profile" && path != "/location-required" && path != "/submit" && path != "/qr/parse" && path != "/decode" {
		writeJSON(response, http.StatusNotFound, failure("not_found"))
		return
	}
	if request.Method != http.MethodPost {
		response.Header().Set("Allow", http.MethodPost)
		writeJSON(response, http.StatusMethodNotAllowed, failure("method_not_allowed"))
		return
	}
	authorization := request.Header.Values("Authorization")
	if len(authorization) != 1 || len(authorization[0]) > 512 || subtle.ConstantTimeCompare([]byte(authorization[0]), []byte("Bearer "+handler.config.Token)) != 1 {
		writeJSON(response, http.StatusUnauthorized, failure("unauthorized"))
		return
	}
	if request.ContentLength < 0 || len(request.TransferEncoding) > 0 || request.Header.Get("Content-Encoding") != "" || request.Header.Get("Expect") != "" {
		writeJSON(response, http.StatusBadRequest, failure("invalid_request"))
		return
	}
	limit := MaxBodyBytes
	if path == "/decode" {
		limit = MaxImageBodyBytes
	}
	if request.ContentLength > int64(limit) {
		writeJSON(response, http.StatusRequestEntityTooLarge, failure("request_too_large"))
		return
	}
	contentType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	allowedType := contentType == "application/json"
	if path == "/decode" {
		allowedType = contentType == "application/octet-stream" || contentType == "image/png" || contentType == "image/jpeg" || contentType == "image/webp"
	}
	if err != nil || !allowedType {
		writeJSON(response, http.StatusUnsupportedMediaType, failure("invalid_content_type"))
		return
	}
	count := 1
	if path == "/profile" || path == "/decode" {
		count = handler.config.Concurrency
	}
	if !handler.acquire(count) {
		response.Header().Set("Retry-After", "1")
		writeJSON(response, http.StatusServiceUnavailable, failure("worker_busy"))
		return
	}
	defer func() {
		for i := 0; i < count; i++ {
			<-handler.slots
		}
	}()
	raw, err := io.ReadAll(io.LimitReader(request.Body, int64(limit)+1))
	defer func() { clear(raw) }()
	if err != nil || len(raw) > limit || int64(len(raw)) != request.ContentLength {
		writeJSON(response, http.StatusBadRequest, failure("invalid_request"))
		return
	}
	if path == "/decode" {
		ctx, cancel := context.WithTimeout(request.Context(), 10*time.Second)
		defer cancel()
		result, err := handler.config.DecodeImage(ctx, raw)
		if err != nil {
			writeJSON(response, http.StatusOK, operationError(err, false))
		} else {
			writeJSON(response, http.StatusOK, map[string]any{
				"ok": true, "qr": result.QR, "fingerprint": result.Fingerprint,
				"width": result.Width, "height": result.Height, "format": result.Format,
			})
		}
		return
	}
	parsed, err := platonus.DecodeStrictJSON(raw)
	body, ok := parsed.(map[string]any)
	if err != nil || !ok {
		writeJSON(response, http.StatusBadRequest, failure("invalid_request"))
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), handler.config.OperationTimeout)
	defer cancel()
	writeJSON(response, http.StatusOK, handler.execute(ctx, path, body))
}

func (handler *Handler) execute(ctx context.Context, path string, body map[string]any) map[string]any {
	if path == "/status" {
		if !fields(body) {
			return failure("invalid_request")
		}
		return map[string]any{"ok": true, "mode": "direct", "max_concurrency": handler.config.Concurrency}
	}
	if path == "/qr/parse" {
		if !fields(body, "qr") {
			return failure("invalid_request")
		}
		raw, ok := body["qr"].(string)
		if !ok {
			return failure("unsupported_qr")
		}
		qr, err := platonus.ParseQR(raw)
		if err != nil {
			return operationError(err, false)
		}
		return map[string]any{"ok": true, "qr": qr, "fingerprint": platonus.Fingerprint(qr)}
	}
	withQR := path == "/location-required" || path == "/submit"
	if !withQR && !fields(body, "username", "password") || withQR && !fields(body, "username", "password", "qr") {
		return failure("invalid_request")
	}
	username, password, ok := credentials(body)
	if !ok {
		return failure("invalid_credentials")
	}
	var qr platonus.AttendanceQR
	if withQR {
		raw, valid := body["qr"].(string)
		if !valid {
			return failure("unsupported_qr")
		}
		var err error
		qr, err = platonus.ParseQR(raw)
		if err != nil {
			return operationError(err, false)
		}
	}
	client, err := handler.clients(handler.config.Client)
	if err != nil {
		return operationError(err, path == "/submit")
	}
	defer client.Close()
	if err = client.Login(ctx, username, password); err != nil {
		return operationError(err, path == "/submit")
	}
	delete(body, "username")
	delete(body, "password")
	username, password = "", ""
	switch path {
	case "/login":
		return map[string]any{"ok": true, "authenticated": true}
	case "/profile":
		profile, err := client.GetProfile(ctx)
		if err != nil {
			return operationError(err, false)
		}
		value := map[string]any{"display_name": profile.Name, "student_id": profile.StudentID, "person_type": profile.PersonType}
		if profile.FirstName != nil && profile.LastName != nil {
			value["first_name"], value["last_name"] = *profile.FirstName, *profile.LastName
		}
		if profile.FullName != nil {
			value["full_name"] = *profile.FullName
		}
		if profile.Patronymic != nil {
			value["patronymic"] = *profile.Patronymic
		}
		return map[string]any{"ok": true, "profile": value}
	case "/location-required":
		required, err := client.LocationRequired(ctx, qr)
		if err != nil {
			return operationError(err, false)
		}
		return map[string]any{"ok": true, "location_required": required}
	case "/submit":
		result, err := client.Submit(ctx, qr)
		if err != nil {
			return operationError(err, true)
		}
		return map[string]any{"ok": true, "result": result}
	}
	return failure("invalid_request")
}

func Server(address string, handler http.Handler) *http.Server {
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 50 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 16 * 1024}
}
