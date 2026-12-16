package tapedeck

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultMaxHTMLBytesMatchesSafeLimit(t *testing.T) {
	t.Setenv("TAPE_MAX_HTML_BYTES", "")
	if got := MaxHTMLBytes(); got != 240*1024 {
		t.Fatalf("MaxHTMLBytes() = %d, want %d (240 KiB)", got, 240*1024)
	}
}

func TestRenderHTMLAndJSSyntax(t *testing.T) {
	theme, ok := ResolveTheme("crimson")
	if !ok || theme.ID != "crimson" {
		t.Fatalf("ResolveTheme(crimson) = (%+v, %v)", theme, ok)
	}
	html := RenderHTML(CardConfig{
		Title:           `Track "One" </script><script>`,
		Artist:          "Sonic\nArtist",
		AudioBase64:     base64.StdEncoding.EncodeToString([]byte("dummy")),
		AudioMIME:       "audio/mpeg",
		MetaLabel:       "160 KBPS · PEAK 01:10",
		Theme:           theme,
		IncludeDrumPads: true,
	})
	if !strings.Contains(html, "FX:CLEAN") {
		t.Fatal("rendered HTML missing CLEAN FX label")
	}
	if !strings.Contains(html, ".wm{max-width:340px;margin:0 auto;display:flex;flex-direction:column;gap:9px;text-transform:uppercase;background:transparent;border:0;box-shadow:none;padding:0}") {
		t.Fatal("expected transparent chassis-free wrapper so the deck blends into the chat bubble")
	}
	if strings.Contains(html, "linear-gradient(180deg,#1a202c,#111620)") {
		t.Fatal("opaque outer chassis background must not be present")
	}
	if strings.Contains(html, `Track "One" </script>`) {
		t.Fatal("expected </script> inside title to be safely escaped")
	}
	if !strings.Contains(html, "cm.threshold.value=-1.5") {
		t.Fatal("expected transparent -1.5 dBFS limiter threshold in WebAudio chain")
	}

	if nodeBin, err := exec.LookPath("node"); err == nil {
		start := strings.Index(html, "<script>\n")
		end := strings.LastIndex(html, "</script>")
		if start < 0 || end <= start {
			t.Fatal("failed to locate <script> block in HTML")
		}
		js := html[start+len("<script>\n") : end]
		jsFile := filepath.Join(t.TempDir(), "deck.js")
		if err := os.WriteFile(jsFile, []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(nodeBin, "--check", jsFile).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check syntax validation failed: %v\n%s", err, string(out))
		}
	}
}

func TestPeakFromHeatmap(t *testing.T) {
	points := []HeatmapPoint{
		{StartTime: 0, EndTime: 20, Value: 0.95},  // replay bias right at 0:00 intro
		{StartTime: 20, EndTime: 60, Value: 0.25}, // quiet verse
		{StartTime: 60, EndTime: 95, Value: 0.92}, // chorus peak
		{StartTime: 95, EndTime: 180, Value: 0.30},
	}
	start, ok := PeakFromHeatmap(points, 180, 30)
	if !ok {
		t.Fatal("expected PeakFromHeatmap to succeed")
	}
	if start < 55 || start > 70 {
		t.Fatalf("expected hook near 60s chorus peak, got %.1fs", start)
	}
}

func TestScoreRMSBuckets(t *testing.T) {
	rms := make([]float64, 90)
	for i := range rms {
		rms[i] = 0.05
	}
	// Strong chorus energy from 42s..72s.
	for i := 42; i < 72; i++ {
		rms[i] = 0.78
	}
	start, ok := ScoreRMSBuckets(rms, 25)
	if !ok {
		t.Fatal("expected ScoreRMSBuckets to find peak")
	}
	if start < 40 || start > 50 {
		t.Fatalf("expected peak index near 42..47s, got %d", start)
	}
}

