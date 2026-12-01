package platonus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaxQRChars = 4096
const MaxCodeBytes = 1024

func unsupportedQR() *PlatonusError {
	return apiError("unsupported_qr", "The QR code is not a supported attendance code.", 0, false)
}
func ParseQR(raw string) (AttendanceQR, error) {
	if raw == "" || utf8.RuneCountInString(raw) > MaxQRChars {
		return AttendanceQR{}, unsupportedQR()
	}
	v, err := DecodeStrictJSON([]byte(raw))
	if err != nil {
		return AttendanceQR{}, unsupportedQR()
	}
	obj, ok := v.(map[string]any)
	if !ok || len(obj) != 3 {
		return AttendanceQR{}, unsupportedQR()
	}
	code, cok := obj["c"].(string)
	flag, fok := booleanValue(obj["l"])
	_, integerFlag := obj["l"].(json.Number)
	if obj["a"] != "j" || !cok || strings.TrimSpace(code) == "" || len(code) > MaxCodeBytes || !fok || !integerFlag {
		return AttendanceQR{}, unsupportedQR()
	}
	for _, r := range code {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) || (r >= 0xd800 && r <= 0xdfff) {
			return AttendanceQR{}, unsupportedQR()
		}
	}
	l := 0
	if flag {
		l = 1
	}
	canonical := fmt.Sprintf("{\"a\":\"j\",\"c\":%s,\"l\":%d}", pythonJSONString(code), l)
	return AttendanceQR{canonical, code, "journal", flag}, nil
}
func Fingerprint(qr AttendanceQR) string {
	sum := sha256.Sum256([]byte("journal\x00" + qr.Code))
	return hex.EncodeToString(sum[:])
}
func validateQR(qr AttendanceQR) error {
	v, e := ParseQR(qr.Raw)
	if e != nil || v != qr {
		return apiError("invalid_qr", "The QR payload is not a supported attendance code.", 0, false)
	}
	return nil
}
func pythonJSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString("\\\"")
		case '\\':
			b.WriteString("\\\\")
		case '\b':
			b.WriteString("\\b")
		case '\f':
			b.WriteString("\\f")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if r < 32 {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
