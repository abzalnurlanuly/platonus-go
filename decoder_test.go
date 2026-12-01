package platonus

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

const decoderPayload = `{"a":"j","c":"synthetic-image-code","l":0}`

func qrImage(t *testing.T, raw string) image.Image {
	t.Helper()
	img, err := qrcode.NewQRCodeWriter().Encode(raw, gozxing.BarcodeFormat_QR_CODE, 320, 320,
		map[gozxing.EncodeHintType]interface{}{gozxing.EncodeHintType_CHARACTER_SET: "UTF-8"})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func pngImage(t *testing.T, img image.Image) []byte {
	t.Helper()
	var output bytes.Buffer
	if err := png.Encode(&output, img); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func requireImageCode(t *testing.T, input []byte, expected string) {
	t.Helper()
	_, err := DecodeImage(context.Background(), input)
	var upstream *PlatonusError
	if !errors.As(err, &upstream) || upstream.Code != expected || upstream.Retryable || upstream.UpstreamStatus != nil {
		t.Fatalf("expected %s, got %v", expected, err)
	}
}

func TestDecodeImagePNGJPEGAndUnicode(t *testing.T) {
	for _, raw := range []string{decoderPayload, `{"a":"j","c":"қазақ-synthetic 🔑","l":1}`} {
		img := qrImage(t, raw)
		var jpg bytes.Buffer
		if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 92}); err != nil {
			t.Fatal(err)
		}
		for format, data := range map[string][]byte{"png": pngImage(t, img), "jpeg": jpg.Bytes()} {
			decoded, err := DecodeImage(context.Background(), data)
			expected, _ := ParseQR(raw)
			if err != nil || decoded.QR != expected || decoded.Fingerprint != Fingerprint(expected) ||
				decoded.Width != 320 || decoded.Height != 320 || decoded.Format != format {
				t.Fatalf("%s: %#v, %v", format, decoded, err)
			}
		}
	}
}

func TestDecodeImageRotatedAndInverted(t *testing.T) {
	source := qrImage(t, decoderPayload)
	for _, inverted := range []bool{false, true} {
		rotated := image.NewGray(image.Rect(0, 0, 320, 320))
		for y := 0; y < 320; y++ {
			for x := 0; x < 320; x++ {
				value := color.GrayModel.Convert(source.At(y, 319-x)).(color.Gray).Y
				if inverted {
					value = 255 - value
				}
				rotated.SetGray(x, y, color.Gray{Y: value})
			}
		}
		decoded, err := DecodeImage(context.Background(), pngImage(t, rotated))
		if err != nil || decoded.QR.Raw != decoderPayload {
			t.Fatal(inverted, decoded, err)
		}
	}
}

func joinedQR(t *testing.T, first, second string) []byte {
	t.Helper()
	canvas := image.NewGray(image.Rect(0, 0, 720, 360))
	for i := range canvas.Pix {
		canvas.Pix[i] = 255
	}
	draw.Draw(canvas, image.Rect(20, 20, 340, 340), qrImage(t, first), image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(380, 20, 700, 340), qrImage(t, second), image.Point{}, draw.Src)
	return pngImage(t, canvas)
}

func TestDecodeImageRejectsAmbiguousCodesAndDeduplicatesCopies(t *testing.T) {
	requireImageCode(t, joinedQR(t, decoderPayload, `{"a":"j","c":"another-image-code","l":0}`), "ambiguous_qr")
	decoded, err := DecodeImage(context.Background(), joinedQR(t, decoderPayload, decoderPayload))
	if err != nil || decoded.QR.Raw != decoderPayload {
		t.Fatal(decoded, err)
	}
	decoded, err = DecodeImage(context.Background(), joinedQR(t, decoderPayload, `{"a":"j","c":"synthetic-image-code","l":1}`))
	if err != nil || !decoded.QR.LocationFlag {
		t.Fatal("location must fail conservatively for conflicting flag copies", decoded, err)
	}
}

