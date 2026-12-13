package tapedeck

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// BuildInput describes the audio source, metadata, and visual options for a Tape Deck card.
type BuildInput struct {
	AudioPath     string
	AudioData     []byte
	AudioExt      string // optional hint like ".mp3", ".ogg", ".wav", ".mp4"
	Title         string
	Artist        string
	CoverBytes    []byte
	Heatmap       []HeatmapPoint
	ExplicitStart *float64
	Theme         Theme
	MaxHTMLBytes  int
}

// BuildOutput contains the rendered HTML card plus summary metadata for captions/logging.
type BuildOutput struct {
	HTML        string
	HTMLBytes   int
	Prepared    PreparedAudio
	HasCoverArt bool
}

// BuildDeck builds a high-resolution SonicOS Signature Cassette Deck HTML card
// strictly fitting within MaxHTMLBytes (defaulting to TAPE_MAX_HTML_BYTES / 240 KiB).
func BuildDeck(ctx context.Context, in BuildInput) (BuildOutput, error) {
	audioPath := strings.TrimSpace(in.AudioPath)
	if audioPath == "" {
		if len(in.AudioData) == 0 {
			return BuildOutput{}, fmt.Errorf("missing audio input")
		}
		ext := strings.TrimSpace(in.AudioExt)
		if ext == "" {
			ext = ".bin"
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		tmp, err := os.CreateTemp("", "sonicos-deck-src-*"+ext)
		if err != nil {
			return BuildOutput{}, fmt.Errorf("create temp audio file: %w", err)
		}
		if _, werr := tmp.Write(in.AudioData); werr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			return BuildOutput{}, fmt.Errorf("write temp audio: %w", werr)
		}
		_ = tmp.Close()
		audioPath = tmp.Name()
		defer func() { _ = os.Remove(audioPath) }()
	}

	maxHTML := in.MaxHTMLBytes
	if maxHTML <= 0 {
		maxHTML = MaxHTMLBytes()
	}

	theme := in.Theme
	if theme.Primary == "" {
		theme = DefaultTheme()
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "SONICOS TAPE"
	}
	artist := strings.TrimSpace(in.Artist)

	probe := probeAudioDetailed(ctx, audioPath)
	// Choose a preliminary seek hint for video-frame cover extraction before finalizing clip.
	coverSeek := 0.0
	if in.ExplicitStart != nil && *in.ExplicitStart > 0 {
		coverSeek = *in.ExplicitStart
	} else if probe.Duration > 40 {
		coverSeek = 20
	}
	coverURI := ExtractCoverDataURI(ctx, in.CoverBytes, audioPath, coverSeek, probe.HasVideo, probe.HasArt)

	const placeholderMeta = "OPUS 128K · PEAK 00:00"
	cfg := CardConfig{
		Title:           title,
		Artist:          artist,
		AudioMIME:       "audio/mpeg",
		MetaLabel:       placeholderMeta,
		CoverDataURI:    coverURI,
		Theme:           theme,
		IncludeDrumPads: true,
	}
	overhead := EstimateOverheadBytes(cfg)
	maxBase64Bytes := maxHTML - overhead - 256
	maxRawBytes := (maxBase64Bytes / 4) * 3

	prep, err := PrepareAudioForDeck(ctx, audioPath, maxRawBytes, in.Heatmap, in.ExplicitStart)
	if err != nil {
		return BuildOutput{}, err
	}

	metaBadge := fmt.Sprintf("%d KBPS · %s", prep.BitrateKbps, prep.ClipSource)
	if prep.MIMEType == "audio/ogg" {
		metaBadge = fmt.Sprintf("OPUS %dK · %s", prep.BitrateKbps, prep.ClipSource)
	} else if prep.MIMEType == "audio/mp4" {
		metaBadge = fmt.Sprintf("%d KBPS AAC · %s", prep.BitrateKbps, prep.ClipSource)
	}

	cfg.AudioMIME = prep.MIMEType
	cfg.MetaLabel = metaBadge
	cfg.AudioBase64 = base64.StdEncoding.EncodeToString(prep.Data)

	html := RenderHTML(cfg)
	if len(html) > maxHTML {
		return BuildOutput{}, fmt.Errorf("rendered HTML %d bytes exceeds limit %d", len(html), maxHTML)
	}

	return BuildOutput{
		HTML:        html,
		HTMLBytes:   len(html),
		Prepared:    prep,
		HasCoverArt: coverURI != "",
	}, nil
}
