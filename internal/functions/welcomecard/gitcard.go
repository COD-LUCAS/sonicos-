package welcomecard

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	xdraw "golang.org/x/image/draw"
	"rsc.io/qr"
)

// GitCardOptions configures a bold 1600x680 banner-sized editorial project card with QR code.
type GitCardOptions struct {
	Title       string
	Tagline     string
	WebsiteURL  string
	MainRepo    string
	ForkRepo    string // Kept for backward compatibility; omitted so only MainRepo displays.
	Stars       int
	Forks       int
	HasStats    bool
	BuildCommit string
	Developers  []string
	ThemeMode   string
}

// GenerateGitCardJPEG renders a crisp 1600x680 wide banner poster for Sonicos
// without edge chrome, using a deep plain dark matte background (or light Swiss paper).
func GenerateGitCardJPEG(o GitCardOptions) ([]byte, []byte, int, int, error) {
	fonts, err := defaultFontSet()
	if err != nil {
		return nil, nil, 0, 0, err
	}

	const (
		outW = 1600
		outH = 680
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

	insetX := 88 * u
	hairlineCol := color.NRGBA{255, 255, 255, 30}
	if isLight {
		hairlineCol = color.NRGBA{22, 23, 25, 36}
	}

	// Right column: framed QR showcase vertically balanced in the clean banner.
	qrBoxSize := 286 * u
	qrPanelPad := 22 * u
	qrPanelW := qrBoxSize + 2*qrPanelPad
	qrPanelX := W - insetX - qrPanelW
	qrPanelY := 92 * u

	leftMaxW := qrPanelX - insetX - 76*u

	// Left hero: bold, high-contrast "Sonicos" title + vermilion bar.
	title := cleanDisplayText(fonts.sansBlack, o.Title)
	if title == "" {
		title = "Sonicos"
	}
	dc.SetFontFace(newFace(fonts.sansBlack, 102*u))
	dc.SetColor(textCol)
	dc.DrawString(ellipsizeSingle(dc, title, leftMaxW), insetX, 152*u)

	dc.SetColor(accentCol)
	dc.DrawRectangle(insetX, 178*u, 90*u, 6*u)
	dc.Fill()

	// Bold italic tagline.
	tagline := cleanDisplayText(fonts.serifBoldItalic, o.Tagline)
	if tagline == "" {
		tagline = "Self-hosted Go WhatsApp bot built on whatsmeow with an embedded web console."
	}
	tagLines, tagPx := fitLines(dc, fonts.serifBoldItalic, tagline, leftMaxW, 30*u, 23*u, 2)
	tagLineH := tagPx * 1.28
	dc.SetFontFace(newFace(fonts.serifBoldItalic, tagPx))
	dc.SetColor(secCol)
	for i, ln := range tagLines {
		dc.DrawString(ln, insetX, 206*u+tagPx*0.86+float64(i)*tagLineH)
	}

	// Bold 3-column metrics strip.
	statsTop := 314 * u
	statsBot := 442 * u
	dc.SetColor(hairlineCol)
	dc.SetLineWidth(1.5 * u)
	dc.DrawLine(insetX, statsTop, qrPanelX-76*u, statsTop)
	dc.DrawLine(insetX, statsBot, qrPanelX-76*u, statsBot)
	dc.Stroke()

	starsVal := "—"
	forksVal := "—"
	if o.HasStats {
		starsVal = fmt.Sprintf("%d", o.Stars)
		forksVal = fmt.Sprintf("%d", o.Forks)
	}
	buildVal := strings.ToUpper(strings.TrimSpace(o.BuildCommit))
	if buildVal == "" {
		buildVal = "MAIN"
	}
	metrics := []struct {
		label string
		val   string
		hot   bool
	}{
		{"STARS", starsVal, true},
		{"FORKS", forksVal, false},
		{"BUILD", buildVal, false},
	}
	colW := leftMaxW / 3.0
	for i, m := range metrics {
		cx := insetX + colW*float64(i)
		if i > 0 {
			dc.SetColor(hairlineCol)
			dc.SetLineWidth(1.5 * u)
			dc.DrawLine(cx-18*u, statsTop+20*u, cx-18*u, statsBot-20*u)
			dc.Stroke()
		}
		dc.SetFontFace(newFace(fonts.monoBold, 18*u))
		dc.SetColor(secCol)
		drawTrackedAt(dc, m.label, cx, statsTop+38*u, 3*u)

		fontPx := 46 * u
		if i == 2 {
			fontPx = 40 * u
		}
		dc.SetFontFace(newFace(fonts.sansBlack, fontPx))
		if m.hot && o.HasStats {
			dc.SetColor(accentCol)
		} else {
			dc.SetColor(textCol)
		}
		dc.DrawString(ellipsizeSingle(dc, m.val, colW-26*u), cx, statsTop+98*u)
	}

	// Main repository line cleanly below metrics.
	repoLine := strings.TrimPrefix(strings.TrimSpace(o.MainRepo), "https://")
	if repoLine == "" {
		repoLine = "github.com/SafwanGanz/Sonicos"
	}
	dc.SetFontFace(newFace(fonts.monoBold, 22*u))
	dc.SetColor(textCol)
	drawTrackedAt(dc, ellipsizeSingle(dc, repoLine, leftMaxW), insetX, 498*u, 1.5*u)

	// Right framed QR showcase.
	qrTarget := strings.TrimSpace(o.WebsiteURL)
	if qrTarget == "" {
		qrTarget = "https://sonicos.safwanganz.tech/"
	}
	drawBannerQRShowcase(dc, fonts.monoBold, qrTarget, qrPanelX, qrPanelY, qrPanelW, qrPanelPad, qrBoxSize, accentCol, textCol, isLight, u)

	// Clean builders footer without extra corner tags.
	footerRuleY := 580 * u
	dc.SetColor(hairlineCol)
	dc.SetLineWidth(1.5 * u)
	dc.DrawLine(insetX, footerRuleY, W-insetX, footerRuleY)
	dc.Stroke()

	devs := o.Developers
	if len(devs) == 0 {
		devs = []string{"Safwan Ganz", "Arshad Rafi", "Modder SoulKid"}
	}
	dc.SetFontFace(newFace(fonts.monoBold, 18*u))
	dc.SetColor(secCol)
	leftFooter := "BUILDERS // " + strings.ToUpper(strings.Join(devs, " · "))
	drawTrackedAt(dc, ellipsizeSingle(dc, leftFooter, W-2*insetX), insetX, 628*u, 2*u)

	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return encodeJPEGWithThumb(out)
}

func drawBannerQRShowcase(
	dc *gg.Context,
	mono *truetype.Font,
	url string,
	x, y, panelW, pad, boxSize float64,
	accentCol, textCol color.NRGBA,
	isLight bool,
	u float64,
) {
	panelH := boxSize + 2*pad + 76*u
	cardFill := color.NRGBA{22, 23, 26, 255}
	borderCol := color.NRGBA{255, 255, 255, 38}
	if isLight {
		cardFill = color.NRGBA{250, 248, 243, 255}
		borderCol = color.NRGBA{22, 23, 25, 38}
	}
	dc.SetColor(cardFill)
	dc.DrawRoundedRectangle(x, y, panelW, panelH, 18*u)
	dc.Fill()
	dc.SetColor(borderCol)
	dc.SetLineWidth(1.5 * u)
	dc.DrawRoundedRectangle(x, y, panelW, panelH, 18*u)
	dc.Stroke()

	qrX := x + pad
	qrY := y + pad
	dc.SetColor(color.NRGBA{255, 255, 255, 255})
	dc.DrawRoundedRectangle(qrX, qrY, boxSize, boxSize, 12*u)
	dc.Fill()

	if code, err := qr.Encode(url, qr.M); err == nil && code.Size > 0 {
		quiet := 2
		cell := boxSize / float64(code.Size+quiet*2)
		dc.SetColor(color.NRGBA{18, 19, 22, 255})
		for my := 0; my < code.Size; my++ {
			for mx := 0; mx < code.Size; mx++ {
				if code.Black(mx, my) {
					px := qrX + float64(mx+quiet)*cell
					py := qrY + float64(my+quiet)*cell
					dc.DrawRectangle(px, py, cell+0.4, cell+0.4)
				}
			}
		}
		dc.Fill()
	}

	labelY := qrY + boxSize + 32*u
	dc.SetFontFace(newFace(mono, 16*u))
	dc.SetColor(accentCol)
	scanTitle := "SCAN FOR WEBSITE"
	tw := measureTracked(dc, scanTitle, 2.2*u)
	drawTrackedAt(dc, scanTitle, x+(panelW-tw)/2, labelY, 2.2*u)

	host := strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
	host = strings.TrimSuffix(host, "/")
	dc.SetFontFace(newFace(mono, 15*u))
	dc.SetColor(textCol)
	hw := measureTracked(dc, host, 1.2*u)
	drawTrackedAt(dc, ellipsizeSingle(dc, host, panelW-24*u), x+(panelW-hw)/2, labelY+28*u, 1.2*u)
}
