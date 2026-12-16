package welcomecard

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	_ "golang.org/x/image/webp"
	"golang.org/x/text/unicode/norm"
)

var (
	//go:embed fonts/NotoSans-Light.ttf
	notoSansLightTTF []byte
	//go:embed fonts/NotoSans-Regular.ttf
	notoSansRegularTTF []byte
	//go:embed fonts/NotoSans-Bold.ttf
	notoSansBoldTTF []byte
	//go:embed fonts/NotoSans-Black.ttf
	notoSansBlackTTF []byte
	//go:embed fonts/NotoSerif-Italic.ttf
	notoSerifItalicTTF []byte
	//go:embed fonts/NotoSerif-BoldItalic.ttf
	notoSerifBoldItalicTTF []byte
	//go:embed fonts/NotoSansMono-Regular.ttf
	notoSansMonoRegularTTF []byte
	//go:embed fonts/NotoSansMono-Bold.ttf
	notoSansMonoBoldTTF []byte

	embeddedOnce  sync.Once
	embeddedFonts *fontSet
	embeddedErr   error
)

// Theme controls the welcome card palette. The zero value is filled from
// DefaultTheme, which uses matte charcoal-ink paper with a desaturated vermilion accent.
type Theme struct {
	Background string
	Text       string
	Accent     string
	Secondary  string
}

func DefaultTheme() Theme {
	return Theme{
		Background: "#17181A",
		Text:       "#FFFFFF",
		Accent:     "#E04E40",
		Secondary:  "#D4D9D6",
	}
}

// LightTheme returns a warm Swiss print-paper palette for light-mode cards.
func LightTheme() Theme {
	return Theme{
		Background: "#F4F1EA",
		Text:       "#161719",
		Accent:     "#D94335",
		Secondary:  "#4A4E4C",
	}
}

// Options configures a single welcome card render.
type Options struct {
	Width           int
	Height          int
	Scale           int
	Eyebrow         string
	GroupName       string
	MemberName      string
	MemberNumber    int
	MilestoneLabel  string
	Tagline         string
	ThemeMode       string
	JoinedAt        time.Time
	AvatarImage     image.Image
	AvatarBytes     []byte
	GroupIconImage  image.Image
	GroupIconBytes  []byte
	BackgroundImage image.Image
	BackgroundBytes []byte
	Theme           Theme
	FontRegular     []byte
	FontBold        []byte
	HTTPClient      *http.Client
	OnAvatarError   func(err error)
}

const (
	baseW       = 1600.0
	baseH       = 1200.0
	supersample = 2
	thumbMaxW   = 320
)

type fontSet struct {
	sansLight       *truetype.Font
	sansRegular     *truetype.Font
	sansBold        *truetype.Font
	sansBlack       *truetype.Font
	serifItalic     *truetype.Font
	serifBoldItalic *truetype.Font
	monoRegular     *truetype.Font
	monoBold        *truetype.Font
}

func defaultFontSet() (*fontSet, error) {
	embeddedOnce.Do(func() {
		fs := &fontSet{}
		specs := []struct {
			data []byte
			name string
			dst  **truetype.Font
		}{
			{notoSansLightTTF, "sans-light", &fs.sansLight},
			{notoSansRegularTTF, "sans-regular", &fs.sansRegular},
			{notoSansBoldTTF, "sans-bold", &fs.sansBold},
			{notoSansBlackTTF, "sans-black", &fs.sansBlack},
			{notoSerifItalicTTF, "serif-italic", &fs.serifItalic},
			{notoSerifBoldItalicTTF, "serif-bold-italic", &fs.serifBoldItalic},
			{notoSansMonoRegularTTF, "mono-regular", &fs.monoRegular},
			{notoSansMonoBoldTTF, "mono-bold", &fs.monoBold},
		}
		for _, spec := range specs {
			f, err := truetype.Parse(spec.data)
			if err != nil {
				embeddedErr = fmt.Errorf("parse embedded %s font: %w", spec.name, err)
				return
			}
			*spec.dst = f
		}
		embeddedFonts = fs
	})
	return embeddedFonts, embeddedErr
}

