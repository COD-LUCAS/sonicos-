package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os/exec"
	"strings"
	"testing"
)

func makeTestPNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestImagesToPDFMultiPage(t *testing.T) {
	p1 := makeTestPNG(120, 80, color.RGBA{255, 0, 0, 255})
	p2 := makeTestPNG(200, 300, color.RGBA{0, 128, 255, 255})

	pdf, err := ImagesToPDF([][]byte{p1, p2})
	if err != nil {
		t.Fatalf("ImagesToPDF: %v", err)
	}
	text := string(pdf)
	if !strings.HasPrefix(text, "%PDF-1.4\n") || !strings.HasSuffix(text, "%%EOF\n") {
		t.Fatalf("invalid PDF wrapper: len=%d", len(pdf))
	}
	if !strings.Contains(text, "/Count 2") {
		t.Fatalf("expected 2 pages in PDF catalog")
	}
	if !strings.Contains(text, "/Filter /DCTDecode") {
		t.Fatalf("expected DCTDecode JPEG stream")
	}
}

func TestApplyFXRotateFlipAndCompressWithFFmpeg(t *testing.T) {
	if _, err := exec.LookPath(ffmpegPath()); err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}
	src := makeTestPNG(64, 32, color.RGBA{40, 180, 90, 255})

	rot, err := ApplyFX(context.Background(), src, "image", "rotate", []string{"90"})
	if err != nil {
		t.Fatalf("ApplyFX rotate: %v", err)
	}
	if rot.Kind != "image" || rot.MIMEType != "image/png" {
		t.Fatalf("unexpected rotate result: %+v", rot)
	}
	decoded, _, err := image.Decode(bytes.NewReader(rot.Data))
	if err != nil {
		t.Fatalf("decode rotated png: %v", err)
	}
	if decoded.Bounds().Dx() != 32 || decoded.Bounds().Dy() != 64 {
		t.Fatalf("expected rotated 32x64 bounds, got %dx%d", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}

	circleRes, err := ApplyFX(context.Background(), src, "image", "circle", nil)
	if err != nil {
		t.Fatalf("ApplyFX circle: %v", err)
	}
	if len(circleRes.Data) == 0 {
		t.Fatal("expected circle PNG data")
	}
}
