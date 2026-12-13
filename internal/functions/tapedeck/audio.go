package tapedeck

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SafwanGanz/Sonicos/internal/functions/media"
)

const (
	// DefaultMaxHTMLBytes matches WhatsApp's proven 240 KiB HTML card limit
	// (larger FOAHtmlPrimitiveDemoDONOTUSE payloads are dropped by mobile clients,
	// leaving an empty "Forwarded" shell). Overridable via TAPE_MAX_HTML_BYTES.
	DefaultMaxHTMLBytes = 240 * 1024
	minHTMLBytes        = 128 * 1024
	maxHTMLBytesCeiling = 1000 * 1024
	maxCoverDataURILen  = 3500
)

// HeatmapPoint describes an audience replay / engagement segment (e.g. YouTube heatmap).
type HeatmapPoint struct {
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
	Value     float64 `json:"value"`
}

// PreparedAudio holds the final encoded or passthrough audio ready for base64 embedding.
type PreparedAudio struct {
	Data        []byte
	MIMEType    string
	BitrateKbps int
	StartSec    float64
	ClipSec     float64
	TotalSec    float64
	FullTrack   bool
	ClipSource  string // FULL, START ..., PEAK, HOOK, CLIP
}

// MaxHTMLBytes returns the configured HTML size cap from TAPE_MAX_HTML_BYTES,
// defaulting to 240 KiB and clamped safely within [128 KiB, 1000 KiB].
func MaxHTMLBytes() int {
	raw := strings.TrimSpace(os.Getenv("TAPE_MAX_HTML_BYTES"))
	if raw == "" {
		return DefaultMaxHTMLBytes
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return DefaultMaxHTMLBytes
	}
	if v < minHTMLBytes {
		return minHTMLBytes
	}
	if v > maxHTMLBytesCeiling {
		return maxHTMLBytesCeiling
	}
	return v
}

func ffmpegBinary() string {
	if p := strings.TrimSpace(os.Getenv("FFMPEG_PATH")); p != "" {
		return p
	}
	return "ffmpeg"
}

func ffprobeBinary() string {
	if p := strings.TrimSpace(os.Getenv("FFPROBE_PATH")); p != "" {
		return p
	}
	return "ffprobe"
}

// FormatMMSS formats seconds as MM:SS for cassette labels.
func FormatMMSS(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	total := int(sec + 0.5)
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

type ffprobeAudioMeta struct {
	Duration float64
	Codec    string
	Bitrate  int // kbps
	HasVideo bool
	HasArt   bool
	FastMP4  bool
}

func probeAudioDetailed(ctx context.Context, path string) ffprobeAudioMeta {
	var res ffprobeAudioMeta
	if info, err := media.Probe(ctx, path); err == nil {
		res.Duration = info.Duration
		res.Codec = strings.ToLower(strings.TrimSpace(info.AudioCodec))
		res.HasVideo = info.HasVideo
	}
	cmd := exec.CommandContext(ctx, ffprobeBinary(),
		"-v", "error", "-print_format", "json",
		"-show_format", "-show_streams", path)
	out, err := cmd.Output()
	if err != nil {
		return res
	}
	var parsed struct {
		Streams []struct {
			CodecType   string            `json:"codec_type"`
			CodecName   string            `json:"codec_name"`
			BitRate     string            `json:"bit_rate"`
			Disposition map[string]int    `json:"disposition"`
		} `json:"streams"`
		Format struct {
			Duration   string `json:"duration"`
			FormatName string `json:"format_name"`
			BitRate    string `json:"bit_rate"`
		} `json:"format"`
	}
	if json.Unmarshal(out, &parsed) != nil {
		return res
	}
	if res.Duration <= 0 {
		if d, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil {
			res.Duration = d
		}
	}
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "audio":
			if res.Codec == "" {
				res.Codec = strings.ToLower(strings.TrimSpace(s.CodecName))
			}
			if bps, err := strconv.Atoi(s.BitRate); err == nil && bps > 0 && res.Bitrate == 0 {
				res.Bitrate = bps / 1000
			}
		case "video":
			if s.Disposition["attached_pic"] == 1 {
				res.HasArt = true
			} else {
				res.HasVideo = true
			}
		}
	}
	if res.Bitrate == 0 {
		if bps, err := strconv.Atoi(parsed.Format.BitRate); err == nil && bps > 0 {
			res.Bitrate = bps / 1000
		}
	}
	return res
}

