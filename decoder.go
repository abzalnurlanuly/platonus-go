package platonus

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"

	"github.com/makiuchi-d/gozxing"
	multiqr "github.com/makiuchi-d/gozxing/multi/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode"
	_ "golang.org/x/image/webp"
)

const MaxImageBytes = 8 * 1024 * 1024
const MaxImageDimension = 8192
const MaxImagePixels = 16 * 1024 * 1024

type DecodedQR struct {
	QR          AttendanceQR `json:"qr"`
	Fingerprint string       `json:"fingerprint"`
	Width       int          `json:"width"`
	Height      int          `json:"height"`
	Format      string       `json:"format"`
}

func imageError(code string) *PlatonusError {
	message := map[string]string{
		"invalid_image":   "Provide a valid static PNG, JPEG or WebP image.",
		"image_too_large": "The image exceeds the supported size or dimensions.",
		"no_qr_found":     "No readable QR code was found in the image.",
		"ambiguous_qr":    "The image contains different supported attendance codes.",
		"decode_timeout":  "Image decoding was cancelled or timed out.",
	}[code]
	return apiError(code, message, 0, false)
}

type imageReader struct {
	ctx context.Context
	io.Reader
}

func (reader imageReader) Read(data []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.Reader.Read(data)
}

func staticPNG(data []byte) bool {
	for at := 8; at+12 <= len(data); {
		size := uint64(binary.BigEndian.Uint32(data[at : at+4]))
		if size > uint64(len(data)-at-12) {
			return false
		}
		tag := string(data[at+4 : at+8])
		if tag == "acTL" || tag == "fcTL" || tag == "fdAT" {
			return false
		}
		if tag == "IEND" {
			return size == 0
		}
		at += int(size) + 12
	}
	return false
}

func staticWebP(data []byte) bool {
	if len(data) < 12 || uint64(binary.LittleEndian.Uint32(data[4:8]))+8 != uint64(len(data)) {
		return false
	}
	for at := 12; at+8 <= len(data); {
		size := uint64(binary.LittleEndian.Uint32(data[at+4 : at+8]))
		if size > uint64(len(data)-at-8) {
			return false
		}
		tag := string(data[at : at+4])
		if tag == "ANIM" || tag == "ANMF" || tag == "VP8X" && size > 0 && data[at+8]&2 != 0 {
			return false
		}
		at += int(size) + 8 + int(size&1)
		if at == len(data) {
			return true
		}
	}
	return false
}

func DecodeImage(ctx context.Context, data []byte) (decoded DecodedQR, err error) {
	defer func() {
		if recover() != nil {
			decoded, err = DecodedQR{}, imageError("invalid_image")
		}
	}()
	if ctx == nil || ctx.Err() != nil {
		return decoded, imageError("decode_timeout")
	}
	if len(data) > MaxImageBytes {
		return decoded, imageError("image_too_large")
	}
	config, format, failure := image.DecodeConfig(imageReader{ctx, bytes.NewReader(data)})
	if ctx.Err() != nil {
		return decoded, imageError("decode_timeout")
	}
	if failure != nil || format != "png" && format != "jpeg" && format != "webp" {
		return decoded, imageError("invalid_image")
	}
	if config.Width < 1 || config.Height < 1 || config.Width > MaxImageDimension || config.Height > MaxImageDimension ||
		int64(config.Width)*int64(config.Height) > MaxImagePixels {
		return decoded, imageError("image_too_large")
	}
	if format == "png" && !staticPNG(data) || format == "webp" && !staticWebP(data) {
		return decoded, imageError("invalid_image")
	}
	img, actualFormat, failure := image.Decode(imageReader{ctx, bytes.NewReader(data)})
	if ctx.Err() != nil {
		return decoded, imageError("decode_timeout")
	}
	if failure != nil || actualFormat != format || img.Bounds().Dx() != config.Width || img.Bounds().Dy() != config.Height {
		return decoded, imageError("invalid_image")
	}
	source := gozxing.NewLuminanceSourceFromImage(img)
	valid := make(map[string]AttendanceQR)
	found := false
	hints := map[gozxing.DecodeHintType]interface{}{gozxing.DecodeHintType_TRY_HARDER: true}
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return decoded, imageError("decode_timeout")
		}
		current := source
		if attempt == 1 {
			current = source.Invert()
		}
		bitmap, failure := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(current))
		if failure != nil {
			continue
		}
		results, _ := multiqr.NewQRCodeMultiReader().DecodeMultiple(bitmap, hints)
		if len(results) == 0 {
			if single, failure := qrcode.NewQRCodeReader().Decode(bitmap, hints); failure == nil {
				results = append(results, single)
			}
		}
		for _, result := range results {
			if result == nil {
				continue
			}
			found = true
			qr, failure := ParseQR(result.GetText())
			if failure != nil {
				continue
			}
			key := Fingerprint(qr)
			previous, exists := valid[key]
			if !exists || !previous.LocationFlag && qr.LocationFlag {
				valid[key] = qr
			}
		}
	}
	if ctx.Err() != nil {
		return decoded, imageError("decode_timeout")
	}
	if len(valid) > 1 {
		return decoded, imageError("ambiguous_qr")
	}
	for fingerprint, qr := range valid {
		return DecodedQR{QR: qr, Fingerprint: fingerprint, Width: config.Width, Height: config.Height, Format: format}, nil
	}
	if found {
		return decoded, unsupportedQR()
	}
	return decoded, imageError("no_qr_found")
}
