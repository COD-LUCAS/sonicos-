package welcomecard

import (
	"fmt"
	"image"

	"github.com/fogleman/gg"
	xdraw "golang.org/x/image/draw"
)

// LeaderboardEntry represents one ranked member on the activity card.
type LeaderboardEntry struct {
	Name     string
	Messages int
	Stickers int
}

// LeaderboardOptions configures an editorial group activity card render.
type LeaderboardOptions struct {
	GroupName     string
	GroupIcon     image.Image
	TotalMessages int
	TotalStickers int
	Entries       []LeaderboardEntry
	ThemeMode     string
}

// GenerateLeaderboardJPEG renders a 1600x1200 editorial top-members card.
func GenerateLeaderboardJPEG(o LeaderboardOptions) ([]byte, []byte, int, int, error) {
	fonts, err := defaultFontSet()
	if err != nil {
		return nil, nil, 0, 0, err
	}

	const (
		outW = 1600
		outH = 1200
		ss   = 2.0
	)
	W := float64(outW) * ss
	H := float64(outH) * ss
	u := ss

	bgCol, textCol, accentCol, secCol, isLight := resolvePalette(o.ThemeMode, Theme{})

	dc := gg.NewContext(int(W), int(H))
	drawEditorialBackdrop(dc, o.GroupIcon, W, 0, 360*u, 100, u, bgCol, isLight)

	insetX := 80 * u
	drawFolioBar(dc, fonts.monoBold, insetX, W-insetX, 66*u, 110*u, "GROUP PULSE", accentCol, isLight, false, u)

	groupName := cleanDisplayText(fonts.sansBlack, o.GroupName)
	if groupName == "" {
		groupName = "Group Activity"
	}

	// Title: *Activity in* **GroupName**
	maxTitleW := W - 2*insetX
	inlinePx, ewW, _, inlineOK := fitInlineHeading(
		dc, fonts.serifBoldItalic, fonts.sansBlack,
		"Activity in ", groupName, maxTitleW, 68*u, 42*u,
	)
	titleY := 178 * u
	if inlineOK {
		dc.SetFontFace(newFace(fonts.serifBoldItalic, inlinePx))
		dc.SetColor(secCol)
		dc.DrawString("Activity in ", insetX, titleY+inlinePx*0.86)

		dc.SetFontFace(newFace(fonts.sansBlack, inlinePx))
		dc.SetColor(textCol)
		dc.DrawString(groupName, insetX+ewW, titleY+inlinePx*0.86)
	} else {
		dc.SetFontFace(newFace(fonts.sansBlack, 56*u))
		dc.SetColor(textCol)
		dc.DrawString(ellipsizeSingle(dc, groupName, maxTitleW), insetX, titleY+56*u*0.86)
	}

	summary := fmt.Sprintf("%d MESSAGES  \u00b7  %d STICKERS", o.TotalMessages, o.TotalStickers)
	dc.SetFontFace(newFace(fonts.monoBold, 22*u))
	dc.SetColor(secCol)
	drawTrackedAt(dc, summary, insetX, 276*u, 3.2*u)

	if len(o.Entries) == 0 {
		dc.SetFontFace(newFace(fonts.serifBoldItalic, 44*u))
		dc.SetColor(secCol)
		msg := "No recorded group activity yet."
		mw, _ := dc.MeasureString(msg)
		dc.DrawString(msg, (W-mw)/2, 650*u)

		out := image.NewRGBA(image.Rect(0, 0, outW, outH))
		xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
		return encodeJPEGWithThumb(out)
	}

	limit := len(o.Entries)
	if limit > 7 {
		limit = 7
	}
	maxCount := o.Entries[0].Messages
	if maxCount < 1 {
		maxCount = 1
	}

	listTop := 356 * u
	rowH := 106 * u
	for i := 0; i < limit; i++ {
		entry := o.Entries[i]
		ry := listTop + float64(i)*rowH

		if i > 0 {
			if isLight {
				dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.08)
			} else {
				dc.SetRGBA(1, 1, 1, 0.07)
			}
			dc.SetLineWidth(1 * u)
			dc.DrawLine(insetX, ry, W-insetX, ry)
			dc.Stroke()
		}

		// Rank number (01..07)
		rankStr := fmt.Sprintf("%02d", i+1)
		dc.SetFontFace(newFace(fonts.monoBold, 28*u))
		if i == 0 {
			dc.SetColor(accentCol)
		} else {
			dc.SetColor(secCol)
		}
		drawTrackedAt(dc, rankStr, insetX, ry+54*u, 2*u)

		// Member name
		nameX := insetX + 86*u
		name := cleanDisplayText(fonts.sansBold, entry.Name)
		if name == "" {
			name = "Member"
		}
		dc.SetFontFace(newFace(fonts.sansBold, 34*u))
		dc.SetColor(textCol)
		name = ellipsizeSingle(dc, name, W-insetX-nameX-320*u)
		dc.DrawString(name, nameX, ry+52*u)

		// Count label right-aligned
		countLabel := fmt.Sprintf("%d msgs", entry.Messages)
		if entry.Stickers > 0 {
			countLabel = fmt.Sprintf("%d msgs · %d stk", entry.Messages, entry.Stickers)
		}
		dc.SetFontFace(newFace(fonts.monoBold, 22*u))
		dc.SetColor(secCol)
		cw, _ := dc.MeasureString(countLabel)
		dc.DrawString(countLabel, (W-insetX)-cw, ry+50*u)

		// Proportional progress bar
		barX := nameX
		barY := ry + 74*u
		barMaxW := (W - insetX) - barX
		barH := 7 * u
		if isLight {
			dc.SetRGBA(22.0/255.0, 23.0/255.0, 25.0/255.0, 0.10)
		} else {
			dc.SetRGBA(1, 1, 1, 0.10)
		}
		dc.DrawRoundedRectangle(barX, barY, barMaxW, barH, barH/2)
		dc.Fill()

		ratio := float64(entry.Messages) / float64(maxCount)
		if ratio < 0.04 && entry.Messages > 0 {
			ratio = 0.04
		}
		if ratio > 1 {
			ratio = 1
		}
		fillW := barMaxW * ratio
		if i == 0 {
			dc.SetColor(accentCol)
		} else {
			dc.SetRGBA(float64(accentCol.R)/255.0, float64(accentCol.G)/255.0, float64(accentCol.B)/255.0, 0.65)
		}
		dc.DrawRoundedRectangle(barX, barY, fillW, barH, barH/2)
		dc.Fill()
	}

	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return encodeJPEGWithThumb(out)
}
