package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/tapedeck"
)

func init() {
	command.Register(command.Command{
		Name:        "tape",
		Aliases:     []string{"deck", "tapedeck", "cassette"},
		Category:    "Media & Stickers",
		Description: "Play a song in a Tape Deck or convert a replied audio/video/link/text into a Tape Deck: !tape <song name|url> | reply with !tape [1:15] [--theme=obsidian|steel|crimson|lime|amber]",
		Handler:     tapeHandler,
	})
}

var (
	tsClockRe = regexp.MustCompile(`^(\d+):(\d{1,2})(?::(\d{1,2}))?$`)
	tsSecRe   = regexp.MustCompile(`^(\d+(?:\.\d+)?)s$`)
	urlInText = regexp.MustCompile(`https?://[^\s<>"]+`)
)

type parsedTapeArgs struct {
	Theme      tapedeck.Theme
	HasTheme   bool
	StartSec   *float64
	EditBypass *bool
	Query      string
	URL        string
}

func parseTimestampToken(tok string) (float64, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(tok, "@"))
	if s == "" {
		return 0, false
	}
	if m := tsSecRe.FindStringSubmatch(strings.ToLower(s)); m != nil {
		v, err := strconv.ParseFloat(m[1], 64)
		if err == nil && v >= 0 {
			return v, true
		}
		return 0, false
	}
	if m := tsClockRe.FindStringSubmatch(s); m != nil {
		if m[3] != "" {
			h, _ := strconv.Atoi(m[1])
			mn, _ := strconv.Atoi(m[2])
			sc, _ := strconv.Atoi(m[3])
			if mn < 60 && sc < 60 {
				return float64(h*3600 + mn*60 + sc), true
			}
			return 0, false
		}
		mn, _ := strconv.Atoi(m[1])
		sc, _ := strconv.Atoi(m[2])
		if sc < 60 {
			return float64(mn*60 + sc), true
		}
	}
	return 0, false
}

func parseTapeArgs(args []string, allowBareTheme bool) parsedTapeArgs {
	out := parsedTapeArgs{Theme: tapedeck.DefaultTheme()}
	var rest []string

	for i := 0; i < len(args); i++ {
		tok := strings.TrimSpace(args[i])
		if tok == "" {
			continue
		}
		low := strings.ToLower(tok)

		if low == "--no-edit" || low == "--noedit" {
			v := false
			out.EditBypass = &v
			continue
		}
		if low == "--edit" {
			v := true
			out.EditBypass = &v
			continue
		}

		if strings.HasPrefix(low, "--theme=") || strings.HasPrefix(low, "-t=") || strings.HasPrefix(low, "theme=") {
			val := strings.SplitN(tok, "=", 2)[1]
			if th, ok := tapedeck.ResolveTheme(val); ok {
				out.Theme = th
				out.HasTheme = true
			}
			continue
		}
		if (low == "--theme" || low == "-t") && i+1 < len(args) {
			if th, ok := tapedeck.ResolveTheme(args[i+1]); ok {
				out.Theme = th
				out.HasTheme = true
				i++
				continue
			}
		}

		if strings.HasPrefix(low, "--start=") || strings.HasPrefix(low, "-s=") || strings.HasPrefix(low, "start=") {
			val := strings.SplitN(tok, "=", 2)[1]
			if sec, ok := parseTimestampToken(val); ok {
				out.StartSec = &sec
			}
			continue
		}
		if (low == "--start" || low == "-s") && i+1 < len(args) {
			if sec, ok := parseTimestampToken(args[i+1]); ok {
				out.StartSec = &sec
				i++
				continue
			}
		}

		if out.StartSec == nil {
			if sec, ok := parseTimestampToken(tok); ok {
				out.StartSec = &sec
				continue
			}
		}

		if allowBareTheme && !out.HasTheme {
			if th, ok := tapedeck.ResolveTheme(tok); ok {
				out.Theme = th
				out.HasTheme = true
				continue
			}
		}

		if out.URL == "" && looksLikeMediaURL(tok) {
			out.URL = tok
		}
		rest = append(rest, tok)
	}

	out.Query = strings.TrimSpace(strings.Join(rest, " "))
	return out
}

func fetchThumbnailBytes(ctx context.Context, rawURL string) []byte {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil
	}
	thumbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	safeURL, err := validateMediaURL(thumbCtx, trimmed)
	if err != nil {
		return nil
	}
	mf, err := downloadDirectImage(thumbCtx, safeURL)
	if err != nil {
		return nil
	}
	defer mf.Close()

	if len(mf.Data) > 0 {
		return mf.Data
	}
	if mf.Path != "" && mf.Size <= 4<<20 {
		if data, rerr := os.ReadFile(mf.Path); rerr == nil {
			return data
		}
	}
	return nil
}