func loadFonts(regBytes, boldBytes []byte) (*fontSet, error) {
	base, err := defaultFontSet()
	if err != nil && (len(regBytes) == 0 || len(boldBytes) == 0) {
		return nil, err
	}
	fs := &fontSet{}
	if base != nil {
		*fs = *base
	}
	if len(regBytes) > 0 {
		r, err := truetype.Parse(regBytes)
		if err != nil {
			return nil, fmt.Errorf("parse regular font: %w", err)
		}
		fs.serifBoldItalic = r
		fs.monoBold = r
	}
	if len(boldBytes) > 0 {
		b, err := truetype.Parse(boldBytes)
		if err != nil {
			return nil, fmt.Errorf("parse bold font: %w", err)
		}
		fs.sansBold = b
		fs.sansBlack = b
	}
	return fs, nil
}

// MilestoneLabelFor returns an editorial milestone badge when memberNum hits a
// notable community threshold, or empty string otherwise.
func MilestoneLabelFor(memberNum int) string {
	switch memberNum {
	case 10, 25, 50, 100, 150, 200, 250, 500, 1000:
		return fmt.Sprintf("MILESTONE #%d", memberNum)
	default:
		if memberNum > 1000 && memberNum%500 == 0 {
			return fmt.Sprintf("MILESTONE #%d", memberNum)
		}
		return ""
	}
}

// GeneratePNG renders the welcome card and encodes it as PNG bytes.
func GeneratePNG(o Options) ([]byte, error) {
	pngData, _, _, _, err := GeneratePNGWithThumb(o)
	return pngData, err
}

// GeneratePNGWithThumb renders the welcome card once and returns the PNG bytes,
// a compact JPEG thumbnail (320px wide), and the final pixel dimensions.
func GeneratePNGWithThumb(o Options) ([]byte, []byte, int, int, error) {
	img, err := Generate(o)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	var pngBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&pngBuf, img); err != nil {
		return nil, nil, 0, 0, fmt.Errorf("encode png: %w", err)
	}
	thumbBytes, w, h := encodeThumb(img)
	return pngBuf.Bytes(), thumbBytes, w, h, nil
}

// GenerateJPEGWithThumb renders the welcome card once and returns an HD JPEG
// (quality 94), a compact JPEG thumbnail (320px wide), and pixel dimensions.
func GenerateJPEGWithThumb(o Options) ([]byte, []byte, int, int, error) {
	img, err := Generate(o)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	return encodeJPEGWithThumb(img)
}

func encodeJPEGWithThumb(img image.Image) ([]byte, []byte, int, int, error) {
	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, img, &jpeg.Options{Quality: 94}); err != nil {
		return nil, nil, 0, 0, fmt.Errorf("encode jpeg: %w", err)
	}
	thumbBytes, w, h := encodeThumb(img)
	return jpegBuf.Bytes(), thumbBytes, w, h, nil
}

func encodeThumb(img image.Image) ([]byte, int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	tw := thumbMaxW
	if w < tw {
		tw = w
	}
	th := int(math.Round(float64(h) * float64(tw) / float64(w)))
	if th < 1 {
		th = 1
	}
	thumbImg := image.NewRGBA(image.Rect(0, 0, tw, th))
	xdraw.BiLinear.Scale(thumbImg, thumbImg.Bounds(), img, b, xdraw.Src, nil)

	var thumbBuf bytes.Buffer
	if err := jpeg.Encode(&thumbBuf, thumbImg, &jpeg.Options{Quality: 65}); err == nil {
		return thumbBuf.Bytes(), w, h
	}
	return nil, w, h
}

func isLightMode(mode string) bool {
	return strings.EqualFold(strings.TrimSpace(mode), "light")
}

