package plugins

import (
	"context"
	"fmt"
	"strings"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

func init() {
	command.Register(command.Command{
		Name:        "mp4",
		Aliases:     []string{"ytmp4", "video"},
		Category:    "Media",
		Description: "Download video as MP4 from 1000+ sites. Usage: !mp4 <url>",
		Handler:     downloadMP4Handler,
	})
	command.Register(command.Command{
		Name:        "mp3",
		Aliases:     []string{"ytmp3", "audio"},
		Category:    "Media",
		Description: "Download audio/music as MP3 from 1000+ sites. Usage: !mp3 <url>",
		Handler:     downloadMP3Handler,
	})
}

func downloadMP4Handler(ctx context.Context, _ command.Message, args []string, reply command.ReplyFunc) error {
	return directDownloadPreset(ctx, args, "video", reply)
}

func downloadMP3Handler(ctx context.Context, _ command.Message, args []string, reply command.ReplyFunc) error {
	return directDownloadPreset(ctx, args, "audio", reply)
}

func directDownloadPreset(ctx context.Context, args []string, preset string, reply command.ReplyFunc) error {
	usage := fmt.Sprintf("Usage: !%s <url>", preset)
	if preset == "video" {
		usage = "Usage: !mp4 <url>"
	} else if preset == "audio" {
		usage = "Usage: !mp3 <url>"
	}
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: usage})
	}

	rawURL := strings.TrimSpace(args[0])
	if rawURL == "" {
		return reply(ctx, command.Reply{Text: usage})
	}

	safeURL, err := validateMediaURL(ctx, rawURL)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid URL: %v", err)})
	}

	opt, _ := presetToOption(preset)
	mf, err := downloadOption(ctx, safeURL, opt)
	if err != nil {
		return replyDownloadError(ctx, safeURL, err, reply)
	}
	defer mf.Close()

	title := hostFallbackTitle(safeURL)
	caption := fmt.Sprintf("%s\n📥 %s via Sonicos", title, opt.Label)
	return sendMediaReply(ctx, mf, opt.Kind, title, caption, reply)
}
