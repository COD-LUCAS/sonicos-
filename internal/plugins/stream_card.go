package plugins

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SafwanGanz/Sonicos/assets"
	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
)

type streamTrackInfo struct {
	Title        string
	Artist       string
	Duration     float64
	ThumbnailURL string
}

var (
	streamCardFontOnce sync.Once
	streamCardBook     *truetype.Font
	streamCardMedium   *truetype.Font
	streamCardBold     *truetype.Font
	streamCardFontErr  error
	streamCardHTTP     = &http.Client{Timeout: 8 * time.Second}
)

func streamCardFonts() error {
	streamCardFontOnce.Do(func() {
		for _, spec := range []struct {
			data []byte
			dst  **truetype.Font
		}{
			{assets.GothamBook, &streamCardBook},
			{assets.GothamMedium, &streamCardMedium},
			{assets.GothamBold, &streamCardBold},
		} {
			parsed, err := truetype.Parse(spec.data)
			if err != nil {
				streamCardFontErr = err
				return
			}
			*spec.dst = parsed
		}
	})
	return streamCardFontErr
}

func renderStreamCard(ctx context.Context, track streamTrackInfo) ([]byte, error) {
	if err := streamCardFonts(); err != nil {
		return nil, fmt.Errorf("load stream-card fonts: %w", err)
	}
	cover := fetchStreamThumbnail(ctx, track.ThumbnailURL)
	if cover == nil {
		var err error
		cover, _, err = image.Decode(bytes.NewReader(assets.PlayerLogo))
		if err != nil {
			return nil, fmt.Errorf("decode Sonicos logo: %w", err)
		}
	}

	const (
		width  = 1080
		height = 1240
	)
	dc := gg.NewContext(width, height)
	dc.SetRGB(0.035, 0.04, 0.05)
	dc.Clear()
	dc.SetColor(color.NRGBA{R: 22, G: 24, B: 29, A: 255})
	dc.DrawRoundedRectangle(42, 42, 996, 1156, 34)
	dc.Fill()
	dc.SetColor(color.NRGBA{R: 39, G: 41, B: 47, A: 255})
	dc.DrawRoundedRectangle(92, 92, 72, 72, 18)
	dc.Fill()
	dc.SetColor(color.NRGBA{R: 239, G: 183, B: 77, A: 255})
	dc.SetLineWidth(2)
	dc.DrawRoundedRectangle(92, 92, 72, 72, 18)
	dc.Stroke()
	logo, _, _ := image.Decode(bytes.NewReader(assets.PlayerLogo))
	drawCover(dc, logo, image.Rect(98, 98, 158, 158))

	dc.SetFontFace(fontFace(streamCardBold, 37))
	dc.SetColor(color.White)
	dc.DrawString("SONICOS", 188, 126)
	dc.SetFontFace(fontFace(streamCardBook, 24))
	dc.SetColor(color.NRGBA{R: 177, G: 181, B: 190, A: 255})
	dc.DrawString("LIVE STREAM", 190, 158)

	coverRect := image.Rect(92, 198, 988, 738)
	dc.SetColor(color.NRGBA{R: 9, G: 10, B: 12, A: 255})
	dc.DrawRoundedRectangle(float64(coverRect.Min.X), float64(coverRect.Min.Y), float64(coverRect.Dx()), float64(coverRect.Dy()), 18)
	dc.Fill()
	drawCover(dc, cover, coverRect)

	title := strings.TrimSpace(track.Title)
	if title == "" {
		title = "Audio stream"
	}
	artist := strings.TrimSpace(track.Artist)
	if artist == "" {
		artist = "Streaming to voice chat"
	}
	dc.SetFontFace(fontFace(streamCardBold, 42))
	dc.SetColor(color.White)
	dc.DrawString(ellipsizeCanvasText(dc, title, 860), 100, 815)
	dc.SetFontFace(fontFace(streamCardMedium, 27))
	dc.SetColor(color.NRGBA{R: 174, G: 179, B: 190, A: 255})
	dc.DrawString(ellipsizeCanvasText(dc, artist, 860), 102, 858)

	// A static timeline and waveform give the card a player feel without implying
	// that the bot can report live playback progress to WhatsApp.
	lineY := 927.0
	dc.SetColor(color.NRGBA{R: 84, G: 88, B: 97, A: 255})
	dc.SetLineWidth(5)
	dc.DrawLine(102, lineY, 978, lineY)
	dc.Stroke()
	dc.SetColor(color.NRGBA{R: 240, G: 184, B: 76, A: 255})
	dc.DrawLine(102, lineY, 102, lineY)
	dc.Stroke()
	dc.DrawCircle(102, lineY, 10)
	dc.Fill()
	dc.SetFontFace(fontFace(streamCardBook, 22))
	dc.SetColor(color.NRGBA{R: 182, G: 185, B: 194, A: 255})
	dc.DrawString("00:00", 102, 967)
	duration := formatDuration(track.Duration)
	if duration == "" {
		duration = "--:--"
	}
	durW, _ := dc.MeasureString(duration)
	dc.DrawString(duration, 978-durW, 967)

	centerX := width / 2
	buttonY := 1037.0
	dc.SetColor(color.NRGBA{R: 240, G: 184, B: 76, A: 255})
	dc.DrawCircle(float64(centerX), buttonY, 38)
	dc.Fill()
	dc.SetColor(color.NRGBA{R: 23, G: 25, B: 30, A: 255})
	dc.MoveTo(float64(centerX-8), buttonY-15)
	dc.LineTo(float64(centerX+17), buttonY)
	dc.LineTo(float64(centerX-8), buttonY+15)
	dc.ClosePath()
	dc.Fill()

	drawStreamWaveform(dc, 316, 1110, 448)
	dc.SetFontFace(fontFace(streamCardBook, 19))
	dc.SetColor(color.NRGBA{R: 141, G: 146, B: 157, A: 255})
	dc.DrawString("SONICOS  •  CALL AUDIO", 100, 1150)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, dc.Image(), &jpeg.Options{Quality: 92}); err != nil {
		return nil, fmt.Errorf("encode stream card: %w", err)
	}
	return out.Bytes(), nil
}

