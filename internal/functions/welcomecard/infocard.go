package welcomecard

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/fogleman/gg"
	xdraw "golang.org/x/image/draw"
)

// GroupInfoOptions configures a bold 1600x720 wide banner group dossier render.
type GroupInfoOptions struct {
	GroupName     string
	Description   string
	MemberCount   int
	AdminCount    int
	ActiveShields []string
	WelcomeOn     bool
	GoodbyeOn     bool
	Locked        bool
	Announce      bool
	Approval      bool
	GroupIcon     image.Image
	ThemeMode     string
}

// GenerateGroupInfoJPEG renders a 1600x720 bold banner summary card without
// top/bottom edge chrome, keeping soft group-icon ambient glow and crisp hierarchy.
func GenerateGroupInfoJPEG(o GroupInfoOptions) ([]byte, []byte, int, int, error) {
	fonts, err := defaultFontSet()
	if err != nil {
		return nil, nil, 0, 0, err
	}

	const (
		outW = 1600
		outH = 720
		ss   = 2.0
	)
	W := float64(outW) * ss
	H := float64(outH) * ss
	u := ss

	bgCol, textCol, accentCol, secCol, isLight := resolvePalette(o.ThemeMode, Theme{})
	if !isLight {
		bgCol = color.NRGBA{0x0e, 0x0f, 0x11, 255}
	}

	dc := gg.NewContext(int(W), int(H))
	drawEditorialBackdrop(dc, o.GroupIcon, W, 0, 260*u, 85, u, bgCol, isLight)

	insetX := 88 * u
	hairlineCol := color.NRGBA{255, 255, 255, 30}
	if isLight {
		hairlineCol = color.NRGBA{22, 23, 25, 36}
	}

	// Hero row directly anchors the top half (no micro folio bar chrome).
	iconR := 96 * u
	iconCX := insetX + iconR
	iconCY := 162 * u

	groupName := cleanDisplayText(fonts.sansBlack, o.GroupName)
	if groupName == "" {
		groupName = "WhatsApp Group"
	}
	iconImg := o.GroupIcon
	if iconImg == nil {
		iconImg = makeEditorialInitialsAvatar(fonts.serifBoldItalic, groupName, textCol, isLight, 512)
	}
	drawMagazineDP(dc, iconImg, iconCX, iconCY, iconR, bgCol, isLight, u)

	titleX := iconCX + iconR + 48*u
	maxTitleW := (W - insetX) - titleX
	titleLines, titlePx := fitLines(dc, fonts.sansBlack, groupName, maxTitleW, 68*u, 40*u, 2)
	titleLineH := titlePx * 1.14

	descClean := cleanDisplayText(fonts.serifBoldItalic, o.Description)
	var descLines []string
	var descPx float64
	if descClean != "" {
		descLines, descPx = fitLines(dc, fonts.serifBoldItalic, descClean, maxTitleW, 27*u, 22*u, 2)
	}

	heroH := float64(len(titleLines))*titleLineH + 14*u
	if len(descLines) > 0 {
		heroH += 10*u + float64(len(descLines))*(descPx*1.24)
	}
	heroY := iconCY - heroH/2
	if heroY < 58*u {
		heroY = 58 * u
	}

	dc.SetFontFace(newFace(fonts.sansBlack, titlePx))
	dc.SetColor(textCol)
	for i, ln := range titleLines {
		dc.DrawString(ln, titleX, heroY+titlePx*0.86+float64(i)*titleLineH)
	}
	barY := heroY + float64(len(titleLines))*titleLineH + 8*u
	dc.SetColor(accentCol)
	dc.DrawRectangle(titleX, barY, 76*u, 5*u)
	dc.Fill()

	if len(descLines) > 0 {
		dy := barY + 14*u
		dc.SetFontFace(newFace(fonts.serifBoldItalic, descPx))
		dc.SetColor(secCol)
		for i, ln := range descLines {
			dc.DrawString(ln, titleX, dy+descPx*0.86+float64(i)*(descPx*1.24))
		}
	}

	// Bold 3-Column Metrics Strip.
	statsTop := 304 * u
	statsBot := 438 * u
	dc.SetColor(hairlineCol)
	dc.SetLineWidth(1.5 * u)
	dc.DrawLine(insetX, statsTop, W-insetX, statsTop)
	dc.DrawLine(insetX, statsBot, W-insetX, statsBot)
	dc.Stroke()

	colW := (W - 2*insetX) / 3.0
	stats := []struct {
		label string
		value string
		hot   bool
	}{
		{"MEMBERS", fmt.Sprintf("%d", o.MemberCount), false},
		{"ADMINS", fmt.Sprintf("%d", o.AdminCount), false},
		{"ACTIVE SHIELDS", fmt.Sprintf("%d", len(o.ActiveShields)), len(o.ActiveShields) > 0},
	}
	for i, st := range stats {
		colCX := insetX + colW*(float64(i)+0.5)
		if i > 0 {
			vx := insetX + colW*float64(i)
			dc.SetColor(hairlineCol)
			dc.SetLineWidth(1.5 * u)
			dc.DrawLine(vx, statsTop+20*u, vx, statsBot-20*u)
			dc.Stroke()
		}

		dc.SetFontFace(newFace(fonts.monoBold, 18*u))
		dc.SetColor(secCol)
		lw := measureTracked(dc, st.label, 3*u)
		drawTrackedAt(dc, st.label, colCX-lw/2, statsTop+40*u, 3*u)

		dc.SetFontFace(newFace(fonts.sansBlack, 52*u))
		if st.hot {
			dc.SetColor(accentCol)
		} else {
			dc.SetColor(textCol)
		}
		vw, _ := dc.MeasureString(st.value)
		dc.DrawString(st.value, colCX-vw/2, statsTop+106*u)
	}

	// Bold horizontal 5-flag status strip.
	onOff := func(v bool) string {
		if v {
			return "ON"
		}
		return "OFF"
	}
	msgMode := "EVERYONE"
	if o.Announce {
		msgMode = "ADMINS"
	}
	editMode := "EVERYONE"
	if o.Locked {
		editMode = "ADMINS"
	}
	rows := []struct {
		k string
		v string
	}{
		{"MESSAGES", msgMode},
		{"EDIT INFO", editMode},
		{"APPROVAL", onOff(o.Approval)},
		{"WELCOME", onOff(o.WelcomeOn)},
		{"GOODBYE", onOff(o.GoodbyeOn)},
	}
	stepX := (W - 2*insetX) / float64(len(rows))
	for i, row := range rows {
		rx := insetX + stepX*float64(i)
		dc.SetFontFace(newFace(fonts.monoBold, 17*u))
		dc.SetColor(secCol)
		drawTrackedAt(dc, row.k, rx, 492*u, 2.2*u)

		dc.SetFontFace(newFace(fonts.sansBlack, 28*u))
		if row.v == "ON" {
			dc.SetColor(accentCol)
		} else {
			dc.SetColor(textCol)
		}
		dc.DrawString(row.v, rx, 538*u)
	}

	// Clean shields strip along the bottom (no right corner edge tag).
	footerRuleY := 612 * u
	dc.SetColor(hairlineCol)
	dc.SetLineWidth(1.5 * u)
	dc.DrawLine(insetX, footerRuleY, W-insetX, footerRuleY)
	dc.Stroke()

	shieldsSummary := "NONE"
	if len(o.ActiveShields) > 0 {
		shieldsSummary = strings.ToUpper(strings.Join(o.ActiveShields, " · "))
	}
	dc.SetFontFace(newFace(fonts.monoBold, 18*u))
	dc.SetColor(secCol)
	shieldLine := ellipsizeSingle(dc, "SHIELDS // "+shieldsSummary, W-2*insetX)
	drawTrackedAt(dc, shieldLine, insetX, 662*u, 2*u)

	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return encodeJPEGWithThumb(out)
}
