package welcomecard

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"
)

func testSolidImage(w, h int, col color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	return img
}

func TestGenerateJPEGWithThumbGroupAndAvatar(t *testing.T) {
	groupIcon := testSolidImage(128, 128, color.RGBA{14, 165, 233, 255})
	memberDP := testSolidImage(128, 128, color.RGBA{244, 63, 94, 255})

	jpegData, thumbData, w, h, err := GenerateJPEGWithThumb(Options{
		GroupName:      "Programmers Hub",
		MemberName:     "Arshad",
		MemberNumber:   148,
		JoinedAt:       time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
		AvatarImage:    memberDP,
		GroupIconImage: groupIcon,
	})
	if err != nil {
		t.Fatalf("GenerateJPEGWithThumb failed: %v", err)
	}
	if w != 1600 || h != 1200 {
		t.Fatalf("expected 1600x1200 dimensions, got %dx%d", w, h)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(jpegData))
	if err != nil {
		t.Fatalf("invalid JPEG output: %v", err)
	}
	if decoded.Bounds().Dx() != 1600 || decoded.Bounds().Dy() != 1200 {
		t.Fatalf("unexpected decoded JPEG bounds: %v", decoded.Bounds())
	}

	thumbImg, err := jpeg.Decode(bytes.NewReader(thumbData))
	if err != nil {
		t.Fatalf("invalid JPEG thumbnail output: %v", err)
	}
	if thumbImg.Bounds().Dx() != thumbMaxW {
		t.Fatalf("expected thumbnail width %d, got %d", thumbMaxW, thumbImg.Bounds().Dx())
	}
}

