package welcomecard

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"github.com/fogleman/gg"
	xdraw "golang.org/x/image/draw"
)

// QuoteOptions configures an editorial quote-to-card poster render.
type QuoteOptions struct {
	Quote       string
	AuthorName  string
	GroupName   string
	AvatarImage image.Image
	ThemeMode   string
	Timestamp   time.Time
}

// GenerateQuoteJPEG renders a 1600x900 editorial quote card as HD JPEG + thumbnail.
func GenerateQuoteJPEG(o QuoteOptions) ([]byte, []byte, int, int, error) {
	fonts, err := defaultFontSet()
	if err != nil {
		return nil, nil, 0, 0, err
	}

	const (
		outW = 1600
		outH = 900
		ss   = 2.0
	)
	W := float64(outW) * ss
	H := float64(outH) * ss
	u := ss

	bgCol, textCol, accentCol, secCol, isLight := resolvePalette(o.ThemeMode, Theme{})
	if !isLight {
		bgCol = color.NRGBA{0x0d, 0x0d, 0x0e, 255}
	}

	dc := gg.NewContext(int(W), int(H))
	dc.SetColor(bgCol)
	dc.Clear()

	insetX := 84 * u
	rightLabel := strings.ToUpper(cleanDisplayText(fonts.monoBold, o.GroupName))
	if rightLabel == "" {
		rightLabel = "GROUP QUOTE"
	}
	if runes := []rune(rightLabel); len(runes) > 26 {
		rightLabel = strings.TrimSpace(string(runes[:25])) + "\u2026"
	}
	drawFolioBar(dc, fonts.monoBold, insetX, W-insetX, 66*u, 110*u, rightLabel, accentCol, isLight, false, u)

	quoteText := cleanDisplayText(fonts.serifBoldItalic, o.Quote)
	if quoteText == "" {
		return nil, nil, 0, 0, fmt.Errorf("quote text is empty")
	}
	authorName := cleanDisplayText(fonts.sansBlack, o.AuthorName)
	if authorName == "" {
		authorName = "Member"
	}

	// Opening quotation mark anchored left
	markX := insetX
	quoteX := insetX + 92*u
	maxQuoteW := W - insetX - quoteX

	lines, quotePx := fitLines(dc, fonts.serifBoldItalic, quoteText, maxQuoteW, 64*u, 34*u, 6)
	lineH := quotePx * 1.30
	blockH := float64(len(lines)) * lineH

	bodyTop := 170 * u
	bodyBot := 670 * u
	startY := bodyTop + ((bodyBot - bodyTop) - blockH)/2
	if startY < bodyTop {
		startY = bodyTop
	}

	dc.SetFontFace(newFace(fonts.serifBoldItalic, 154*u))
	dc.SetColor(accentCol)
	dc.DrawString("\u201C", markX, startY+106*u)

	dc.SetFontFace(newFace(fonts.serifBoldItalic, quotePx))
	dc.SetColor(textCol)
	for i, ln := range lines {
		dc.DrawString(ln, quoteX, startY+quotePx*0.86+float64(i)*lineH)
	}

	// Bottom author strip
	footerRuleY := 710 * u
	if isLight {
		dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.14)
	} else {
		dc.SetRGBA(1, 1, 1, 0.12)
	}
	dc.SetLineWidth(1.5 * u)
	dc.DrawLine(insetX, footerRuleY, W-insetX, footerRuleY)
	dc.Stroke()

	authorCY := 796 * u
	avatarR := 48 * u
	avatarCX := insetX + avatarR
	dp := o.AvatarImage
	if dp == nil {
		dp = makeEditorialInitialsAvatar(fonts.serifBoldItalic, authorName, textCol, isLight, 256)
	}
	if isLight {
		dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.22)
	} else {
		dc.SetRGBA(1, 1, 1, 0.28)
	}
	dc.SetLineWidth(2.5 * u)
	dc.DrawCircle(avatarCX, authorCY, avatarR+4*u)
	dc.Stroke()
	drawClippedCircleImage(dc, dp, avatarCX, authorCY, avatarR, bgCol)

	nameX := avatarCX + avatarR + 28*u
	dc.SetFontFace(newFace(fonts.sansBlack, 38*u))
	dc.SetColor(textCol)
	nameStr := ellipsizeSingle(dc, authorName, (W-insetX)-nameX-260*u)
	dc.DrawString(nameStr, nameX, authorCY+13*u)

	if !o.Timestamp.IsZero() {
		dateStr := strings.ToUpper(o.Timestamp.Format("Jan 2, 2006"))
		dc.SetFontFace(newFace(fonts.monoBold, 22*u))
		dc.SetColor(secCol)
		dw := measureTracked(dc, dateStr, 3*u)
		drawTrackedAt(dc, dateStr, (W-insetX)-dw, authorCY+8*u, 3*u)
	}

	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return encodeJPEGWithThumb(out)
}