func resolvePalette(mode string, custom Theme) (bg, text, accent, sec color.NRGBA, isLight bool) {
	isLight = isLightMode(mode)
	d := DefaultTheme()
	if isLight {
		d = LightTheme()
	}
	if custom.Background == "" {
		custom.Background = d.Background
	}
	if custom.Text == "" {
		custom.Text = d.Text
	}
	if custom.Accent == "" {
		custom.Accent = d.Accent
	}
	if custom.Secondary == "" {
		custom.Secondary = d.Secondary
	}
	return parseHexNRGBA(custom.Background, parseHexNRGBA(d.Background, color.NRGBA{23, 24, 26, 255})),
		parseHexNRGBA(custom.Text, parseHexNRGBA(d.Text, color.NRGBA{255, 255, 255, 255})),
		parseHexNRGBA(custom.Accent, parseHexNRGBA(d.Accent, color.NRGBA{224, 78, 64, 255})),
		parseHexNRGBA(custom.Secondary, parseHexNRGBA(d.Secondary, color.NRGBA{212, 217, 214, 255})),
		isLight
}

func drawEditorialBackdrop(dc *gg.Context, bannerImg image.Image, W, offY, bannerBottom, featherStart, u float64, bgCol color.NRGBA, isLight bool) {
	dc.SetColor(bgCol)
	dc.Clear()

	bannerH := int(math.Ceil(bannerBottom))
	if bannerImg != nil && bannerH > 0 {
		blurred := makeBlurredBanner(bannerImg, int(W), bannerH)
		dc.DrawImage(blurred, 0, 0)

		if isLight {
			// Soft warm-paper wash so dark ink folio stays legible over bright photos
			dc.SetRGBA(float64(bgCol.R)/255.0, float64(bgCol.G)/255.0, float64(bgCol.B)/255.0, 0.56)
		} else {
			dc.SetRGBA(18.0/255.0, 20.0/255.0, 22.0/255.0, 0.42)
		}
		dc.DrawRectangle(0, 0, W, bannerBottom)
		dc.Fill()

		feather := gg.NewLinearGradient(0, offY+featherStart*u, 0, bannerBottom)
		feather.AddColorStop(0, color.NRGBA{bgCol.R, bgCol.G, bgCol.B, 0})
		feather.AddColorStop(1, color.NRGBA{bgCol.R, bgCol.G, bgCol.B, 255})
		dc.SetFillStyle(feather)
		dc.DrawRectangle(0, offY+featherStart*u, W, bannerBottom-(offY+featherStart*u))
		dc.Fill()
	} else if bannerH > 0 {
		topCol := color.NRGBA{36, 38, 41, 255}
		if isLight {
			topCol = color.NRGBA{233, 228, 219, 255}
		}
		tonal := gg.NewLinearGradient(0, 0, 0, bannerBottom)
		tonal.AddColorStop(0, topCol)
		tonal.AddColorStop(1, color.NRGBA{bgCol.R, bgCol.G, bgCol.B, 255})
		dc.SetFillStyle(tonal)
		dc.DrawRectangle(0, 0, W, bannerBottom)
		dc.Fill()
	}

	grainAmp := 4
	if isLight {
		grainAmp = 3
	}
	if rgba, ok := dc.Image().(*image.RGBA); ok {
		applyFilmGrain(rgba, grainAmp)
	}
}

func drawFolioBar(dc *gg.Context, mono *truetype.Font, leftX, rightX, cy, ruleY float64, rightLabel string, accentCol color.NRGBA, isLight, goldRight bool, u float64) {
	sq := 18 * u
	gap := 14 * u
	leftPx := 26 * u
	leftTrack := 7 * u

	dc.SetColor(accentCol)
	dc.DrawRoundedRectangle(leftX, cy-sq/2, sq, sq, 3*u)
	dc.Fill()

	dc.SetFontFace(newFace(mono, leftPx))
	if isLight {
		dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.92)
	} else {
		dc.SetRGB(0.92, 0.93, 0.92)
	}
	drawTrackedAt(dc, "SONICOS", leftX+sq+gap, cy+leftPx*0.35, leftTrack)

	if rightLabel != "" {
		rightPx := 24 * u
		rightTrack := 4 * u
		dc.SetFontFace(newFace(mono, rightPx))
		tw := measureTracked(dc, rightLabel, rightTrack)
		switch {
		case goldRight && isLight:
			dc.SetRGB(168.0/255.0, 112.0/255.0, 24.0/255.0)
		case goldRight:
			dc.SetRGB(212.0/255.0, 162.0/255.0, 76.0/255.0)
		case isLight:
			dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.72)
		default:
			dc.SetRGB(0.81, 0.83, 0.82)
		}
		drawTrackedAt(dc, rightLabel, rightX-tw, cy+rightPx*0.35, rightTrack)
	}

	if isLight {
		dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.16)
	} else {
		dc.SetRGBA(1, 1, 1, 0.14)
	}
	dc.SetLineWidth(1.5 * u)
	dc.DrawLine(leftX, ruleY, rightX, ruleY)
	dc.Stroke()
}