func TestGenerateFallbackMonogramAndGroupFallback(t *testing.T) {
	// Long group name + no DP monogram + stylized Unicode
	jpegData, _, w, h, err := GenerateJPEGWithThumb(Options{
		GroupName:    "Full-Stack Programmers & Open Source Devs With A Very Long Community Name",
		MemberName:   "𝐀𝐫𝐬𝐡𝐚𝐝 🔥",
		MemberNumber: 42,
	})
	if err != nil {
		t.Fatalf("GenerateJPEGWithThumb fallback failed: %v", err)
	}
	if w != 1600 || h != 1200 {
		t.Fatalf("expected 1600x1200 JPEG, got %dx%d", w, h)
	}
	if _, err := jpeg.Decode(bytes.NewReader(jpegData)); err != nil {
		t.Fatalf("decode fallback JPEG: %v", err)
	}

	// Unknown member ("New Member") with group icon falls back to group icon as main circle
	groupIcon := testSolidImage(128, 128, color.RGBA{22, 163, 74, 255})
	groupFallbackJPEG, _, _, _, err := GenerateJPEGWithThumb(Options{
		GroupName:      "Test",
		MemberName:     "New Member",
		MemberNumber:   3,
		GroupIconImage: groupIcon,
	})
	if err != nil {
		t.Fatalf("GenerateJPEGWithThumb group fallback failed: %v", err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(groupFallbackJPEG)); err != nil {
		t.Fatalf("decode group-fallback JPEG: %v", err)
	}
}

func TestCleanDisplayTextNormalizesAndStripsInvisible(t *testing.T) {
	fonts, err := defaultFontSet()
	if err != nil {
		t.Fatalf("defaultFontSet: %v", err)
	}
	got := cleanDisplayText(fonts.sansBold, "𝐀𝐫𝐬𝐡𝐚𝐝 🔥   Dev")
	if got != "Arshad Dev" {
		t.Fatalf("expected %q, got %q", "Arshad Dev", got)
	}
	if initials := extractInitials(got); initials != "AD" {
		t.Fatalf("expected initials %q, got %q", "AD", initials)
	}
	invisible := cleanDisplayText(fonts.sansBlack, "\u200EAshlin\u200D Gambler\uFE0F")
	if invisible != "Ashlin Gambler" {
		t.Fatalf("expected %q after stripping invisible format runes, got %q", "Ashlin Gambler", invisible)
	}
}

func TestGenerateRejectsInvalidSize(t *testing.T) {
	if _, err := Generate(Options{Width: 50, Height: 50}); err == nil {
		t.Fatal("expected error for tiny canvas size")
	}
	if _, err := Generate(Options{Width: 5000, Height: 5000}); err == nil {
		t.Fatal("expected error for oversized canvas")
	}
}

func TestLightThemeCustomBackgroundAndMilestones(t *testing.T) {
	groupIcon := testSolidImage(128, 128, color.RGBA{14, 165, 233, 255})
	memberDP := testSolidImage(128, 128, color.RGBA{244, 63, 94, 255})
	bgImg := testSolidImage(320, 240, color.RGBA{225, 218, 204, 255})

	jpegData, thumbData, w, h, err := GenerateJPEGWithThumb(Options{
		GroupName:       "Design Guild",
		MemberName:      "Maya Lin",
		MemberNumber:    100,
		MilestoneLabel:  MilestoneLabelFor(100),
		ThemeMode:       "light",
		JoinedAt:        time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
		AvatarImage:     memberDP,
		GroupIconImage:  groupIcon,
		BackgroundImage: bgImg,
	})
	if err != nil {
		t.Fatalf("light welcome card failed: %v", err)
	}
	if w != 1600 || h != 1200 {
		t.Fatalf("expected 1600x1200, got %dx%d", w, h)
	}
	if _, err := jpeg.Decode(bytes.NewReader(jpegData)); err != nil {
		t.Fatalf("invalid light JPEG: %v", err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(thumbData)); err != nil {
		t.Fatalf("invalid light thumb JPEG: %v", err)
	}

	if got := MilestoneLabelFor(10); got == "" {
		t.Fatal("expected milestone label for 10")
	}
	if got := MilestoneLabelFor(100); got == "" {
		t.Fatal("expected milestone label for 100")
	}
	if got := MilestoneLabelFor(7); got != "" {
		t.Fatalf("expected empty milestone label for 7, got %q", got)
	}
}

func TestGenerateQuoteGroupInfoAndLeaderboardJPEG(t *testing.T) {
	avatar := testSolidImage(96, 96, color.RGBA{224, 78, 64, 255})
	icon := testSolidImage(96, 96, color.RGBA{16, 185, 129, 255})

	qJPEG, qThumb, qw, qh, err := GenerateQuoteJPEG(QuoteOptions{
		Quote:       "Make it simple, but significant.",
		AuthorName:  "Don Draper",
		GroupName:   "Creative Room",
		AvatarImage: avatar,
		ThemeMode:   "light",
		Timestamp:   time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("GenerateQuoteJPEG failed: %v", err)
	}
	if qw != 1600 || qh != 900 || len(qThumb) == 0 {
		t.Fatalf("unexpected quote dimensions %dx%d (thumb=%d)", qw, qh, len(qThumb))
	}
	if _, err := jpeg.Decode(bytes.NewReader(qJPEG)); err != nil {
		t.Fatalf("invalid quote JPEG: %v", err)
	}

	gJPEG, gThumb, gw, gh, err := GenerateGroupInfoJPEG(GroupInfoOptions{
		GroupName:     "Core Engineering",
		Description:   "Backend systems, release checklists, and late-night incidents.",
		MemberCount:   84,
		AdminCount:    4,
		ActiveShields: []string{"Anti-Link", "Anti-Spam", "Anti-Raid"},
		WelcomeOn:     true,
		GoodbyeOn:     true,
		Locked:        true,
		GroupIcon:     icon,
		ThemeMode:     "dark",
	})
	if err != nil {
		t.Fatalf("GenerateGroupInfoJPEG failed: %v", err)
	}
	if gw != 1600 || gh != 720 || len(gThumb) == 0 {
		t.Fatalf("unexpected groupinfo dimensions %dx%d", gw, gh)
	}
	if _, err := jpeg.Decode(bytes.NewReader(gJPEG)); err != nil {
		t.Fatalf("invalid groupinfo JPEG: %v", err)
	}

	lJPEG, lThumb, lw, lh, err := GenerateLeaderboardJPEG(LeaderboardOptions{
		GroupName:     "Core Engineering",
		GroupIcon:     icon,
		TotalMessages: 1420,
		TotalStickers: 310,
		Entries: []LeaderboardEntry{
			{Name: "Arshad", Messages: 520, Stickers: 112},
			{Name: "Safwan", Messages: 410, Stickers: 95},
			{Name: "Maya", Messages: 290, Stickers: 44},
		},
		ThemeMode: "light",
	})
	if err != nil {
		t.Fatalf("GenerateLeaderboardJPEG failed: %v", err)
	}
	if lw != 1600 || lh != 1200 || len(lThumb) == 0 {
		t.Fatalf("unexpected leaderboard dimensions %dx%d", lw, lh)
	}
	if _, err := jpeg.Decode(bytes.NewReader(lJPEG)); err != nil {
		t.Fatalf("invalid leaderboard JPEG: %v", err)
	}

	gitJPEG, gitThumb, gtw, gth, err := GenerateGitCardJPEG(GitCardOptions{
		Title:       "Sonicos",
		Tagline:     "Self-hosted Go WhatsApp bot built on whatsmeow with an embedded web console.",
		WebsiteURL:  "https://sonicos.safwanganz.tech/",
		MainRepo:    "https://github.com/SafwanGanz/Sonicos",
		Stars:       3,
		Forks:       4,
		HasStats:    true,
		BuildCommit: "a1b2c3d",
		Developers:  []string{"Safwan Ganz", "Arshad Rafi", "Modder SoulKid"},
		ThemeMode:   "dark",
	})
	if err != nil {
		t.Fatalf("GenerateGitCardJPEG failed: %v", err)
	}
	if gtw != 1600 || gth != 680 || len(gitThumb) == 0 {
		t.Fatalf("unexpected gitcard dimensions %dx%d (thumb=%d)", gtw, gth, len(gitThumb))
	}
	if _, err := jpeg.Decode(bytes.NewReader(gitJPEG)); err != nil {
		t.Fatalf("invalid gitcard JPEG: %v", err)
	}

	helpJPEG, helpThumb, hw, hh, err := GenerateHelpCardJPEG(HelpCardOptions{
		Title:         "Sonicos",
		Prefix:        "!",
		CommandCount:  55,
		CategoryCount: 6,
		Uptime:        "2h 14m",
		Categories:    []string{"Core", "Media & Stickers", "Group", "Admin & Settings", "Moderation", "Downloads"},
		RequestedBy:   "Alchemist",
		ThemeMode:     "dark",
	})
	if err != nil {
		t.Fatalf("GenerateHelpCardJPEG failed: %v", err)
	}
	if hw != 1600 || hh != 560 || len(helpThumb) == 0 {
		t.Fatalf("unexpected helpcard dimensions %dx%d (thumb=%d)", hw, hh, len(helpThumb))
	}
	if _, err := jpeg.Decode(bytes.NewReader(helpJPEG)); err != nil {
		t.Fatalf("invalid helpcard JPEG: %v", err)
	}
}

func TestGenerateHelpCardJPEGCachedAndImmutable(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			jpeg1, thumb1, w1, h1, err := GenerateHelpCardJPEG(HelpCardOptions{ThemeMode: theme})
			if err != nil {
				t.Fatalf("first GenerateHelpCardJPEG(%s) failed: %v", theme, err)
			}
			if w1 != 1600 || h1 != 560 || len(thumb1) == 0 {
				t.Fatalf("unexpected dimensions %dx%d thumb=%d", w1, h1, len(thumb1))
			}

			// Mutate returned slices to ensure cached buffers are isolated.
			originalFirst := append([]byte(nil), jpeg1...)
			for i := range jpeg1 {
				jpeg1[i] = 0
			}
			for i := range thumb1 {
				thumb1[i] = 0
			}

			start := time.Now()
			jpeg2, thumb2, w2, h2, err := GenerateHelpCardJPEG(HelpCardOptions{ThemeMode: theme})
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("cached GenerateHelpCardJPEG(%s) failed: %v", theme, err)
			}
			if elapsed >= 50*time.Millisecond {
				t.Fatalf("expected cached GenerateHelpCardJPEG(%s) < 50ms, took %v", theme, elapsed)
			}
			if w2 != 1600 || h2 != 560 || len(thumb2) == 0 {
				t.Fatalf("unexpected cached dimensions %dx%d thumb=%d", w2, h2, len(thumb2))
			}
			if !bytes.Equal(jpeg2, originalFirst) {
				t.Fatalf("cached JPEG was corrupted by caller mutation")
			}
			if _, err := jpeg.Decode(bytes.NewReader(jpeg2)); err != nil {
				t.Fatalf("invalid cached JPEG: %v", err)
			}
		})
	}
}