func deliverURLAsTapeDeck(
	ctx context.Context,
	rawURL string,
	opts parsedTapeArgs,
	fallbackTitle string,
	fallbackArtist string,
	reply command.ReplyFunc,
) error {
	safeURL, err := validateMediaURL(ctx, rawURL)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid URL: %v", err)})
	}
	delivered, dlErr, sendErr := deliverCandidateAsTapeDeck(ctx, safeURL, opts, fallbackTitle, fallbackArtist, reply)
	if delivered {
		return sendErr
	}
	return replyDownloadError(ctx, safeURL, dlErr, reply)
}

func deliverCandidateAsTapeDeck(
	ctx context.Context,
	safeURL string,
	opts parsedTapeArgs,
	fallbackTitle string,
	fallbackArtist string,
	reply command.ReplyFunc,
) (delivered bool, dlErr error, sendErr error) {
	var meta *ytdlpMeta
	if m, merr := probeMedia(ctx, safeURL); merr == nil {
		meta = m
	}

	audioOpt := dlOption{
		Label:        "🎵 Audio · MP3",
		Kind:         "audio",
		FormatSpec:   "bestaudio/best",
		AudioBitrate: "0",
	}
	mf, err := downloadOption(ctx, safeURL, audioOpt)
	if err != nil {
		return false, err, nil
	}
	defer mf.Close()

	title := fallbackTitle
	artist := fallbackArtist
	var coverBytes []byte
	var heatmap []tapedeck.HeatmapPoint
	if meta != nil {
		if strings.TrimSpace(meta.Title) != "" {
			title = meta.Title
		}
		if ch := strings.TrimSpace(meta.Channel); ch != "" {
			artist = ch
		} else if up := strings.TrimSpace(meta.Uploader); up != "" {
			artist = up
		}
		heatmap = meta.Heatmap
		if strings.TrimSpace(meta.Thumbnail) != "" {
			coverBytes = fetchThumbnailBytes(ctx, meta.Thumbnail)
		}
	}
	if strings.TrimSpace(title) == "" {
		title = hostFallbackTitle(safeURL)
	}

	deck, derr := tapedeck.BuildDeck(ctx, tapedeck.BuildInput{
		AudioPath:     mf.Path,
		Title:         title,
		Artist:        artist,
		CoverBytes:    coverBytes,
		Heatmap:       heatmap,
		ExplicitStart: opts.StartSec,
		Theme:         opts.Theme,
	})
	if derr != nil {
		slog.Warn("tapedeck build failed", "url", safeURL, "error", derr)
		return true, nil, reply(ctx, command.Reply{Text: "Could not encode that audio into a Tape Deck card."})
	}

	slog.Info("tapedeck: card ready",
		"title", title,
		"html_bytes", deck.HTMLBytes,
		"audio_bytes", len(deck.Prepared.Data),
		"bitrate_kbps", deck.Prepared.BitrateKbps,
		"clip_source", deck.Prepared.ClipSource,
		"cover", deck.HasCoverArt,
	)

	cardErr := reply(ctx, command.Reply{
		RichHTML: &command.RichHTMLReply{
			HTML:       deck.HTML,
			EditBypass: opts.EditBypass,
		},
	})
	if cardErr != nil {
		slog.Warn("tapedeck send failed", "url", safeURL, "error", cardErr)
		return true, nil, reply(ctx, command.Reply{Text: "Could not send Tape Deck card right now."})
	}
	return true, nil, nil
}

func attachmentExt(att command.Attachment) string {
	mime := strings.ToLower(strings.TrimSpace(att.MIMEType))
	switch {
	case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
		return ".mp3"
	case strings.Contains(mime, "mp4"), strings.Contains(mime, "m4a"):
		return ".mp4"
	case strings.Contains(mime, "ogg"), strings.Contains(mime, "opus"):
		return ".ogg"
	case strings.Contains(mime, "wav"):
		return ".wav"
	case strings.Contains(mime, "webm"):
		return ".webm"
	case att.Kind == command.MediaVideo:
		return ".mp4"
	default:
		return ".ogg"
	}
}