// Generate renders the Editorial Magazine Split welcome poster.
func Generate(o Options) (image.Image, error) {
	o = withDefaults(o)
	if o.Width < 120 || o.Height < 120 || o.Width > 4000 || o.Height > 4000 {
		return nil, fmt.Errorf("unsupported canvas size %dx%d", o.Width, o.Height)
	}

	fonts, err := loadFonts(o.FontRegular, o.FontBold)
	if err != nil {
		return nil, err
	}

	groupIcon := resolveOptionalImage(o.GroupIconImage, o.GroupIconBytes, o.OnAvatarError, "group icon")
	memberDP := resolveOptionalImage(o.AvatarImage, o.AvatarBytes, o.OnAvatarError, "avatar")
	bannerImg := resolveOptionalImage(o.BackgroundImage, o.BackgroundBytes, o.OnAvatarError, "background")
	if bannerImg == nil {
		bannerImg = groupIcon
	}

	S := float64(o.Scale * supersample)
	W := float64(o.Width) * S
	H := float64(o.Height) * S
	u := math.Min(W/baseW, H/baseH)
	contentW := baseW * u
	contentH := baseH * u
	offX := (W - contentW) / 2
	offY := (H - contentH) / 2
	cx := offX + contentW/2

	bgCol, textCol, accentCol, secCol, isLight := resolvePalette(o.ThemeMode, o.Theme)

	dc := gg.NewContext(int(W), int(H))
	drawEditorialBackdrop(dc, bannerImg, W, offY, offY+520*u, 140, u, bgCol, isLight)

	// Magazine Cover Folio Header
	insetX := 74 * u
	rightLabel := "NEW ARRIVAL"
	goldRight := false
	milestone := strings.TrimSpace(o.MilestoneLabel)
	if milestone == "" {
		milestone = MilestoneLabelFor(o.MemberNumber)
	}
	if milestone != "" {
		rightLabel = strings.ToUpper(milestone)
		goldRight = true
	} else if o.MemberNumber > 0 {
		rightLabel = fmt.Sprintf("MEMBER #%d", o.MemberNumber)
	}
	drawFolioBar(dc, fonts.monoBold, offX+insetX, offX+contentW-insetX, offY+68*u, offY+114*u, rightLabel, accentCol, isLight, goldRight, u)

	// Centerpiece: BIG Circular DP bridging the seam
	avatarR := 245 * u
	avatarCY := offY + 465*u

	eyebrowText := cleanDisplayText(fonts.serifBoldItalic, o.Eyebrow)
	if eyebrowText == "" {
		eyebrowText = "Welcome to"
	}
	groupText := cleanDisplayText(fonts.sansBlack, o.GroupName)
	if groupText == "" {
		groupText = "the group"
	}
	memberText := cleanDisplayText(fonts.sansBlack, o.MemberName)
	if memberText == "" {
		memberText = "New Member"
	}

	usedGroupAsMain := false
	dpImage := memberDP
	if dpImage == nil {
		if strings.EqualFold(memberText, "New Member") && groupIcon != nil {
			dpImage = groupIcon
			usedGroupAsMain = true
		} else {
			dpImage = makeEditorialInitialsAvatar(fonts.serifBoldItalic, memberText, textCol, isLight, 512)
		}
	}

	drawMagazineDP(dc, dpImage, cx, avatarCY, avatarR, bgCol, isLight, u)

	if groupIcon != nil && !usedGroupAsMain {
		miniR := 54 * u
		miniCX := cx + avatarR*0.72
		miniCY := avatarCY + avatarR*0.68
		drawEditorialBadgeIcon(dc, groupIcon, miniCX, miniCY, miniR, bgCol, isLight, u)
	}

	// Bottom Half: HUGE Bold + Italic Editorial Typography
	maxTextW := contentW * 0.88
	inlinePx, ewPrefixW, groupInlineW, useInlineHeading := fitInlineHeading(
		dc, fonts.serifBoldItalic, fonts.sansBlack,
		eyebrowText+" ", groupText, maxTextW, 104*u, 70*u,
	)

	var stackedGroupLines []string
	var stackedGroupPx float64
	eyebrowStackPx := 64 * u
	row1H := inlinePx * 1.16
	if !useInlineHeading {
		stackedGroupLines, stackedGroupPx = fitLines(dc, fonts.sansBlack, groupText, maxTextW, 92*u, 56*u, 2)
		row1H = eyebrowStackPx*1.16 + 10*u + float64(len(stackedGroupLines))*(stackedGroupPx*1.14)
	}

	accentRuleW := 68 * u
	accentRuleH := 4 * u

	memberLines, memberPx := fitLines(dc, fonts.sansBlack, memberText, maxTextW, 86*u, 50*u, 1)
	row3H := memberPx * 1.16

	gap1 := 28 * u
	gap2 := 26 * u
	textBlockH := row1H + gap1 + accentRuleH + gap2 + row3H

	bottomTop := offY + 750*u
	bottomEnd := offY + 1150*u
	curY := bottomTop + ((bottomEnd - bottomTop) - textBlockH)/2
	if curY < bottomTop {
		curY = bottomTop
	}

	if useInlineHeading {
		totalW := ewPrefixW + groupInlineW
		x := cx - totalW/2
		baseline := curY + inlinePx*0.86

		dc.SetFontFace(newFace(fonts.serifBoldItalic, inlinePx))
		dc.SetColor(secCol)
		dc.DrawString(eyebrowText+" ", x, baseline)

		dc.SetFontFace(newFace(fonts.sansBlack, inlinePx))
		dc.SetColor(textCol)
		dc.DrawString(groupText, x+ewPrefixW, baseline)
	} else {
		dc.SetFontFace(newFace(fonts.serifBoldItalic, eyebrowStackPx))
		dc.SetColor(secCol)
		ewW, _ := dc.MeasureString(eyebrowText)
		dc.DrawString(eyebrowText, cx-ewW/2, curY+eyebrowStackPx*0.86)

		groupStartY := curY + eyebrowStackPx*1.16 + 10*u
		dc.SetFontFace(newFace(fonts.sansBlack, stackedGroupPx))
		dc.SetColor(textCol)
		for i, ln := range stackedGroupLines {
			lw, _ := dc.MeasureString(ln)
			dc.DrawString(ln, cx-lw/2, groupStartY+stackedGroupPx*0.86+float64(i)*(stackedGroupPx*1.14))
		}
	}
	curY += row1H + gap1

	dc.SetColor(accentCol)
	dc.DrawRoundedRectangle(cx-accentRuleW/2, curY, accentRuleW, accentRuleH, accentRuleH/2)
	dc.Fill()
	curY += accentRuleH + gap2

	dc.SetFontFace(newFace(fonts.sansBlack, memberPx))
	dc.SetColor(textCol)
	if len(memberLines) > 0 {
		mw, _ := dc.MeasureString(memberLines[0])
		dc.DrawString(memberLines[0], cx-mw/2, curY+memberPx*0.86)
	}

	out := image.NewRGBA(image.Rect(0, 0, o.Width*o.Scale, o.Height*o.Scale))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return out, nil
}

