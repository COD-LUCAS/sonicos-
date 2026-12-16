package sticker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func requireFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found in PATH")
	}
}

func generateTestMedia(t *testing.T, ext string, ffmpegArgs ...string) []byte {
	t.Helper()
	outPath := filepath.Join(t.TempDir(), "fixture"+ext)
	args := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, ffmpegArgs...)
	args = append(args, outPath)
	cmd := exec.Command("ffmpeg", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate test media (%v): %v\n%s", args, err, string(out))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read generated test media: %v", err)
	}
	return data
}

func TestToSoundStickerShortVideoHighFPS(t *testing.T) {
	requireFFmpeg(t)
	data := generateTestMedia(t, ".mp4",
		"-f", "lavfi", "-i", "testsrc2=size=720x1280:rate=30:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "aac", "-shortest",
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := NewConverter("").ToSoundSticker(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("ToSoundSticker failed: %v", err)
	}
	if !st.Animated {
		t.Fatalf("expected Animated=true")
	}
	if len(st.Data) == 0 || len(st.Data) > MaxAnimatedBytes {
		t.Fatalf("unexpected WebP size %d (limit %d)", len(st.Data), MaxAnimatedBytes)
	}
	frames := CountWebpAnimFrames(st.Data)
	if frames < 60 {
		t.Fatalf("expected high-FPS WebP (>=60 frames for 3s), got %d frames", frames)
	}
	if len(st.AudioData) == 0 || st.Seconds < 2 || st.ExifOffset == 0 {
		t.Fatalf("invalid sound sticker metadata: audioBytes=%d seconds=%d exifOffset=%d", len(st.AudioData), st.Seconds, st.ExifOffset)
	}
}

func TestToSoundStickerLongVideoSucceeds(t *testing.T) {
	requireFFmpeg(t)
	data := generateTestMedia(t, ".mp4",
		"-f", "lavfi", "-i", "testsrc2=size=720x1280:rate=30:duration=18",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=18",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "aac", "-shortest",
	)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	st, err := NewConverter("").ToSoundSticker(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("ToSoundSticker long video failed: %v", err)
	}
	if !st.Animated {
		t.Fatalf("expected Animated=true")
	}
	if len(st.Data) == 0 || len(st.Data) > MaxAnimatedBytes {
		t.Fatalf("unexpected WebP size %d (limit %d)", len(st.Data), MaxAnimatedBytes)
	}
	if st.Seconds < 17 {
		t.Fatalf("expected full audio duration >=17s, got %ds", st.Seconds)
	}
	frames := CountWebpAnimFrames(st.Data)
	if frames < 30 {
		t.Fatalf("expected smooth animated WebP (>=30 frames), got %d frames", frames)
	}
}

func TestToSoundStickerOddAspectPortrait(t *testing.T) {
	requireFFmpeg(t)
	data := generateTestMedia(t, ".mp4",
		"-f", "lavfi", "-i", "testsrc2=size=405x720:rate=30:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-c:v", "libx264", "-pix_fmt", "yuv444p", "-preset", "ultrafast",
		"-c:a", "aac", "-shortest",
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := NewConverter("").ToSoundSticker(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("ToSoundSticker odd aspect failed: %v", err)
	}
	if !st.Animated || len(st.Data) == 0 || len(st.Data) > MaxAnimatedBytes {
		t.Fatalf("unexpected sticker output: animated=%v size=%d", st.Animated, len(st.Data))
	}
}

func TestToSoundStickerCoverArtStreamZero(t *testing.T) {
	requireFFmpeg(t)
	tmp := t.TempDir()
	coverPath := filepath.Join(tmp, "cover.jpg")
	vidPath := filepath.Join(tmp, "vid.mp4")
	outPath := filepath.Join(tmp, "with_cover.mp4")

	if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=blue:s=512x512:d=0.1", "-frames:v", "1", coverPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("create cover: %v\n%s", err, string(out))
	}
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "aac", "-shortest", vidPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("create video: %v\n%s", err, string(out))
	}
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-i", coverPath, "-i", vidPath,
		"-map", "0:v:0", "-map", "1:v:0", "-map", "1:a:0",
		"-c", "copy", "-disposition:v:0", "attached_pic", outPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("mux cover+video: %v\n%s", err, string(out))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read muxed file: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := NewConverter("").ToSoundSticker(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("ToSoundSticker with cover art failed: %v", err)
	}
	if !st.Animated || CountWebpAnimFrames(st.Data) <= 10 {
		t.Fatalf("expected animated real video stream, got animated=%v frames=%d", st.Animated, CountWebpAnimFrames(st.Data))
	}
}

func TestToSoundStickerSilentVideoReturnsErrNoAudioStream(t *testing.T) {
	requireFFmpeg(t)
	data := generateTestMedia(t, ".mp4",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=3",
		"-an", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
	)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	_, err := NewConverter("").ToSoundSticker(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if !errors.Is(err, ErrNoAudioStream) {
		t.Fatalf("expected ErrNoAudioStream, got %v", err)
	}
}

func TestToSoundStickerNonZeroPTS(t *testing.T) {
	requireFFmpeg(t)
	data := generateTestMedia(t, ".mp4",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=5",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=5",
		"-output_ts_offset", "10",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "aac", "-shortest",
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := NewConverter("").ToSoundSticker(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("ToSoundSticker non-zero PTS failed: %v", err)
	}
	if st.Seconds < 4 || len(st.Data) == 0 || len(st.Data) > MaxAnimatedBytes {
		t.Fatalf("unexpected result: seconds=%d size=%d", st.Seconds, len(st.Data))
	}
}

func TestToWebPShortVideoHighFPS(t *testing.T) {
	requireFFmpeg(t)
	data := generateTestMedia(t, ".mp4",
		"-f", "lavfi", "-i", "testsrc2=size=720x1280:rate=30:duration=3",
		"-an", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := NewConverter("").ToWebP(ctx, command.Attachment{
		Kind:     command.MediaVideo,
		MIMEType: "video/mp4",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("ToWebP failed: %v", err)
	}
	if !st.Animated {
		t.Fatalf("expected Animated=true")
	}
	if len(st.Data) == 0 || len(st.Data) > MaxAnimatedBytes {
		t.Fatalf("unexpected WebP size %d (limit %d)", len(st.Data), MaxAnimatedBytes)
	}
	frames := CountWebpAnimFrames(st.Data)
	if frames < 60 {
		t.Fatalf("expected high-FPS WebP (>=60 frames for 3s), got %d frames", frames)
	}
}
