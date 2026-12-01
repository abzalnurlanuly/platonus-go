package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	platonus "github.com/abzalnurlanuly/platonus-go"
)

func decodeRequest(handler http.Handler, body string, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/decode", strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestDecodeAuthenticationAndLimitsBeforeBodyRead(t *testing.T) {
	handler := newHandler(t, config(), nil)
	for _, item := range []struct {
		auth, media string
		length      int64
		want        int
	}{
		{"", "image/png", 1, 401},
		{"Bearer " + testToken, "image/png", MaxImageBodyBytes + 1, 413},
		{"Bearer " + testToken, "application/json", 1, 415},
		{"Bearer " + testToken, "image/gif", 1, 415},
	} {
		body := &forbiddenBody{}
		r := httptest.NewRequest(http.MethodPost, "/decode", nil)
		r.Body, r.ContentLength = body, item.length
		r.Header.Set("Authorization", item.auth)
		r.Header.Set("Content-Type", item.media)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != item.want || body.read {
			t.Fatal(w.Code, item.want, body.read)
		}
	}
}

func TestDecodeReturnsQRWithoutOpeningAccount(t *testing.T) {
	qr, _ := platonus.ParseQR(qrBody)
	var calls atomic.Int32
	settings := config()
	settings.DecodeImage = func(ctx context.Context, data []byte) (platonus.DecodedQR, error) {
		if string(data) != "synthetic-image" {
			t.Fatal("image input changed")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("decoder context needs a deadline")
		}
		return platonus.DecodedQR{QR: qr, Fingerprint: platonus.Fingerprint(qr), Width: 320, Height: 240, Format: "png"}, nil
	}
	handler := newHandler(t, settings, func(platonus.ClientConfig) (AccountClient, error) {
		calls.Add(1)
		return nil, errors.New("account must not open")
	})
	for _, media := range []string{"application/octet-stream", "image/png", "image/jpeg", "image/webp"} {
		response := decodeRequest(handler, "synthetic-image", media)
		value := object(t, response)
		if response.Code != 200 || value["ok"] != true || value["fingerprint"] != platonus.Fingerprint(qr) || value["width"] != float64(320) || value["qr"].(map[string]any)["raw"] != qr.Raw {
			t.Fatal(response.Code, value)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("decoder attempted an account operation")
	}
}

func TestDecodeReservesAllSlotsBeforeReadingBody(t *testing.T) {
	settings := config()
	settings.Concurrency = 4
	entered, release := make(chan struct{}), make(chan struct{})
	settings.DecodeImage = func(context.Context, []byte) (platonus.DecodedQR, error) {
		close(entered)
		<-release
		return platonus.DecodedQR{}, &platonus.PlatonusError{Code: "no_qr_found"}
	}
	handler := newHandler(t, settings, nil)
	done := make(chan struct{})
	go func() { defer close(done); decodeRequest(handler, "fake", "image/png") }()
	<-entered
	for _, path := range []string{"/decode", "/submit"} {
		body := &forbiddenBody{}
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.Body, r.ContentLength = body, 1
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set("Content-Type", "application/json")
		if path == "/decode" {
			r.Header.Set("Content-Type", "image/png")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 503 || body.read {
			t.Fatal(w.Code, body.read)
		}
	}
	close(release)
	<-done
	if len(handler.slots) != 0 {
		t.Fatal("decoder leaked admission slots")
	}
}

func TestDecodeErrorsExposeOnlySafeCodes(t *testing.T) {
	for _, failure := range []error{
		&platonus.PlatonusError{Code: "invalid_image", Message: "private-data"},
		&platonus.PlatonusError{Code: "decode_timeout", Message: "private-data"},
		&platonus.PlatonusError{Code: "ambiguous_qr", Message: "private-data"},
		errors.New("private-data"),
	} {
		settings := config()
		settings.DecodeImage = func(context.Context, []byte) (platonus.DecodedQR, error) { return platonus.DecodedQR{}, failure }
		response := decodeRequest(newHandler(t, settings, nil), "fake", "image/png")
		if response.Code != 200 || object(t, response)["ok"] != false || strings.Contains(response.Body.String(), "private-data") {
			t.Fatal(response.Code, response.Body.String())
		}
	}
}