func TestDecodeImageFiltersNonAttendanceQRCodes(t *testing.T) {
	requireImageCode(t, pngImage(t, qrImage(t, "https://example.test/not-attendance")), "unsupported_qr")
	decoded, err := DecodeImage(context.Background(), joinedQR(t, "https://example.test/other", decoderPayload))
	if err != nil || decoded.QR.Raw != decoderPayload {
		t.Fatal(decoded, err)
	}
	blank := image.NewGray(image.Rect(0, 0, 64, 64))
	requireImageCode(t, pngImage(t, blank), "no_qr_found")
}

func oversizedPNG(t *testing.T, width, height uint32) []byte {
	t.Helper()
	data := append([]byte(nil), pngImage(t, image.NewGray(image.Rect(0, 0, 8, 8)))...)
	binary.BigEndian.PutUint32(data[16:20], width)
	binary.BigEndian.PutUint32(data[20:24], height)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func TestDecodeImageRejectsOversizedAndMalformedImagesBeforeAllocation(t *testing.T) {
	for _, size := range [][2]uint32{{8193, 1}, {1, 8193}, {5000, 4000}} {
		requireImageCode(t, oversizedPNG(t, size[0], size[1]), "image_too_large")
	}
	requireImageCode(t, oversizedPNG(t, 0xffffffff, 1), "invalid_image")
	requireImageCode(t, make([]byte, MaxImageBytes+1), "image_too_large")
	for _, data := range [][]byte{nil, []byte("not an image"), pngImage(t, qrImage(t, decoderPayload))[:48]} {
		requireImageCode(t, data, "invalid_image")
	}
	var gifData bytes.Buffer
	if err := gif.Encode(&gifData, qrImage(t, decoderPayload), nil); err != nil {
		t.Fatal(err)
	}
	requireImageCode(t, gifData.Bytes(), "invalid_image")
}

func TestDecodeImageRejectsAnimation(t *testing.T) {
	data := pngImage(t, qrImage(t, decoderPayload))
	control := make([]byte, 20)
	binary.BigEndian.PutUint32(control[:4], 8)
	copy(control[4:8], "acTL")
	binary.BigEndian.PutUint32(control[8:12], 2)
	binary.BigEndian.PutUint32(control[16:], crc32.ChecksumIEEE(control[4:16]))
	animated := append(append(append([]byte(nil), data[:33]...), control...), data[33:]...)
	requireImageCode(t, animated, "invalid_image")
}

func TestDecodeImageHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := DecodeImage(ctx, pngImage(t, qrImage(t, decoderPayload)))
	var upstream *PlatonusError
	if !errors.As(err, &upstream) || upstream.Code != "decode_timeout" {
		t.Fatal(err)
	}
}

func TestDecodeImageStaticWebP(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(syntheticWebPQR)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeImage(context.Background(), data)
	if err != nil || decoded.QR.Code != "webp-synthetic" || decoded.Format != "webp" {
		t.Fatal(decoded, err)
	}
	animation := append([]byte("ANIM"), 6, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	animated := append(append([]byte(nil), data...), animation...)
	binary.LittleEndian.PutUint32(animated[4:8], uint32(len(animated)-8))
	requireImageCode(t, animated, "invalid_image")
}

const syntheticWebPQR = "UklGRioBAABXRUJQVlA4TB4BAAAvP8FPAA8w//M///MfeKAcSZIjSXIOjH8ujQN7VC76xR4Qiej/BPT/uOwpm4gv9vRErOJRhTGxiiNhE5GJiA82j2ViWMwupi/72rFUIcY2ixlWHcmeIiIiInueyE9iyDb7w+fAjM0KmbyQbd7INotNDMOYbHIiFdvE2Fsmk+1IkMlkYmwTseJMCguZbGK/9yrYJoYVm32RGd6IsU1mxTbZRDwTRD6IzJhY2JGEbDKZ8Sjs5w/DCouJIZM9xQspNjFkTys22Y4kRCxEZFaI/fJRsE1mTPaRPQ0v5MeIsU3EYrITYU97M2MiIjdiFWIhsm0Wxo6ETWSbzNgPxS6lCsOYWEw8Ffa2QoztSKqQiYgYMosj2fMT+0wmInYh/2sL"