func drawMagazineDP(dc *gg.Context, src image.Image, cx, cy, r float64, bgCol color.NRGBA, isLight bool, u float64) {
	for i := 4; i >= 1; i-- {
		off := float64(i) * 4.5 * u
		if isLight {
			dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.08)
		} else {
			dc.SetRGBA(11.0/255.0, 12.0/255.0, 13.0/255.0, 0.16)
		}
		dc.DrawCircle(cx, cy+off*0.65, r+12*u+off*0.5)
		dc.Fill()
	}

	collarR := r + 12*u
	dc.SetColor(bgCol)
	dc.DrawCircle(cx, cy, collarR)
	dc.Fill()

	if isLight {
		dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.20)
	} else {
		dc.SetRGBA(1, 1, 1, 0.30)
	}
	dc.SetLineWidth(3 * u)
	dc.DrawCircle(cx, cy, collarR)
	dc.Stroke()

	drawClippedCircleImage(dc, src, cx, cy, r, bgCol)
}

func drawClippedCircleImage(dc *gg.Context, src image.Image, cx, cy, r float64, bgCol color.NRGBA) {
	d := int(math.Round(2 * r))
	if d < 2 {
		d = 2
	}
	crop := squareCenterCrop(src)
	scaled := image.NewRGBA(image.Rect(0, 0, d, d))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, crop, xdraw.Src, nil)

	left := int(math.Round(cx)) - d/2
	top := int(math.Round(cy)) - d/2
	if hasTransparency(scaled) {
		dc.SetColor(bgCol)
		dc.DrawCircle(cx, cy, r)
		dc.Fill()
	}

	dc.Push()
	dc.DrawCircle(cx, cy, r)
	dc.Clip()
	dc.DrawImage(scaled, left, top)
	dc.ResetClip()
	dc.Pop()
}