// PeakFromHeatmap returns the optimal start timestamp covering clipDur from YouTube
// or engagement heatmap buckets, avoiding quiet intros/outros on long tracks.
func PeakFromHeatmap(points []HeatmapPoint, duration, clipDur float64) (float64, bool) {
	if len(points) == 0 || duration <= 0 || clipDur <= 0 || duration <= clipDur {
		return 0, false
	}
	maxStart := duration - clipDur
	introFloor := 0.0
	if duration > clipDur*2.2 {
		introFloor = math.Min(15.0, duration*0.10)
		if introFloor > maxStart {
			introFloor = 0
		}
	}

	bestStart := 0.0
	bestScore := -1.0
	evalWindow := func(start float64) {
		if start < 0 {
			start = 0
		}
		if start > maxStart {
			start = maxStart
		}
		end := start + clipDur
		var sum float64
		for _, p := range points {
			if p.EndTime <= start || p.StartTime >= end {
				continue
			}
			ovStart := math.Max(start, p.StartTime)
			ovEnd := math.Min(end, p.EndTime)
			if ovEnd > ovStart {
				sum += (ovEnd - ovStart) * p.Value
			}
		}
		avg := sum / clipDur
		if avg > bestScore {
			bestScore = avg
			bestStart = start
		}
	}

	for _, p := range points {
		if p.StartTime >= introFloor && p.StartTime <= maxStart {
			evalWindow(p.StartTime)
		}
	}
	if bestScore <= 0 {
		for _, p := range points {
			evalWindow(p.StartTime)
		}
	}
	if bestScore <= 0 {
		return 0, false
	}
	return bestStart, true
}

// ScoreRMSBuckets identifies the highest-energy hook window across 1-second RMS buckets.
func ScoreRMSBuckets(rms []float64, clipSecs int) (int, bool) {
	n := len(rms)
	if n == 0 || clipSecs <= 0 || n <= clipSecs {
		return 0, n > 0
	}
	introFloor := 0
	if n > clipSecs*2 {
		introFloor = min(15, n/10)
	}
	maxStart := n - clipSecs
	if introFloor > maxStart {
		introFloor = 0
	}

	bestIdx := introFloor
	bestScore := -1.0
	for start := introFloor; start <= maxStart; start++ {
		var sum, peak float64
		silent := 0
		for i := start; i < start+clipSecs; i++ {
			v := rms[i]
			sum += v
			if v > peak {
				peak = v
			}
			if v < 0.008 {
				silent++
			}
		}
		mean := sum / float64(clipSecs)
		silenceRatio := float64(silent) / float64(clipSecs)
		score := (0.72*mean + 0.28*peak) * (1.0 - 0.5*silenceRatio)
		if score > bestScore {
			bestScore = score
			bestIdx = start
		}
	}
	if bestScore <= 0 {
		return introFloor, false
	}
	return bestIdx, true
}

// PeakFromPCM decodes an audio file rapidly to 8 kHz mono f32le PCM via FFmpeg
// and scores 1-second RMS buckets to find the loudest hook segment.
func PeakFromPCM(ctx context.Context, audioPath string, clipDur float64) (float64, bool) {
	cmd := exec.CommandContext(ctx, ffmpegBinary(),
		"-v", "error", "-nostdin",
		"-i", audioPath,
		"-vn", "-ac", "1", "-ar", "8000", "-f", "f32le", "-",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, false
	}
	if err := cmd.Start(); err != nil {
		return 0, false
	}

	const samplesPerSec = 8000
	buf := make([]byte, samplesPerSec*4)
	var buckets []float64
	for {
		n, readErr := io.ReadFull(stdout, buf)
		if n >= 800*4 {
			count := n / 4
			var sq float64
			for i := 0; i < count; i++ {
				sample := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:])))
				sq += sample * sample
			}
			buckets = append(buckets, math.Sqrt(sq/float64(count)))
		}
		if readErr != nil {
			break
		}
	}
	_ = cmd.Wait()

	clipSecs := int(math.Round(clipDur))
	if clipSecs < 4 {
		clipSecs = 4
	}
	idx, ok := ScoreRMSBuckets(buckets, clipSecs)
	if !ok {
		return 0, false
	}
	return float64(idx), true
}

