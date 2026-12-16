package sticker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/media"
)

const (
	MaxInputBytes          = 50 << 20
	MaxStaticBytes         = 100 << 10
	MaxAnimatedBytes       = 500 << 10
	MaxAudioBytes          = 4 << 20
	MaxStickerSeconds      = 10
	MaxSoundStickerSeconds = 25
	MaxAudioSeconds        = 25

	targetStaticBytes   = 98 << 10
	targetAnimatedBytes = 492 << 10
)

var (
	ErrNoAudioStream    = errors.New("input media has no audio stream")
	ErrInputTooLarge    = errors.New("input media exceeds size limit")
	ErrUnsupportedMedia = errors.New("unsupported media type")
)

var alphaPixFmtRe = regexp.MustCompile(`(?i)(yuva|rgba|bgra|argb|abgr|pal8|ya)`)

// ffmpegSem bounds the number of concurrent ffmpeg/ffprobe processes so a burst
// of sticker or media commands cannot exhaust CPU, file descriptors, or memory
// on a resource-constrained host.
var ffmpegSem = newSemaphore(ffmpegConcurrency())

type semaphore chan struct{}

func newSemaphore(n int) semaphore {
	if n < 1 {
		n = 1
	}
	return make(semaphore, n)
}

func (s semaphore) acquire(ctx context.Context) error {
	select {
	case s <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s semaphore) release() { <-s }

func ffmpegConcurrency() int {
	if v := strings.TrimSpace(os.Getenv("FFMPEG_CONCURRENCY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 4
}

type Converter struct {
	ffmpeg string
}

type mediaProbe struct {
	hasVideo       bool
	hasAttachedPic bool
	hasAudio       bool
	videoStreamIdx int
	attachedPicIdx int
	audioStreamIdx int
	width          int
	height         int
	pixFmt         string
	durationSec    float64
	fps            float64
}

func NewConverter(ffmpeg string) *Converter {
	if strings.TrimSpace(ffmpeg) == "" {
		ffmpeg = "ffmpeg"
	}
	return &Converter{ffmpeg: ffmpeg}
}

func (c *Converter) ToWebP(ctx context.Context, attachment command.Attachment) (command.Sticker, error) {
	if err := validateAttachment(attachment); err != nil {
		return command.Sticker{}, err
	}
	if attachment.Kind != command.MediaImage && attachment.Kind != command.MediaVideo {
		return command.Sticker{}, fmt.Errorf("%w: sticker command requires an image or video", ErrUnsupportedMedia)
	}

	inputPath, cleanup, err := writeInput(attachment.Data, suffixFor(attachment.MIMEType, attachment.Kind))
	if err != nil {
		return command.Sticker{}, err
	}
	defer cleanup()

	info, _ := c.probeMedia(ctx, inputPath)
	animated := attachment.Kind == command.MediaVideo || strings.HasPrefix(strings.ToLower(attachment.MIMEType), "image/gif")
	meta := ExifMetadata{
		PackID:    newPackID("com.sonicos.pack."),
		PackName:  "Sonicos Stickers",
		Publisher: "Sonicos",
		Emojis:    []string{"✨"},
	}

	webpData, exifOffset, err := c.encodeWebPWithLadder(ctx, inputPath, info, animated, MaxStickerSeconds, meta)
	if err != nil {
		return command.Sticker{}, err
	}
	if animated && CountWebpAnimFrames(webpData) <= 1 {
		animated = false
		webpData, exifOffset, err = c.encodeWebPWithLadder(ctx, inputPath, info, false, MaxStickerSeconds, meta)
		if err != nil {
			return command.Sticker{}, err
		}
	}
	return command.Sticker{
		Data:       webpData,
		MIMEType:   "image/webp",
		Animated:   animated,
		ExifOffset: exifOffset,
		Emojis:     meta.Emojis,
	}, nil
}

func (c *Converter) ToSoundSticker(ctx context.Context, attachment command.Attachment) (command.Sticker, error) {
	if err := validateAttachment(attachment); err != nil {
		return command.Sticker{}, err
	}
	if attachment.Kind != command.MediaAudio && attachment.Kind != command.MediaVideo {
		return command.Sticker{}, fmt.Errorf("%w: audio sticker command requires audio or video with an audio track", ErrUnsupportedMedia)
	}

	inputPath, cleanup, err := writeInput(attachment.Data, suffixFor(attachment.MIMEType, attachment.Kind))
	if err != nil {
		return command.Sticker{}, err
	}
	defer cleanup()

	info, err := c.probeMedia(ctx, inputPath)
	if err != nil {
		return command.Sticker{}, err
	}
	if !info.hasAudio {
		return command.Sticker{}, ErrNoAudioStream
	}

	audioData, seconds, waveform, err := c.encodeOpusWithWaveform(ctx, inputPath, info.audioStreamIdx, MaxSoundStickerSeconds)
	if err != nil {
		return command.Sticker{}, err
	}

	meta := ExifMetadata{
		PackID:    newPackID("com.sonicos.sound."),
		PackName:  "Sonicos Sound",
		Publisher: "Sonicos",
		Emojis:    []string{"🔊"},
	}

	var webpData []byte
	var exifOffset uint32
	animated := false

	switch {
	case attachment.Kind == command.MediaVideo && info.hasVideo:
		animated = true
		clipMax := min(int(seconds), MaxStickerSeconds)
		if clipMax < 1 {
			clipMax = MaxStickerSeconds
		}
		webpData, exifOffset, err = c.encodeWebPWithLadder(ctx, inputPath, info, true, clipMax, meta)
		if err == nil && CountWebpAnimFrames(webpData) <= 1 {
			animated = false
			webpData, exifOffset, err = c.encodeWebPWithLadder(ctx, inputPath, info, false, MaxStickerSeconds, meta)
		}
	case info.hasAttachedPic:
		webpData, exifOffset, err = c.encodeWebPWithLadder(ctx, inputPath, info, false, MaxSoundStickerSeconds, meta)
	default:
		coverPNG, coverErr := renderAudioCoverPNG(waveform)
		if coverErr != nil {
			return command.Sticker{}, fmt.Errorf("render audio sticker cover: %w", coverErr)
		}
		coverPath, coverCleanup, writeErr := writeInput(coverPNG, ".png")
		if writeErr != nil {
			return command.Sticker{}, writeErr
		}
		coverInfo := mediaProbe{hasVideo: true, width: 512, height: 512, pixFmt: "rgba"}
		webpData, exifOffset, err = c.encodeWebPWithLadder(ctx, coverPath, coverInfo, false, MaxSoundStickerSeconds, meta)
		coverCleanup()
	}
	if err != nil {
		return command.Sticker{}, err
	}

	return command.Sticker{
		Data:          webpData,
		MIMEType:      "image/webp",
		Animated:      animated,
		ExifOffset:    exifOffset,
		Emojis:        meta.Emojis,
		Audio:         true,
		AudioData:     audioData,
		AudioMIMEType: "audio/ogg; codecs=opus",
		Seconds:       seconds,
		Waveform:      waveform,
	}, nil
}

func (c *Converter) ToOpus(ctx context.Context, attachment command.Attachment) (command.Sticker, error) {
	if err := validateAttachment(attachment); err != nil {
		return command.Sticker{}, err
	}
	if attachment.Kind != command.MediaAudio && attachment.Kind != command.MediaVideo {
		return command.Sticker{}, fmt.Errorf("%w: audio sticker command requires audio or video with an audio track", ErrUnsupportedMedia)
	}

	inputPath, cleanup, err := writeInput(attachment.Data, suffixFor(attachment.MIMEType, attachment.Kind))
	if err != nil {
		return command.Sticker{}, err
	}
	defer cleanup()

	info, err := c.probeMedia(ctx, inputPath)
	if err != nil {
		return command.Sticker{}, err
	}
	if !info.hasAudio {
		return command.Sticker{}, ErrNoAudioStream
	}
	data, seconds, waveform, err := c.encodeOpusWithWaveform(ctx, inputPath, info.audioStreamIdx, MaxAudioSeconds)
	if err != nil {
		return command.Sticker{}, err
	}
	return command.Sticker{
		Data:          data,
		MIMEType:      "audio/ogg; codecs=opus",
		Audio:         true,
		AudioMIMEType: "audio/ogg; codecs=opus",
		Seconds:       seconds,
		Waveform:      waveform,
	}, nil
}

func validateAttachment(attachment command.Attachment) error {
	if len(attachment.Data) > MaxInputBytes {
		return fmt.Errorf("%w (%d MiB)", ErrInputTooLarge, MaxInputBytes>>20)
	}
	return media.Validate(attachment.Data, MaxInputBytes)
}

func (c *Converter) encodeOpusWithWaveform(ctx context.Context, inputPath string, audioStreamIdx, maxSeconds int) ([]byte, uint32, []byte, error) {
	outputPath, removeOutput, err := tempPath(".ogg")
	if err != nil {
		return nil, 0, nil, err
	}
	defer removeOutput()

	mapSpec := "0:a:0"
	if audioStreamIdx >= 0 {
		mapSpec = fmt.Sprintf("0:%d", audioStreamIdx)
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-fflags", "+genpts",
		"-i", inputPath,
		"-map", mapSpec, "-map_metadata", "-1", "-map_chapters", "-1",
		"-af", fmt.Sprintf("atrim=0:%d,asetpts=PTS-STARTPTS,aresample=48000:async=1:first_pts=0", maxSeconds),
		"-t", fmt.Sprint(maxSeconds),
		"-ac", "2", "-ar", "48000", "-c:a", "libopus", "-b:a", "64k",
		"-vbr", "on", "-compression_level", "10", "-frame_duration", "20",
		"-application", "audio", "-f", "ogg", outputPath,
	}
	if err := c.run(ctx, args...); err != nil {
		return nil, 0, nil, fmt.Errorf("convert audio to Opus: %w", err)
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("read converted Opus audio: %w", err)
	}
	if len(data) > MaxAudioBytes {
		return nil, 0, nil, fmt.Errorf("converted Opus audio exceeds %d KiB", MaxAudioBytes>>10)
	}
	seconds, err := c.duration(ctx, outputPath, maxSeconds)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("read Opus duration: %w", err)
	}
	waveform, err := c.computeWaveform(ctx, outputPath)
	if err != nil {

		waveform = make([]byte, 64)
		for i := range waveform {
			waveform[i] = 52
		}
	}
	return data, seconds, waveform, nil
}

func (c *Converter) encodeWebPWithLadder(
	ctx context.Context,
	inputPath string,
	info mediaProbe,
	animated bool,
	maxSeconds int,
	meta ExifMetadata,
) ([]byte, uint32, error) {
	opaqueSquare := info.width > 0 && info.width == info.height && !alphaPixFmtRe.MatchString(info.pixFmt)
	scaleFilter := "scale=512:512:force_original_aspect_ratio=decrease:force_divisible_by=2:flags=lanczos,setsar=1,format=rgba,pad=512:512:(ow-iw)/2:(oh-ih)/2:color=black@0,format=yuva420p"
	if opaqueSquare {
		scaleFilter = "scale=512:512:flags=lanczos,setsar=1,format=yuv420p"
	}

	streamIdx := info.videoStreamIdx
	if !animated && streamIdx < 0 && info.attachedPicIdx >= 0 {
		streamIdx = info.attachedPicIdx
	}

	if !animated {
		var best []byte
		var bestOffset uint32
		for _, quality := range []int{85, 75, 65, 50, 35} {
			outputPath, removeOutput, err := tempPath(".webp")
			if err != nil {
				return nil, 0, err
			}
			err = c.encodeWebP(ctx, inputPath, outputPath, streamIdx, scaleFilter, false, float64(maxSeconds), quality, 0)
			if err != nil {
				removeOutput()
				return nil, 0, err
			}
			raw, readErr := os.ReadFile(outputPath)
			removeOutput()
			if readErr != nil {
				return nil, 0, fmt.Errorf("read converted WebP: %w", readErr)
			}
			withExif, exifOffset, exifErr := InjectWebpExif(raw, meta, 512, 512)
			if exifErr != nil {
				return nil, 0, exifErr
			}
			if best == nil || len(withExif) < len(best) {
				best = withExif
				bestOffset = exifOffset
			}
			if len(withExif) <= targetStaticBytes {
				return withExif, exifOffset, nil
			}
		}
		if len(best) > 0 && len(best) <= MaxStaticBytes {
			return best, bestOffset, nil
		}
		return nil, 0, fmt.Errorf("converted sticker exceeds WhatsApp's %d KiB size limit", MaxStaticBytes>>10)
	}

	clipDur := float64(maxSeconds)
	if info.durationSec > 0 && info.durationSec < clipDur {
		clipDur = info.durationSec
	}
	if clipDur < 0.5 {
		clipDur = float64(maxSeconds)
	}
	capFPS := 30
	if info.fps > 0 {
		srcFPS := int(math.Round(info.fps))
		if srcFPS < 1 {
			srcFPS = 1
		} else if srcFPS > 30 {
			srcFPS = 30
		}
		capFPS = srcFPS
	}

	type animCandidate struct {
		fps     int
		quality int
		dur     float64
	}
	presets := []struct {
		fps     int
		quality int
		maxDur  float64
	}{
		{30, 88, 0},
		{30, 76, 0},
		{24, 82, 0},
		{24, 70, 0},
		{20, 72, 0},
		{20, 60, 0},
		{18, 62, 0},
		{15, 62, 0},
		{15, 50, 0},
		{20, 65, 6.0},
		{18, 60, 5.0},
		{18, 55, 4.0},
		{15, 52, 3.0},
		{12, 40, 2.5},
		{10, 30, 2.0},
	}

	var cands []animCandidate
	for _, p := range presets {
		fps := min(p.fps, capFPS)
		dur := clipDur
		if p.maxDur > 0 && p.maxDur < clipDur {
			dur = p.maxDur
		}
		dup := false
		for _, existing := range cands {
			if existing.fps == fps && existing.quality == p.quality && math.Abs(existing.dur-dur) < 0.05 {
				dup = true
				break
			}
		}
		if !dup {
			cands = append(cands, animCandidate{fps: fps, quality: p.quality, dur: dur})
		}
	}

	startIdx := 0
	switch {
	case clipDur <= 3.5:
		startIdx = 0
	case clipDur <= 6.5:
		startIdx = min(2, len(cands)-1)
	default:
		startIdx = min(4, len(cands)-1)
	}

	type attemptResult struct {
		data   []byte
		offset uint32
	}
	tried := make(map[int]attemptResult, len(cands))
	var bestFit []byte
	var bestFitOffset uint32
	bestFitIdx := -1
	var smallestOver []byte

	tryPreset := func(i int) (attemptResult, error) {
		if res, ok := tried[i]; ok {
			return res, nil
		}
		cand := cands[i]
		outputPath, removeOutput, err := tempPath(".webp")
		if err != nil {
			return attemptResult{}, err
		}
		err = c.encodeWebP(ctx, inputPath, outputPath, streamIdx, scaleFilter, true, cand.dur, cand.quality, cand.fps)
		if err != nil {
			removeOutput()
			return attemptResult{}, err
		}
		raw, readErr := os.ReadFile(outputPath)
		removeOutput()
		if readErr != nil {
			return attemptResult{}, fmt.Errorf("read converted WebP: %w", readErr)
		}
		withExif, exifOffset, exifErr := InjectWebpExif(raw, meta, 512, 512)
		if exifErr != nil {
			return attemptResult{}, exifErr
		}
		res := attemptResult{data: withExif, offset: exifOffset}
		tried[i] = res
		if len(withExif) <= MaxAnimatedBytes {
			if bestFitIdx == -1 || i < bestFitIdx {
				bestFit = withExif
				bestFitOffset = exifOffset
				bestFitIdx = i
			}
		} else if smallestOver == nil || len(withExif) < len(smallestOver) {
			smallestOver = withExif
		}
		return res, nil
	}

	res, err := tryPreset(startIdx)
	if err != nil {
		return nil, 0, err
	}

	if len(res.data) <= targetAnimatedBytes {
		curIdx := startIdx
		curLen := len(res.data)
		for upgrades := 0; upgrades < 2 && curIdx > 0 && curLen < targetAnimatedBytes*85/100; upgrades++ {
			nextIdx := curIdx - 1
			if curLen < targetAnimatedBytes*60/100 {
				nextIdx = 0
			}
			if _, ok := tried[nextIdx]; ok {
				if nextIdx == curIdx-1 {
					break
				}
				nextIdx = curIdx - 1
				if _, ok2 := tried[nextIdx]; ok2 {
					break
				}
			}
			upRes, err := tryPreset(nextIdx)
			if err != nil {
				return nil, 0, err
			}
			if len(upRes.data) <= targetAnimatedBytes {
				curIdx = nextIdx
				curLen = len(upRes.data)
			} else {
				break
			}
		}
		if len(bestFit) > 0 {
			return bestFit, bestFitOffset, nil
		}
	} else {
		curIdx := startIdx
		curLen := len(res.data)
		for curIdx < len(cands)-1 {
			ratio := float64(curLen) / float64(targetAnimatedBytes)
			step := 1
			if ratio > 1.8 {
				step = 3
			} else if ratio > 1.35 {
				step = 2
			}
			nextIdx := min(curIdx+step, len(cands)-1)
			downRes, err := tryPreset(nextIdx)
			if err != nil {
				return nil, 0, err
			}
			curIdx = nextIdx
			curLen = len(downRes.data)
			if curLen <= targetAnimatedBytes {
				if curIdx > 0 {
					if _, seen := tried[curIdx-1]; !seen && curLen < targetAnimatedBytes*82/100 {
						_, err := tryPreset(curIdx - 1)
						if err != nil {
							return nil, 0, err
						}
					}
				}
				break
			}
		}
		if len(bestFit) > 0 {
			return bestFit, bestFitOffset, nil
		}
	}

	if len(smallestOver) > 0 {
		if trimmed, ok := TrimAnimatedWebp(smallestOver, MaxAnimatedBytes-1024); ok && CountWebpAnimFrames(trimmed) > 1 {
			if withExif, exifOffset, exifErr := InjectWebpExif(trimmed, meta, 512, 512); exifErr == nil && len(withExif) <= MaxAnimatedBytes {
				return withExif, exifOffset, nil
			}
		}
	}

	return c.encodeWebPWithLadder(ctx, inputPath, info, false, maxSeconds, meta)
}

func (c *Converter) encodeWebP(
	ctx context.Context,
	inputPath, outputPath string,
	videoStreamIdx int,
	scaleFilter string,
	animated bool,
	maxSeconds float64,
	quality, fps int,
) error {
	mapSpec := "0:v:0"
	if videoStreamIdx >= 0 {
		mapSpec = fmt.Sprintf("0:%d", videoStreamIdx)
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-fflags", "+genpts", "-err_detect", "ignore_err",
		"-i", inputPath, "-map", mapSpec,
	}
	if animated {
		durStr := strconv.FormatFloat(maxSeconds, 'f', 2, 64)
		args = append(args,
			"-t", durStr,
			"-an",
			"-fps_mode", "cfr",
			"-vf", fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d:round=near,%s", fps, scaleFilter),
			"-vcodec", "libwebp_anim",
			"-lossless", "0",
			"-q:v", fmt.Sprint(quality),
			"-compression_level", "4",
			"-loop", "0",
			"-preset", "default",
		)
	} else {
		args = append(args,
			"-frames:v", "1",
			"-an",
			"-vf", scaleFilter,
			"-vcodec", "libwebp",
			"-lossless", "0",
			"-q:v", fmt.Sprint(quality),
			"-compression_level", "6",
		)
	}
	args = append(args, outputPath)
	return c.run(ctx, args...)
}

func (c *Converter) computeWaveform(ctx context.Context, oggPath string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.ffmpeg, "-v", "error", "-nostdin", "-i", oggPath, "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pcm, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}

	out := make([]byte, 64)
	totalSamples := len(pcm) / 2
	if totalSamples < 64 {
		for i := range out {
			out[i] = 18
		}
		return out, nil
	}

	blockSize := totalSamples / 64
	peaks := make([]float64, 64)
	var maxVal float64
	for b := range 64 {
		start := b * blockSize
		end := start + blockSize
		if b == 63 {
			end = totalSamples
		}
		var sumSq float64
		for s := start; s < end; s++ {
			sample := float64(int16(binary.LittleEndian.Uint16(pcm[s*2:s*2+2]))) / 32768.0
			sumSq += sample * sample
		}
		rms := math.Sqrt(sumSq / float64(max(1, end-start)))
		peaks[b] = rms
		if rms > maxVal {
			maxVal = rms
		}
	}

	scale := 1.0
	if maxVal > 1e-4 {
		scale = 1.0 / maxVal
	}
	for i := range 64 {
		scaled := math.Pow(peaks[i]*scale, 0.72) * 100.0
		v := math.Round(scaled)
		if v < 0 {
			v = 0
		} else if v > 100 {
			v = 100
		}
		out[i] = byte(v)
	}
	return out, nil
}

func (c *Converter) probeMedia(ctx context.Context, path string) (mediaProbe, error) {
	if err := ffmpegSem.acquire(ctx); err != nil {
		return mediaProbe{}, err
	}
	defer ffmpegSem.release()
	cmd := exec.CommandContext(ctx, c.ffprobePath(), "-v", "error", "-show_format", "-show_streams", "-of", "json", path)
	output, err := cmd.Output()
	if err != nil {
		return mediaProbe{}, fmt.Errorf("run ffprobe: %w", err)
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Index        int    `json:"index"`
			CodecType    string `json:"codec_type"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			Channels     int    `json:"channels"`
			PixFmt       string `json:"pix_fmt"`
			Duration     string `json:"duration"`
			AvgFrameRate string `json:"avg_frame_rate"`
			RFrameRate   string `json:"r_frame_rate"`
			Disposition  struct {
				Default     int `json:"default"`
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return mediaProbe{}, fmt.Errorf("parse ffprobe output: %w", err)
	}

	res := mediaProbe{videoStreamIdx: -1, attachedPicIdx: -1, audioStreamIdx: -1}
	if d, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && d > 0 {
		res.durationSec = d
	}
	audioScore := -1
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			if s.Disposition.AttachedPic != 0 {
				res.hasAttachedPic = true
				if res.attachedPicIdx < 0 {
					res.attachedPicIdx = s.Index
				}
				if res.width == 0 {
					res.width = s.Width
					res.height = s.Height
					res.pixFmt = s.PixFmt
				}
				continue
			}
			if !res.hasVideo {
				res.hasVideo = true
				res.videoStreamIdx = s.Index
				res.width = s.Width
				res.height = s.Height
				res.pixFmt = s.PixFmt
				if fps := parseFrameRate(s.AvgFrameRate); fps > 0 {
					res.fps = fps
				} else if fps := parseFrameRate(s.RFrameRate); fps > 0 {
					res.fps = fps
				}
				if res.durationSec == 0 {
					if d, err := strconv.ParseFloat(strings.TrimSpace(s.Duration), 64); err == nil && d > 0 {
						res.durationSec = d
					}
				}
			}
		case "audio":
			res.hasAudio = true
			score := 0
			if s.Channels > 0 {
				score += 1
			}
			if s.Disposition.Default != 0 {
				score += 2
			}
			if score > audioScore {
				audioScore = score
				res.audioStreamIdx = s.Index
			}
			if res.durationSec == 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(s.Duration), 64); err == nil && d > 0 {
					res.durationSec = d
				}
			}
		}
	}
	return res, nil
}

func (c *Converter) run(ctx context.Context, args ...string) error {
	if err := ffmpegSem.acquire(ctx); err != nil {
		return err
	}
	defer ffmpegSem.release()
	cmd := exec.CommandContext(ctx, c.ffmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return fmt.Errorf("%w: %s", err, message)
		}
		return err
	}
	return nil
}

func (c *Converter) duration(ctx context.Context, path string, maxSeconds int) (uint32, error) {
	if err := ffmpegSem.acquire(ctx); err != nil {
		return 0, err
	}
	defer ffmpegSem.release()
	cmd := exec.CommandContext(ctx, c.ffprobePath(), "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", path)
	output, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("run ffprobe: %w", err)
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil {
		return 0, fmt.Errorf("parse duration %q: %w", strings.TrimSpace(string(output)), err)
	}
	if seconds <= 0 {
		return 0, fmt.Errorf("converted audio duration %.2fs is outside the supported range", seconds)
	}
	if seconds > float64(maxSeconds) {
		return uint32(maxSeconds), nil
	}
	rounded := uint32(math.Round(seconds))
	if rounded < 1 {
		rounded = 1
	}
	return rounded, nil
}

func parseFrameRate(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0/0" {
		return 0
	}
	var fps float64
	if numStr, denStr, ok := strings.Cut(raw, "/"); ok {
		num, err1 := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
		den, err2 := strconv.ParseFloat(strings.TrimSpace(denStr), 64)
		if err1 != nil || err2 != nil || den <= 0 {
			return 0
		}
		fps = num / den
	} else {
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return 0
		}
		fps = parsed
	}
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 || fps > 240 {
		return 0
	}
	return fps
}

func (c *Converter) ffprobePath() string {
	base := filepath.Base(c.ffmpeg)
	probeName := "ffprobe"
	if strings.HasSuffix(strings.ToLower(base), ".exe") {
		probeName = "ffprobe.exe"
	}
	if !strings.ContainsRune(c.ffmpeg, os.PathSeparator) && base == c.ffmpeg {
		return probeName
	}
	if strings.EqualFold(strings.TrimSuffix(base, filepath.Ext(base)), "ffmpeg") {
		dir := filepath.Dir(c.ffmpeg)
		if dir == "." {
			return "." + string(os.PathSeparator) + probeName
		}
		return filepath.Join(dir, probeName)
	}
	return probeName
}

func writeInput(data []byte, suffix string) (string, func(), error) {
	path, cleanup, err := tempPath(suffix)
	if err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("write media input: %w", err)
	}
	return path, cleanup, nil
}

func tempPath(suffix string) (string, func(), error) {
	file, err := os.CreateTemp("", "sonicos-media-*")
	if err != nil {
		return "", nil, fmt.Errorf("create media temp file: %w", err)
	}
	path := file.Name() + suffix
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", nil, fmt.Errorf("close media temp file: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		_ = os.Remove(file.Name())
		return "", nil, fmt.Errorf("prepare media temp file: %w", err)
	}
	return path, func() { _ = os.Remove(path) }, nil
}

func suffixFor(mimeType string, kind command.MediaKind) string {
	if strings.Contains(mimeType, "/") {
		subtype := strings.ToLower(strings.TrimSpace(strings.SplitN(strings.SplitN(mimeType, ";", 2)[0], "/", 2)[1]))
		switch subtype {
		case "jpeg":
			return ".jpg"
		case "quicktime":
			return ".mov"
		case "x-matroska":
			return ".mkv"
		}
		if clean := sanitizeExt(subtype); clean != "" {
			return "." + clean
		}
	}
	switch kind {
	case command.MediaImage:
		return ".img"
	case command.MediaVideo:
		return ".video"
	case command.MediaAudio:
		return ".audio"
	default:
		return ".bin"
	}
}

func sanitizeExt(subtype string) string {
	if subtype == "" || strings.Contains(subtype, "..") {
		return ""
	}
	var b strings.Builder
	for _, r := range subtype {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '+' || r == '-' {
			b.WriteRune(r)
		} else {
			return ""
		}
	}
	return strings.Trim(b.String(), ".")
}