func drawEditorialBadgeIcon(dc *gg.Context, src image.Image, cx, cy, r float64, bgCol color.NRGBA, isLight bool, u float64) {
	dc.SetColor(bgCol)
	dc.DrawCircle(cx, cy, r+8*u)
	dc.Fill()

	drawClippedCircleImage(dc, src, cx, cy, r, bgCol)

	if isLight {
		dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.24)
	} else {
		dc.SetRGBA(1, 1, 1, 0.38)
	}
	dc.SetLineWidth(2.5 * u)
	dc.DrawCircle(cx, cy, r+0.5*u)
	dc.Stroke()
}

func makeEditorialInitialsAvatar(f *truetype.Font, name string, textCol color.NRGBA, isLight bool, n int) image.Image {
	dc := gg.NewContext(n, n)
	s := float64(n)
	if isLight {
		dc.SetHexColor("#E5E0D5")
	} else {
		dc.SetHexColor("#252729")
	}
	dc.Clear()

	initials := extractInitials(cleanDisplayText(f, name))
	dc.SetFontFace(newFace(f, s*0.42))
	dc.SetColor(textCol)
	dc.DrawStringAnchored(initials, s*0.49, s*0.50, 0.5, 0.48)
	return dc.Image()
}

func makeBlurredBanner(src image.Image, targetW, targetH int) image.Image {
	const smallW, smallH = 120, 40
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || targetW <= 0 || targetH <= 0 {
		return image.NewRGBA(image.Rect(0, 0, maxInt(targetW, 1), maxInt(targetH, 1)))
	}
	srcAspect := float64(b.Dx()) / float64(b.Dy())
	dstAspect := float64(targetW) / float64(targetH)
	crop := b
	if srcAspect > dstAspect {
		newW := maxInt(int(float64(b.Dy())*dstAspect), 1)
		crop = image.Rect(b.Min.X+(b.Dx()-newW)/2, b.Min.Y, b.Min.X+(b.Dx()-newW)/2+newW, b.Max.Y)
	} else {
		newH := maxInt(int(float64(b.Dx())/dstAspect), 1)
		crop = image.Rect(b.Min.X, b.Min.Y+(b.Dy()-newH)/2, b.Max.X, b.Min.Y+(b.Dy()-newH)/2+newH)
	}

	small := image.NewRGBA(image.Rect(0, 0, smallW, smallH))
	xdraw.BiLinear.Scale(small, small.Bounds(), src, crop, xdraw.Src, nil)
	for i := 0; i < 4; i++ {
		boxBlur(small, 5)
	}
	out := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	xdraw.BiLinear.Scale(out, out.Bounds(), small, small.Bounds(), xdraw.Src, nil)
	return out
}

