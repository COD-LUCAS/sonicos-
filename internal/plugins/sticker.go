package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/sticker"
)

const stickerAttempts = 3

var stickerConverter = sticker.NewConverter(os.Getenv("FFMPEG_PATH"))

func init() {
	command.Register(command.Command{
		Name:        "sticker",
		Aliases:     []string{"s"},
		Category:    "Media & Stickers",
		Description: "Create a sticker from an image or short video",
		Handler:     makeSticker,
	})
	command.Register(command.Command{
		Name:        "stdio",
		Aliases:     []string{"audiosticker"},
		Category:    "Media & Stickers",
		Description: "Create a playable WhatsApp sound sticker from audio or video",
		Handler:     makeAudioSticker,
	})
}

func downloadMediaWithRetry(ctx context.Context, src command.MediaSource) (command.Attachment, error) {
	var media command.Attachment
	err := withRetry(ctx, stickerAttempts, func(ctx context.Context) error {
		att, err := src.Download(ctx)
		if err != nil {
			return err
		}
		media = att
		return nil
	}, isNonRetryableMediaError)
	return media, err
}

func isNonRetryableMediaError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "MiB limit") || errors.Is(err, sticker.ErrInputTooLarge)
}

func makeSticker(ctx context.Context, message command.Message, _ []string, reply command.ReplyFunc) error {
	if message.MediaSource == nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Attach or reply to an image or video, then send %ssticker.", botPrefix())})
	}
	media, err := downloadMediaWithRetry(ctx, message.MediaSource)
	if err != nil {
		slog.Error("download sticker media", "error", err)
		if isNonRetryableMediaError(err) {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("That media is too large (max %d MiB). Try a shorter or smaller clip.", sticker.MaxInputBytes>>20)})
		}
		return reply(ctx, command.Reply{Text: "Couldn't download that media. Try again."})
	}
	converted, err := stickerConverter.ToWebP(ctx, media)
	if err != nil {
		slog.Error("create WebP sticker", "error", err)
		if errors.Is(err, sticker.ErrInputTooLarge) {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("That media is too large (max %d MiB). Try a shorter or smaller clip.", sticker.MaxInputBytes>>20)})
		}
		return reply(ctx, command.Reply{Text: "Couldn't convert that media. Try a shorter video or another image."})
	}
	return reply(ctx, command.Reply{Sticker: &converted})
}

func makeAudioSticker(ctx context.Context, message command.Message, _ []string, reply command.ReplyFunc) error {
	if message.MediaSource == nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Attach or reply to audio or a video with audio, then send %sstdio.", botPrefix())})
	}
	media, err := downloadMediaWithRetry(ctx, message.MediaSource)
	if err != nil {
		slog.Error("download audio sticker media", "error", err)
		if isNonRetryableMediaError(err) {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("That media is too large (max %d MiB). Try a shorter or smaller clip.", sticker.MaxInputBytes>>20)})
		}
		return reply(ctx, command.Reply{Text: "Couldn't download that media. Try again."})
	}
	converted, err := stickerConverter.ToSoundSticker(ctx, media)
	if err != nil {
		slog.Error("create sound sticker", "error", err)
		switch {
		case errors.Is(err, sticker.ErrNoAudioStream):
			return reply(ctx, command.Reply{Text: fmt.Sprintf("That video has no audio track. Use %ssticker for a silent video sticker, or %sdub to add audio.", botPrefix(), botPrefix())})
		case errors.Is(err, sticker.ErrInputTooLarge):
			return reply(ctx, command.Reply{Text: fmt.Sprintf("That media is too large (max %d MiB). Try a shorter or smaller clip.", sticker.MaxInputBytes>>20)})
		default:
			return reply(ctx, command.Reply{Text: "Couldn't convert that media into a sound sticker. Try a shorter clip or a different video/audio file."})
		}
	}
	var peak byte
	for _, v := range converted.Waveform {
		if v > peak {
			peak = v
		}
	}
	slog.Debug("sound sticker ready",
		"webp_bytes", len(converted.Data),
		"audio_bytes", len(converted.AudioData),
		"seconds", converted.Seconds,
		"animated", converted.Animated,
		"exif_offset", converted.ExifOffset,
		"waveform_peak", peak,
	)
	return reply(ctx, command.Reply{Sticker: &converted})
}

// withRetry runs fn up to attempts times with linear backoff, stopping early if
// the context is cancelled or shouldStop returns true. It exists to absorb transient
// download/decrypt failures.
func withRetry(ctx context.Context, attempts int, fn func(context.Context) error, shouldStop func(error) bool) error {
	if attempts < 1 {
		attempts = 1
	}
	var err error
	for i := 0; i < attempts; i++ {
		if err = fn(ctx); err == nil {
			return nil
		}
		if (shouldStop != nil && shouldStop(err)) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(i+1) * 400 * time.Millisecond):
		}
	}
	return err
}

func botPrefix() string {
	return command.CurrentPrefix()
}