func tapeHandler(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	prefix := botPrefix()

	src := msg.StickerAudioSource
	if src == nil {
		src = msg.MediaSource
	}
	if src == nil {
		src = msg.QuotedMedia
	}

	if src != nil {
		opts := parseTapeArgs(args, true)
		att, err := src.Download(ctx)
		if err != nil {
			slog.Error("tape: download quoted media failed", "error", err)
			return reply(ctx, command.Reply{Text: "Couldn't download that media."})
		}
		if att.Kind == command.MediaImage {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Reply to an audio note, song, video, sound sticker, link, or text message with `%stape`.", prefix)})
		}
		if att.Kind == command.MediaSticker && msg.StickerAudioSource == nil {
			return reply(ctx, command.Reply{Text: "That sticker has no embedded sound track. Reply to a sound sticker, audio, video, or text message."})
		}

		title := strings.TrimSpace(opts.Query)
		if title == "" {
			if q := strings.TrimSpace(msg.QuotedText); q != "" {
				title = truncateRunes(strings.Join(strings.Fields(q), " "), 36)
			} else if att.Kind == command.MediaVideo {
				title = "Video Track"
			} else if msg.QuotedSticker != nil {
				title = "Sound Sticker"
			} else {
				title = "Audio Deck"
			}
		}

		deck, err := tapedeck.BuildDeck(ctx, tapedeck.BuildInput{
			AudioData:     att.Data,
			AudioExt:      attachmentExt(att),
			Title:         title,
			Artist:        "SonicOS",
			ExplicitStart: opts.StartSec,
			Theme:         opts.Theme,
		})
		if err != nil {
			slog.Error("tape: build media deck failed", "error", err)
			return reply(ctx, command.Reply{Text: "Couldn't convert that media into a Tape Deck card (make sure it contains an audio track)."})
		}
		return reply(ctx, command.Reply{
			RichHTML: &command.RichHTMLReply{
				HTML:       deck.HTML,
				EditBypass: opts.EditBypass,
			},
		})
	}

	// Quoted sticker without an audio stream cached in StickerAudioSource.
	if msg.QuotedSticker != nil && !msg.QuotedSticker.IsAudioSticker {
		return reply(ctx, command.Reply{Text: "That sticker has no embedded sound track. Reply to a sound sticker, audio, video, or text message."})
	}

	// Quoted View-Once that couldn't be hydrated.
	if msg.QuotedViewOnce && src == nil {
		return reply(ctx, command.Reply{Text: "Couldn't load that view-once media to build a Tape Deck."})
	}

	opts := parseTapeArgs(args, false)
	if strings.TrimSpace(msg.QuotedText) != "" && len(args) > 0 {
		quotedOpts := parseTapeArgs(args, true)
		if quotedOpts.Query == "" {
			opts = quotedOpts
		}
	}

	// URL in args or quoted text.
	targetURL := opts.URL
	if targetURL == "" && opts.Query == "" && msg.QuotedText != "" {
		if m := urlInText.FindString(msg.QuotedText); m != "" {
			targetURL = m
		}
	}
	if targetURL != "" {
		return deliverURLAsTapeDeck(ctx, targetURL, opts, "", "", reply)
	}

	// Explicit song query: !tape <song name>
	if opts.Query != "" {
		results, err := searchYouTube(ctx, opts.Query, 3)
		if err != nil {
			return replyDownloadError(ctx, "ytsearch:"+opts.Query, err, reply)
		}
		var lastErr error
		var lastURL string
		for i, res := range results {
			safeURL, verr := validateMediaURL(ctx, res.URL)
			if verr != nil {
				lastErr = verr
				lastURL = res.URL
				continue
			}
			delivered, derr, sendErr := deliverCandidateAsTapeDeck(ctx, safeURL, opts, res.Title, res.Channel, reply)
			if delivered {
				return sendErr
			}
			lastErr = derr
			lastURL = safeURL
			if shouldFallbackSearchCandidate(derr) && i+1 < len(results) {
				slog.Warn("tape: candidate failed, trying next search result", "index", i, "url", safeURL, "error", derr)
				continue
			}
			break
		}
		return replyDownloadError(ctx, lastURL, lastErr, reply)
	}

	// Quoted plain text -> emotional TTS inside the Tape Deck.
	if quoted := strings.TrimSpace(msg.QuotedText); quoted != "" {
		res, err := synthesizeSpeechForPlugin(ctx, quoted, "", "", "")
		if err != nil {
			slog.Error("tape: tts synthesis failed", "error", err)
			return reply(ctx, command.Reply{Text: "❌ Could not generate speech for that quoted text right now."})
		}
		ext := ".mp3"
		if strings.EqualFold(res.Format, "wav") {
			ext = ".wav"
		}
		title := truncateRunes(strings.Join(strings.Fields(quoted), " "), 34)
		artist := "SonicOS " + strings.ToUpper(res.Provider)
		deck, err := tapedeck.BuildDeck(ctx, tapedeck.BuildInput{
			AudioData: res.Audio,
			AudioExt:  ext,
			Title:     title,
			Artist:    artist,
			Theme:     opts.Theme,
		})
		if err != nil {
			slog.Error("tape: build TTS deck failed", "error", err)
			return reply(ctx, command.Reply{Text: "Could not encode TTS audio into a Tape Deck card."})
		}
		return reply(ctx, command.Reply{
			RichHTML: &command.RichHTMLReply{
				HTML:       deck.HTML,
				EditBypass: opts.EditBypass,
			},
		})
	}

	return reply(ctx, command.Reply{
		Text: fmt.Sprintf(
			"📼 *SonicOS Tape Deck*\n• Play a song in Tape Deck: `%stape [1:15] [--theme=obsidian|steel|crimson|lime|amber] <song name or URL>`\n• Convert a song/audio/video/voice/text: reply to it with `%stape [1:15] [theme]`",
			prefix, prefix,
		),
	})
}