func boxBlur(img *image.RGBA, radius int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	tmp := make([]uint8, len(img.Pix))

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, bl, cnt int
			for dx := -radius; dx <= radius; dx++ {
				nx := x + dx
				if nx < 0 {
					nx = 0
				} else if nx >= w {
					nx = w - 1
				}
				off := y*img.Stride + nx*4
				r += int(img.Pix[off])
				g += int(img.Pix[off+1])
				bl += int(img.Pix[off+2])
				cnt++
			}
			off := y*img.Stride + x*4
			tmp[off] = uint8(r / cnt)
			tmp[off+1] = uint8(g / cnt)
			tmp[off+2] = uint8(bl / cnt)
			tmp[off+3] = 255
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, bl, cnt int
			for dy := -radius; dy <= radius; dy++ {
				ny := y + dy
				if ny < 0 {
					ny = 0
				} else if ny >= h {
					ny = h - 1
				}
				off := ny*img.Stride + x*4
				r += int(tmp[off])
				g += int(tmp[off+1])
				bl += int(tmp[off+2])
				cnt++
			}
			off := y*img.Stride + x*4
			img.Pix[off] = uint8(r / cnt)
			img.Pix[off+1] = uint8(g / cnt)
			img.Pix[off+2] = uint8(bl / cnt)
			img.Pix[off+3] = 255
		}
	}
}

func applyFilmGrain(img *image.RGBA, amplitude int) {
	if amplitude <= 0 {
		return
	}
	b := img.Bounds()
	span := amplitude*2 + 1
	var state uint64 = 0x9e3779b97f4a7c15
	for y := b.Min.Y; y < b.Max.Y; y++ {
		rowOff := (y - img.Rect.Min.Y) * img.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			state ^= state >> 12
			state ^= state << 25
			state ^= state >> 27
			v := (state * 0x2545F4914F6CDD1D) >> 32
			delta := int(v%uint64(span)) - amplitude
			off := rowOff + (x-img.Rect.Min.X)*4
			img.Pix[off] = clampU8(int(img.Pix[off]) + delta)
			img.Pix[off+1] = clampU8(int(img.Pix[off+1]) + delta)
			img.Pix[off+2] = clampU8(int(img.Pix[off+2]) + delta)
		}
	}
}

func clampU8(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func fitInlineHeading(
	dc *gg.Context,
	italicFont, blackFont *truetype.Font,
	ewPrefix, groupText string,
	maxW, startPx, minPx float64,
) (px, ewW, grpW float64, ok bool) {
	px = startPx
	for {
		dc.SetFontFace(newFace(italicFont, px))
		ewW, _ = dc.MeasureString(ewPrefix)
		dc.SetFontFace(newFace(blackFont, px))
		grpW, _ = dc.MeasureString(groupText)
		if ewW+grpW <= maxW {
			return px, ewW, grpW, true
		}
		if px <= minPx {
			return px, ewW, grpW, false
		}
		px = math.Max(minPx, px*0.94)
	}
}

func resolveOptionalImage(img image.Image, raw []byte, onErr func(error), label string) image.Image {
	if img != nil {
		return img
	}
	if len(raw) == 0 {
		return nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		if onErr != nil {
			onErr(fmt.Errorf("decode %s bytes: %w", label, err))
		}
		return nil
	}
	return decoded
}

func extractInitials(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return "NM"
	}
	var out []rune
	for _, w := range fields {
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "NM"
	}
	if len(out) == 1 {
		runes := []rune(fields[0])
		if len(runes) > 1 && (unicode.IsLetter(runes[1]) || unicode.IsDigit(runes[1])) {
			out = append(out, unicode.ToUpper(runes[1]))
		}
	}
	return string(out)
}

func parseHexNRGBA(hex string, fallback color.NRGBA) color.NRGBA {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return fallback
	}
	return color.NRGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: 255,
	}
}

func squareCenterCrop(src image.Image) image.Rectangle {
	b := src.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	if side < 1 {
		side = 1
	}
	return image.Rect(
		b.Min.X+(b.Dx()-side)/2,
		b.Min.Y+(b.Dy()-side)/2,
		b.Min.X+(b.Dx()-side)/2+side,
		b.Min.Y+(b.Dy()-side)/2+side,
	)
}

func hasTransparency(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] < 250 {
			return true
		}
	}
	return false
}

func newFace(f *truetype.Font, px float64) font.Face {
	return truetype.NewFace(f, &truetype.Options{Size: px, DPI: 72, Hinting: font.HintingNone})
}

