package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Info is the probed metadata of a media file.
type Info struct {
	Duration   float64
	Width      int
	Height     int
	HasVideo   bool
	HasAudio   bool
	VideoCodec string
	AudioCodec string
	PixFmt     string
	FastStart  bool
}

// ffprobePath returns the ffprobe binary, honoring FFPROBE_PATH.
func ffprobePath() string {
	if p := os.Getenv("FFPROBE_PATH"); p != "" {
		return p
	}
	return "ffprobe"
}

// ffmpegPath returns the ffmpeg binary, honoring FFMPEG_PATH.
func ffmpegPath() string {
	if p := os.Getenv("FFMPEG_PATH"); p != "" {
		return p
	}
	return "ffmpeg"
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		CodecName string `json:"codec_name"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		PixFmt    string `json:"pix_fmt"`
	} `json:"streams"`
	Format struct {
		Duration   string `json:"duration"`
		FormatName string `json:"format_name"`
	} `json:"format"`
}

// Probe inspects a media file with ffprobe and returns its stream/format info.
func Probe(ctx context.Context, path string) (Info, error) {
	cmd := exec.CommandContext(ctx, ffprobePath(),
		"-v", "error", "-print_format", "json",
		"-show_format", "-show_streams", path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return Info{}, fmt.Errorf("ffprobe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	var out ffprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return Info{}, fmt.Errorf("ffprobe parse: %w", err)
	}

	info := Info{}
	if d, err := strconv.ParseFloat(out.Format.Duration, 64); err == nil {
		info.Duration = d
	}
	for _, s := range out.Streams {
		switch s.CodecType {
		case "video":
			info.HasVideo = true
			info.VideoCodec = s.CodecName
			info.Width = s.Width
			info.Height = s.Height
			info.PixFmt = s.PixFmt
		case "audio":
			info.HasAudio = true
			info.AudioCodec = s.CodecName
		}
	}
	return info, nil
}

// ValidateDecode verifies ffmpeg can fully decode the file without errors,
// catching truncated/corrupt downloads that ffprobe metadata alone would miss.
func ValidateDecode(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, ffmpegPath(),
		"-v", "error", "-i", path, "-f", "null", "-")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("decode: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if strings.TrimSpace(stderr.String()) != "" {
		return fmt.Errorf("decode errors: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

// hasFastStartMP4 reports whether path is an MP4/ISO-BMFF file whose "moov"
// box appears before "mdat", allowing instant WhatsApp playback without remuxing.
func hasFastStartMP4(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	var hdr [8]byte
	var ext [8]byte
	for i := 0; i < 64; i++ {
		if _, err := io.ReadFull(f, hdr[:]); err != nil {
			return false
		}
		boxSize := uint64(binary.BigEndian.Uint32(hdr[0:4]))
		boxType := string(hdr[4:8])
		if boxType == "moov" {
			return true
		}
		if boxType == "mdat" {
			return false
		}
		headerLen := uint64(8)
		if boxSize == 1 {
			if _, err := io.ReadFull(f, ext[:]); err != nil {
				return false
			}
			boxSize = binary.BigEndian.Uint64(ext[:])
			headerLen = 16
		} else if boxSize == 0 {
			return false
		}
		if boxSize < headerLen {
			return false
		}
		payloadSkip := int64(boxSize - headerLen)
		if _, err := f.Seek(payloadSkip, io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

// EnsureWhatsAppVideo writes a WhatsApp-compatible MP4 to outPath. It stream-copies
// (remux with faststart) when the source is already H.264/AAC/yuv420p, and transcodes
// otherwise. The output is fully finalized before returning.
func EnsureWhatsAppVideo(ctx context.Context, inPath, outPath string) error {
	info, err := Probe(ctx, inPath)
	if err != nil {
		return err
	}
	finalPath, changed, err := EnsureWhatsAppVideoWithInfo(ctx, inPath, outPath, info)
	if err != nil {
		return err
	}
	if !changed && finalPath != outPath {
		return copyFile(finalPath, outPath)
	}
	return nil
}

// EnsureWhatsAppVideoWithInfo returns a WhatsApp-compatible MP4 path using
// already-probed metadata. If the input is already faststart H.264/AAC MP4, it
// returns inPath with changed=false and avoids spawning ffmpeg or copying files.
func EnsureWhatsAppVideoWithInfo(ctx context.Context, inPath, outPath string, info Info) (string, bool, error) {
	if !info.HasVideo {
		return "", false, fmt.Errorf("no video stream")
	}

	compatible := info.VideoCodec == "h264" &&
		(info.AudioCodec == "aac" || info.AudioCodec == "mp3" || info.AudioCodec == "") &&
		(info.PixFmt == "yuv420p" || info.PixFmt == "")

	if compatible && strings.EqualFold(filepath.Ext(inPath), ".mp4") && hasFastStartMP4(inPath) {
		return inPath, false, nil
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", inPath}
	if compatible {
		args = append(args, "-c", "copy", "-movflags", "+faststart")
	} else {
		args = append(args,
			"-c:v", "libx264", "-profile:v", "high", "-pix_fmt", "yuv420p",
			"-preset", "ultrafast", "-crf", "26", "-threads", "0",
			"-c:a", "aac", "-b:a", "128k",
			"-movflags", "+faststart",
		)
	}
	args = append(args, outPath)

	cmd := exec.CommandContext(ctx, ffmpegPath(), args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", false, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return outPath, true, nil
}

func copyFile(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}