// SelectHookStart determines the best start offset (and label tag) for a clip.
func SelectHookStart(
	ctx context.Context,
	audioPath string,
	duration float64,
	clipDur float64,
	heatmap []HeatmapPoint,
	explicitStart *float64,
) (float64, string) {
	if explicitStart != nil {
		s := math.Max(0, *explicitStart)
		if duration > 0 && clipDur > 0 && s > math.Max(0, duration-clipDur) {
			s = math.Max(0, duration-clipDur)
		}
		return s, "AT " + FormatMMSS(s)
	}
	if duration > 0 && duration <= clipDur {
		return 0, "FULL"
	}
	if s, ok := PeakFromHeatmap(heatmap, duration, clipDur); ok {
		return s, "PEAK " + FormatMMSS(s)
	}
	if audioPath != "" {
		if s, ok := PeakFromPCM(ctx, audioPath, clipDur); ok {
			return s, "PEAK " + FormatMMSS(s)
		}
	}
	if duration > 60 {
		s := math.Min(25, duration*0.25)
		return s, "HOOK " + FormatMMSS(s)
	}
	return 0, "CLIP"
}

// ExtractCoverDataURI renders an attached/thumbnail image or video frame as a compact
// 128x128 JPEG data URI suitable for embedding on the cassette label.
func ExtractCoverDataURI(ctx context.Context, imageBytes []byte, mediaPath string, seekSec float64, hasVideo, hasArt bool) string {
	var inPath string
	var cleanup func()
	if len(imageBytes) > 0 {
		tmp, err := os.CreateTemp("", "sonicos-cover-in-*")
		if err == nil {
			_, _ = tmp.Write(imageBytes)
			_ = tmp.Close()
			inPath = tmp.Name()
			cleanup = func() { _ = os.Remove(tmp.Name()) }
		}
	} else if mediaPath != "" && (hasVideo || hasArt) {
		inPath = mediaPath
	}
	if cleanup != nil {
		defer cleanup()
	}
	if inPath == "" {
		return ""
	}

	encodeThumb := func(scale int, qv string, seek float64) []byte {
		args := []string{"-v", "error", "-nostdin", "-y"}
		if seek > 0 && hasVideo && len(imageBytes) == 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", seek))
		}
		vf := fmt.Sprintf("crop='min(iw,ih)':'min(iw,ih)',scale=%d:%d,format=yuvj420p", scale, scale)
		args = append(args, "-i", inPath, "-frames:v", "1", "-vf", vf, "-q:v", qv, "-f", "image2", "-")
		out, err := exec.CommandContext(ctx, ffmpegBinary(), args...).Output()
		if err != nil || len(out) == 0 {
			return nil
		}
		return out
	}

	seek := 0.0
	if hasVideo && len(imageBytes) == 0 {
		seek = seekSec + 1.5
	}
	jpeg := encodeThumb(64, "7", seek)
	if len(jpeg) == 0 && seek > 0 {
		jpeg = encodeThumb(64, "7", 0)
	}
	if len(jpeg) == 0 {
		return ""
	}
	uri := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg)
	if len(uri) <= maxCoverDataURILen {
		return uri
	}
	jpegSmall := encodeThumb(56, "10", seek)
	if len(jpegSmall) > 0 {
		uriSmall := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegSmall)
		if len(uriSmall) <= maxCoverDataURILen {
			return uriSmall
		}
	}
	return ""
}

func streamCopyStripAudio(ctx context.Context, inPath, codec string) ([]byte, string, error) {
	outFmt := ""
	mime := ""
	var extra []string
	switch codec {
	case "mp3":
		outFmt = "mp3"
		mime = "audio/mpeg"
	case "aac":
		outFmt = "mp4"
		mime = "audio/mp4"
		extra = []string{"-movflags", "+faststart"}
	default:
		return nil, "", fmt.Errorf("unsupported passthrough codec %q", codec)
	}
	tmp, err := os.CreateTemp("", "sonicos-tape-copy-*."+outFmt)
	if err != nil {
		return nil, "", err
	}
	outPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(outPath) }()

	args := []string{
		"-v", "error", "-nostdin", "-y",
		"-i", inPath,
		"-vn", "-map", "0:a:0", "-map_metadata", "-1", "-c:a", "copy",
	}
	args = append(args, extra...)
	args = append(args, outPath)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpegBinary(), args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, "", fmt.Errorf("stream copy: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	data, err := os.ReadFile(outPath)
	return data, mime, err
}