// cleanDisplayText NFKD-normalizes stylized Unicode (e.g. 𝐀𝐫𝐬𝐡𝐚𝐝 -> Arshad) and
// strips invisible format characters, variation selectors, and unsupported glyphs.
func cleanDisplayText(f *truetype.Font, s string) string {
	s = norm.NFKD.String(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) ||
			unicode.Is(unicode.Mn, r) ||
			unicode.Is(unicode.Cf, r) ||
			unicode.Is(unicode.Cs, r) ||
			unicode.Is(unicode.Co, r) ||
			(r >= 0xFE00 && r <= 0xFE0F) ||
			(r >= 0xE0100 && r <= 0xE01EF) {
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
			continue
		}
		if f == nil || f.Index(r) != 0 {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func ellipsizeSingle(dc *gg.Context, s string, maxW float64) string {
	if w, _ := dc.MeasureString(s); w <= maxW {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		cand := strings.TrimRightFunc(string(runes), unicode.IsSpace) + "\u2026"
		if cw, _ := dc.MeasureString(cand); cw <= maxW {
			return cand
		}
	}
	return s
}

// fitLines wraps text into at most maxLines lines, shrinking the font size
// until every line fits within maxW (down to minPx). Overflow is ellipsized.
func fitLines(dc *gg.Context, f *truetype.Font, text string, maxW, startPx, minPx float64, maxLines int) ([]string, float64) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil, startPx
	}
	if maxLines < 1 {
		maxLines = 1
	}
	px := startPx
	for {
		dc.SetFontFace(newFace(f, px))
		lines := wrapWords(dc, words, maxW, maxLines)
		if linesFit(dc, lines, maxW) || px <= minPx {
			return ellipsizeAll(dc, lines, maxW), px
		}
		px = math.Max(minPx, px*0.94)
	}
}

func wrapWords(dc *gg.Context, words []string, maxW float64, maxLines int) []string {
	var lines []string
	var cur string
	consumed := 0
	for i, w := range words {
		cand := w
		if cur != "" {
			cand = cur + " " + w
		}
		if cw, _ := dc.MeasureString(cand); cw <= maxW || cur == "" {
			cur = cand
			consumed = i + 1
			continue
		}
		lines = append(lines, cur)
		cur = w
		consumed = i + 1
		if len(lines) == maxLines {
			consumed = i
			cur = ""
			break
		}
	}
	if cur != "" && len(lines) < maxLines {
		lines = append(lines, cur)
	}
	if len(lines) == maxLines && consumed < len(words) {
		lines[maxLines-1] += " " + strings.Join(words[consumed:], " ")
	}
	return lines
}

func linesFit(dc *gg.Context, lines []string, maxW float64) bool {
	for _, ln := range lines {
		if w, _ := dc.MeasureString(ln); w > maxW {
			return false
		}
	}
	return true
}

func ellipsizeAll(dc *gg.Context, lines []string, maxW float64) []string {
	for i, ln := range lines {
		if w, _ := dc.MeasureString(ln); w <= maxW {
			continue
		}
		lines[i] = ellipsizeSingle(dc, ln, maxW)
	}
	return lines
}

func measureTracked(dc *gg.Context, text string, tracking float64) float64 {
	if text == "" {
		return 0
	}
	w := 0.0
	for _, r := range text {
		rw, _ := dc.MeasureString(string(r))
		w += rw + tracking
	}
	return w - tracking
}

func drawTrackedAt(dc *gg.Context, text string, x, baseline, tracking float64) {
	for _, r := range text {
		dc.DrawString(string(r), x, baseline)
		rw, _ := dc.MeasureString(string(r))
		x += rw + tracking
	}
}

func withDefaults(o Options) Options {
	if o.Width == 0 {
		o.Width = int(baseW)
	}
	if o.Height == 0 {
		o.Height = int(baseH)
	}
	if o.Scale < 1 {
		o.Scale = 1
	}
	if strings.TrimSpace(o.Eyebrow) == "" {
		o.Eyebrow = "Welcome to"
	}
	if strings.TrimSpace(o.GroupName) == "" {
		o.GroupName = "the group"
	}
	if strings.TrimSpace(o.MemberName) == "" {
		o.MemberName = "New Member"
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	return o
}