func TestBuildDeckPassthroughAndPeakClipFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath(ffmpegBinary())
	if err != nil {
		t.Skip("ffmpeg not installed; skipping integration test")
	}
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Short 5s high-bitrate MP3 -> should passthrough untouched at full length.
	shortMP3 := filepath.Join(tmp, "short.mp3")
	cmdShort := exec.CommandContext(ctx, ffmpeg,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=5:sample_rate=44100",
		"-ac", "2", "-c:a", "libmp3lame", "-b:a", "192k", shortMP3,
	)
	if out, err := cmdShort.CombinedOutput(); err != nil {
		t.Fatalf("generate short mp3 failed: %v\n%s", err, string(out))
	}
	rawShort, err := os.ReadFile(shortMP3)
	if err != nil {
		t.Fatal(err)
	}
	outShort, err := BuildDeck(ctx, BuildInput{
		AudioPath: shortMP3,
		Title:     "Short Voice",
		Artist:    "SonicOS",
		Theme:     DefaultTheme(),
	})
	if err != nil {
		t.Fatalf("BuildDeck(short) failed: %v", err)
	}
	if !outShort.Prepared.FullTrack || outShort.Prepared.ClipSource != "FULL" {
		t.Fatalf("expected FULL passthrough track, got: %+v", outShort.Prepared)
	}
	if !bytes.Equal(outShort.Prepared.Data, rawShort) {
		t.Fatalf("expected zero-loss byte passthrough on short MP3 (%d vs %d)", len(outShort.Prepared.Data), len(rawShort))
	}

	// 2. Long 42s track with quiet intro (0..18s), loud chorus (18..34s), quiet outro (34..42s)
	// constrained under 240 KiB HTML limit -> should fit a full 30s Opus CVBR clip at >=40 kbps.
	longWAV := filepath.Join(tmp, "long_peak.wav")
	cmdLong := exec.CommandContext(ctx, ffmpeg,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=220:duration=18:sample_rate=44100",
		"-f", "lavfi", "-i", "sine=frequency=523:duration=16:sample_rate=44100",
		"-f", "lavfi", "-i", "sine=frequency=220:duration=8:sample_rate=44100",
		"-filter_complex", "[0:a]volume=0.02[a0];[1:a]volume=0.85[a1];[2:a]volume=0.02[a2];[a0][a1][a2]concat=n=3:v=0:a=1,pan=stereo|c0=c0|c1=c0[out]",
		"-map", "[out]", longWAV,
	)
	if out, err := cmdLong.CombinedOutput(); err != nil {
		t.Fatalf("generate long wav failed: %v\n%s", err, string(out))
	}
	outPeak, err := BuildDeck(ctx, BuildInput{
		AudioPath:    longWAV,
		Title:        "Peak Song",
		MaxHTMLBytes: 240 * 1024,
	})
	if err != nil {
		t.Fatalf("BuildDeck(peak) failed: %v", err)
	}
	if outPeak.HTMLBytes > 240*1024 {
		t.Fatalf("HTMLBytes=%d exceeds 240 KiB limit", outPeak.HTMLBytes)
	}
	if outPeak.Prepared.ClipSec < 29.5 || outPeak.Prepared.MIMEType != "audio/ogg" {
		t.Fatalf("expected a ~30s Opus clip, got %.1fs (%s)", outPeak.Prepared.ClipSec, outPeak.Prepared.MIMEType)
	}
	if outPeak.Prepared.BitrateKbps < 40 {
		t.Fatalf("expected constrained-VBR opus bitrate >=40 kbps, got %d", outPeak.Prepared.BitrateKbps)
	}
	t.Logf("30s clip: %d kbps opus, html=%d bytes", outPeak.Prepared.BitrateKbps, outPeak.HTMLBytes)
	if outPeak.Prepared.StartSec < 0 || outPeak.Prepared.StartSec > 13 {
		t.Fatalf("expected a 30s window covering the loud chorus, got start %.1fs", outPeak.Prepared.StartSec)
	}

	// 2b. Short 6s .ogg Opus fixture -> should passthrough untouched without re-encoding.
	shortOgg := filepath.Join(tmp, "short.ogg")
	cmdOgg := exec.CommandContext(ctx, ffmpeg,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=523:duration=6:sample_rate=48000",
		"-ac", "2", "-c:a", "libopus", "-b:a", "48k", "-f", "ogg", shortOgg,
	)
	if out, err := cmdOgg.CombinedOutput(); err != nil {
		t.Fatalf("generate short ogg failed: %v\n%s", err, string(out))
	}
	rawOgg, err := os.ReadFile(shortOgg)
	if err != nil {
		t.Fatal(err)
	}
	outOgg, err := BuildDeck(ctx, BuildInput{
		AudioPath: shortOgg,
		Title:     "Short Opus",
	})
	if err != nil {
		t.Fatalf("BuildDeck(ogg) failed: %v", err)
	}
	if !outOgg.Prepared.FullTrack || outOgg.Prepared.MIMEType != "audio/ogg" {
		t.Fatalf("expected FULL audio/ogg passthrough, got: %+v", outOgg.Prepared)
	}
	if !bytes.Equal(outOgg.Prepared.Data, rawOgg) {
		t.Fatalf("expected zero-loss byte passthrough on short Ogg/Opus (%d vs %d)", len(outOgg.Prepared.Data), len(rawOgg))
	}

	// 3. Video fixture -> should extract square JPEG cover art & high-bitrate audio.
	vidPath := filepath.Join(tmp, "clip.mp4")
	cmdVid := exec.CommandContext(ctx, ffmpeg,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "color=c=0x1e88e5:s=320x240:d=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4:sample_rate=44100",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", vidPath,
	)
	if out, err := cmdVid.CombinedOutput(); err != nil {
		t.Fatalf("generate video clip failed: %v\n%s", err, string(out))
	}
	outVid, err := BuildDeck(ctx, BuildInput{
		AudioPath: vidPath,
		Title:     "Video Clip",
	})
	if err != nil {
		t.Fatalf("BuildDeck(video) failed: %v", err)
	}
	if !outVid.HasCoverArt || !strings.Contains(outVid.HTML, "data:image/jpeg;base64,") {
		t.Fatal("expected video frame cover art embedded as JPEG data URI")
	}
}