func encodeMP3Slice(ctx context.Context, inPath string, startSec, durSec float64, bitrateKbps int, fade bool) ([]byte, error) {
	tmp, err := os.CreateTemp("", "sonicos-tape-*.mp3")
	if err != nil {
		return nil, err
	}
	outPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(outPath) }()

	args := []string{"-v", "error", "-nostdin", "-y"}
	if startSec > 0.05 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startSec))
	}
	args = append(args, "-i", inPath)
	if durSec > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", durSec))
	}
	args = append(args, "-vn", "-map", "0:a:0", "-map_metadata", "-1")

	if fade && durSec >= 3.0 {
		fadeOutStart := math.Max(0.5, durSec-0.65)
		args = append(args, "-af", fmt.Sprintf("afade=t=in:st=0:d=0.22,afade=t=out:st=%.3f:d=0.65", fadeOutStart))
	}
	args = append(args,
		"-ar", "44100",
		"-ac", "2",
		"-c:a", "libmp3lame",
		"-b:a", fmt.Sprintf("%dk", bitrateKbps),
		outPath,
	)

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpegBinary(), args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg mp3 encode: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return os.ReadFile(outPath)
}

// PrepareAudioForDeck encodes or passes through high-resolution audio fitting strictly within maxRawBytes.
func PrepareAudioForDeck(
	ctx context.Context,
	inPath string,
	maxRawBytes int,
	heatmap []HeatmapPoint,
	explicitStart *float64,
) (PreparedAudio, error) {
	if maxRawBytes < 8*1024 {
		return PreparedAudio{}, fmt.Errorf("audio byte budget too small (%d bytes)", maxRawBytes)
	}
	meta := probeAudioDetailed(ctx, inPath)
	stat, err := os.Stat(inPath)
	if err != nil {
		return PreparedAudio{}, fmt.Errorf("stat audio: %w", err)
	}

	atZero := explicitStart == nil || *explicitStart <= 0.1
	ext := strings.ToLower(filepath.Ext(inPath))

	// Step 1: Zero-loss passthrough when input is already MP3 (or pure M4A audio) inside budget.
	if atZero && !meta.HasVideo && (meta.Codec == "mp3" || ext == ".mp3") {
		if stat.Size() <= int64(maxRawBytes) && !meta.HasArt {
			if raw, rerr := os.ReadFile(inPath); rerr == nil && len(raw) <= maxRawBytes {
				kbps := meta.Bitrate
				if kbps <= 0 {
					kbps = 192
				}
				return PreparedAudio{
					Data:        raw,
					MIMEType:    "audio/mpeg",
					BitrateKbps: kbps,
					StartSec:    0,
					ClipSec:     meta.Duration,
					TotalSec:    meta.Duration,
					FullTrack:   true,
					ClipSource:  "FULL",
				}, nil
			}
		}
		if stripped, mime, serr := streamCopyStripAudio(ctx, inPath, "mp3"); serr == nil && len(stripped) <= maxRawBytes {
			kbps := meta.Bitrate
			if kbps <= 0 {
				kbps = 192
			}
			return PreparedAudio{
				Data:        stripped,
				MIMEType:    mime,
				BitrateKbps: kbps,
				StartSec:    0,
				ClipSec:     meta.Duration,
				TotalSec:    meta.Duration,
				FullTrack:   true,
				ClipSource:  "FULL",
			}, nil
		}
	}
	if atZero && !meta.HasVideo && (meta.Codec == "opus" || ext == ".ogg" || ext == ".opus") && stat.Size() <= int64(maxRawBytes) {
		if raw, rerr := os.ReadFile(inPath); rerr == nil && len(raw) <= maxRawBytes {
			kbps := meta.Bitrate
			if kbps <= 0 {
				kbps = 48
			}
			return PreparedAudio{
				Data:        raw,
				MIMEType:    "audio/ogg",
				BitrateKbps: kbps,
				StartSec:    0,
				ClipSec:     meta.Duration,
				TotalSec:    meta.Duration,
				FullTrack:   true,
				ClipSource:  "FULL",
			}, nil
		}
	}

	// Step 2: Encode full track if it fits at high quality (>= 128 kbps stereo).
	if atZero && meta.Duration > 0 {
		for _, kbps := range []int{192, 160, 128} {
			estBytes := int(meta.Duration * float64(kbps*1000) / 8.0 * 1.015)
			if estBytes <= maxRawBytes {
				encoded, encErr := encodeMP3Slice(ctx, inPath, 0, 0, kbps, false)
				if encErr == nil && len(encoded) > 0 && len(encoded) <= maxRawBytes {
					return PreparedAudio{
						Data:        encoded,
						MIMEType:    "audio/mpeg",
						BitrateKbps: kbps,
						StartSec:    0,
						ClipSec:     meta.Duration,
						TotalSec:    meta.Duration,
						FullTrack:   true,
						ClipSource:  "FULL",
					}, nil
				}
			}
		}
	}

	// Step 3: Constrained-VBR Opus clip. Continuous bitrate targeting maximizes
	// quality across TargetClipSeconds() (default 30s) inside the 240 KiB card budget.
	desired := TargetClipSeconds()
	if meta.Duration > 0 && desired > meta.Duration {
		desired = meta.Duration
	}
	const (
		maxOpusKbps = 128
		minOpusKbps = 24
	)
	clipDur := math.Max(2, desired)
	targetBitrate := int(math.Floor(float64(maxRawBytes) * 8.0 / (clipDur * 1000.0) * 0.97))
	if targetBitrate > maxOpusKbps {
		targetBitrate = maxOpusKbps
	}
	if targetBitrate < minOpusKbps {
		targetBitrate = minOpusKbps
		clipDur = math.Max(2, math.Floor(float64(maxRawBytes)/(float64(minOpusKbps*1000)/8.0*1.04)))
		if meta.Duration > 0 && clipDur > meta.Duration {
			clipDur = meta.Duration
		}
	}

	startSec, clipSource := SelectHookStart(ctx, inPath, meta.Duration, clipDur, heatmap, explicitStart)
	fullTrack := meta.Duration > 0 && startSec <= 0.1 && clipDur >= meta.Duration-0.5
	useFade := !fullTrack

	for attempt := 0; attempt < 5; attempt++ {
		if meta.Duration > 0 && startSec+clipDur > meta.Duration {
			clipDur = math.Max(1.0, meta.Duration-startSec)
		}
		encoded, encErr := encodeOpusSlice(ctx, inPath, startSec, clipDur, targetBitrate, useFade)
		if encErr != nil {
			return PreparedAudio{}, encErr
		}
		if len(encoded) <= maxRawBytes {
			return PreparedAudio{
				Data:        encoded,
				MIMEType:    "audio/ogg",
				BitrateKbps: targetBitrate,
				StartSec:    startSec,
				ClipSec:     clipDur,
				TotalSec:    meta.Duration,
				FullTrack:   fullTrack,
				ClipSource:  clipSource,
			}, nil
		}
		// Scale bitrate proportionally to fit the full clip duration into maxRawBytes.
		if targetBitrate > minOpusKbps && attempt < 3 {
			nextKbps := int(math.Floor(float64(targetBitrate) * (float64(maxRawBytes) / float64(len(encoded))) * 0.97))
			if nextKbps >= targetBitrate {
				nextKbps = targetBitrate - 2
			}
			if nextKbps < minOpusKbps {
				nextKbps = minOpusKbps
			}
			targetBitrate = nextKbps
			continue
		}
		scale := float64(maxRawBytes) / float64(len(encoded)) * 0.95
		clipDur = math.Max(2.0, math.Floor(clipDur*scale))
	}

	return PreparedAudio{}, fmt.Errorf("encoded audio exceeded %d byte raw limit", maxRawBytes)
}