func drawCover(dc *gg.Context, src image.Image, dst image.Rectangle) {
	if src == nil || dst.Empty() {
		return
	}
	sb := src.Bounds()
	sw, sh := float64(sb.Dx()), float64(sb.Dy())
	dw, dh := float64(dst.Dx()), float64(dst.Dy())
	if sw <= 0 || sh <= 0 {
		return
	}
	sourceRatio, targetRatio := sw/sh, dw/dh
	srcRect := sb
	if sourceRatio > targetRatio {
		cropW := int(sh * targetRatio)
		x := sb.Min.X + (sb.Dx()-cropW)/2
		srcRect.Min.X, srcRect.Max.X = x, x+cropW
	} else {
		cropH := int(sw / targetRatio)
		y := sb.Min.Y + (sb.Dy()-cropH)/2
		srcRect.Min.Y, srcRect.Max.Y = y, y+cropH
	}
	// Keep the resized image's bounds at (0, 0): gg.DrawImage positions the
	// image origin at x/y, so retaining dst.Min here would apply the offset twice.
	outBounds := image.Rect(0, 0, dst.Dx(), dst.Dy())
	out := image.NewRGBA(outBounds)
	xdraw.CatmullRom.Scale(out, outBounds, src, srcRect, draw.Over, nil)
	dc.DrawImage(out, dst.Min.X, dst.Min.Y)
}

func drawStreamWaveform(dc *gg.Context, x, y, width int) {
	const bars = 42
	gap := 5.0
	barW := (float64(width) - gap*(bars-1)) / bars
	dc.SetColor(color.NRGBA{R: 240, G: 184, B: 76, A: 255})
	for i := 0; i < bars; i++ {
		// Deterministic varied heights keep generated cards visually consistent.
		height := 12 + ((i*37 + i*i*11) % 48)
		dc.DrawRoundedRectangle(float64(x)+float64(i)*(barW+gap), float64(y-height/2), barW, float64(height), barW/2)
		dc.Fill()
	}
}

func fontFace(f *truetype.Font, size float64) font.Face {
	return truetype.NewFace(f, &truetype.Options{Size: size, DPI: 72, Hinting: font.HintingFull})
}

func ellipsizeCanvasText(dc *gg.Context, text string, maxWidth float64) string {
	text = strings.Join(strings.Fields(text), " ")
	if width, _ := dc.MeasureString(text); width <= maxWidth {
		return text
	}
	runes := []rune(text)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		candidate := strings.TrimRight(string(runes), " .,:;-–") + "…"
		if width, _ := dc.MeasureString(candidate); width <= maxWidth {
			return candidate
		}
	}
	return "…"
}

func fetchStreamThumbnail(ctx context.Context, rawURL string) image.Image {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || (u.Hostname() != "i.ytimg.com" && u.Hostname() != "img.youtube.com") {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil
	}
	resp, err := streamCardHTTP.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || len(data) == 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return imgOrNil(img, err)
}

func imgOrNil(img image.Image, err error) image.Image {
	if err != nil {
		return nil
	}
	return img
}
