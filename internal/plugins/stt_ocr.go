package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/ai"
)

func init() {
	command.Register(command.Command{
		Name:        "stt",
		Aliases:     []string{"transcribe", "voicetotext"},
		Category:    "Utilities",
		Description: "Transcribe a replied voice note or audio message using Groq Whisper: !stt [lang]",
		Handler:     sttCmd,
	})
	command.Register(command.Command{
		Name:        "ocr",
		Aliases:     []string{"readtext", "img2text"},
		Category:    "Utilities",
		Description: "Extract text from an attached or replied image using AI Vision",
		Handler:     ocrCmd,
	})
}

func sttCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	src := msg.MediaSource
	if src == nil {
		src = msg.QuotedMedia
	}
	if src == nil {
		src = msg.StickerAudioSource
	}
	if src == nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Reply to a voice note, audio, or video with `%sstt`.", botPrefix())})
	}
	att, err := src.Download(ctx)
	if err != nil || len(att.Data) == 0 {
		slog.Warn("stt: download audio failed", "chat", msg.Chat, "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't download that audio message."})
	}
	if att.Kind != command.MediaAudio && att.Kind != command.MediaVideo && !strings.Contains(strings.ToLower(att.MIMEType), "audio") && !strings.Contains(strings.ToLower(att.MIMEType), "ogg") {
		return reply(ctx, command.Reply{Text: "Please reply to a voice note, audio, or video message."})
	}

	ext := "ogg"
	lowerMIME := strings.ToLower(att.MIMEType)
	switch {
	case strings.Contains(lowerMIME, "mpeg") || strings.Contains(lowerMIME, "mp3"):
		ext = "mp3"
	case strings.Contains(lowerMIME, "mp4") || strings.Contains(lowerMIME, "m4a"):
		ext = "m4a"
	case strings.Contains(lowerMIME, "wav"):
		ext = "wav"
	case strings.Contains(lowerMIME, "webm"):
		ext = "webm"
	}

	langHint := ""
	if len(args) > 0 {
		langHint = strings.TrimSpace(args[0])
	}

	transcript, err := ai.Default().TranscribeAudio(ctx, att.Data, "audio."+ext, langHint)
	if err != nil {
		slog.Warn("stt: transcription failed", "chat", msg.Chat, "error", err)
		return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ %v", err)})
	}
	return reply(ctx, command.Reply{
		Text: fmt.Sprintf("📝 *Transcript*\n\n%s", transcript),
	})
}

func ocrCmd(ctx context.Context, msg command.Message, _ []string, reply command.ReplyFunc) error {
	src := msg.MediaSource
	if src == nil {
		src = msg.QuotedMedia
	}
	if src == nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Attach or reply to an image with `%socr`.", botPrefix())})
	}
	att, err := src.Download(ctx)
	if err != nil || len(att.Data) == 0 {
		return reply(ctx, command.Reply{Text: "Couldn't download that image."})
	}
	if att.Kind != command.MediaImage {
		return reply(ctx, command.Reply{Text: "OCR requires an image attachment or quoted image."})
	}
	if len(att.Data) > maxAskImageBytes {
		return reply(ctx, command.Reply{Text: "Image is too large (max 8 MiB)."})
	}

	res, err := ai.Default().Ask(ctx, ai.ChatRequest{
		Prompt:       "Extract all visible text from this image verbatim, preserving line breaks and structure. If there is no readable text, reply briefly saying no text was detected.",
		SystemPrompt: "You are a precise OCR engine. Return extracted text verbatim without extra commentary.",
		ImageData:    att.Data,
		ImageMIME:    att.MIMEType,
	})
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ %v", err)})
	}
	return reply(ctx, command.Reply{
		Text: fmt.Sprintf("🔍 *OCR Text* _(%s)_\n\n%s", res.Provider, res.Text),
	})
}