// TargetClipSeconds returns the desired Tape Deck clip length (TAPE_CLIP_SECONDS,
// default 30s, clamped to 5-60s).
func TargetClipSeconds() float64 {
	raw := strings.TrimSpace(os.Getenv("TAPE_CLIP_SECONDS"))
	if raw == "" {
		return 30
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v <= 0 {
		return 30
	}
	return math.Min(60, math.Max(5, v))
}

func encodeOpusSlice(ctx context.Context, inPath string, startSec, durSec float64, bitrateKbps int, fade bool) ([]byte, error) {
	tmp, err := os.CreateTemp("", "sonicos-tape-*.ogg")
	if err != nil {
		return nil, err
	}
	outPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(outPath) }()

	args := []string{"-v", "error", "-nostdin", "-y"}
	if startSec > 0.05 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startSec))
	}
	args = append(args, "-i", inPath)
	if durSec > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", durSec))
	}
	args = append(args, "-vn", "-map", "0:a:0", "-map_metadata", "-1")
	if fade && durSec >= 3.0 {
		fadeOutStart := math.Max(0.5, durSec-0.65)
		args = append(args, "-af", fmt.Sprintf("afade=t=in:st=0:d=0.22,afade=t=out:st=%.3f:d=0.65", fadeOutStart))
	}
	args = append(args,
		"-ar", "48000",
		"-ac", "2",
		"-c:a", "libopus",
		"-b:a", fmt.Sprintf("%dk", bitrateKbps),
		"-vbr", "constrained",
		"-frame_duration", "20",
		"-application", "audio",
		"-compression_level", "10",
		"-f", "ogg",
		outPath,
	)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpegBinary(), args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg opus encode: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return os.ReadFile(outPath)
}
