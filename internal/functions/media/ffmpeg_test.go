package media

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestHasFastStartMP4AndEnsureWhatsAppVideoWithInfo(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}

	tmpDir := t.TempDir()
	fastPath := filepath.Join(tmpDir, "fast.mp4")
	slowPath := filepath.Join(tmpDir, "slow.mp4")

	fastCmd := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=160x120:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		"-movflags", "+faststart",
		fastPath,
	)
	if out, err := fastCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate faststart mp4: %v\n%s", err, string(out))
	}

	slowCmd := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=160x120:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		slowPath,
	)
	if out, err := slowCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate non-faststart mp4: %v\n%s", err, string(out))
	}

	if !hasFastStartMP4(fastPath) {
		t.Fatal("expected hasFastStartMP4 to return true for +faststart MP4")
	}
	if hasFastStartMP4(slowPath) {
		t.Fatal("expected hasFastStartMP4 to return false for non-faststart MP4")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	fastInfo, err := Probe(ctx, fastPath)
	if err != nil {
		t.Fatalf("Probe fastPath: %v", err)
	}
	gotPath, changed, err := EnsureWhatsAppVideoWithInfo(ctx, fastPath, filepath.Join(tmpDir, "unused.mp4"), fastInfo)
	if err != nil {
		t.Fatalf("EnsureWhatsAppVideoWithInfo fastPath: %v", err)
	}
	if changed || gotPath != fastPath {
		t.Fatalf("expected zero-ffmpeg fast path (changed=false, path=%q), got changed=%v path=%q", fastPath, changed, gotPath)
	}

	slowInfo, err := Probe(ctx, slowPath)
	if err != nil {
		t.Fatalf("Probe slowPath: %v", err)
	}
	remuxOut := filepath.Join(tmpDir, "remuxed.mp4")
	gotRemux, changed, err := EnsureWhatsAppVideoWithInfo(ctx, slowPath, remuxOut, slowInfo)
	if err != nil {
		t.Fatalf("EnsureWhatsAppVideoWithInfo slowPath: %v", err)
	}
	if !changed || gotRemux != remuxOut {
		t.Fatalf("expected remuxed output (changed=true, path=%q), got changed=%v path=%q", remuxOut, changed, gotRemux)
	}
	if !hasFastStartMP4(remuxOut) {
		t.Fatal("expected remuxed output to have +faststart")
	}
}
