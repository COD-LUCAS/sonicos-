package plugins

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

func init() {
	command.Register(command.Command{
		Name:        "ig",
		Aliases:     []string{"insta", "instagram"},
		Category:    "Media",
		Description: "Download Instagram posts, carousels, reels, or stories. Usage: !ig <url>",
		Handler:     instagramHandler,
	})
	command.Register(command.Command{
		Name:        "story",
		Aliases:     []string{"stories", "igstory"},
		Category:    "Media",
		Description: "Download Instagram stories by username or URL. Usage: !story <username_or_url>",
		Handler:     storyHandler,
	})
}

func instagramHandler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: "Usage: !ig <instagram_url>"})
	}

	rawURL := strings.TrimSpace(args[0])
	if rawURL == "" {
		return reply(ctx, command.Reply{Text: "Usage: !ig <instagram_url>"})
	}

	safeURL, err := validateMediaURL(ctx, rawURL)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid URL: %v", err)})
	}
	parsed, _ := url.Parse(safeURL)
	host := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(parsed.Hostname(), "www."), "m."))
	if host != "instagram.com" {
		return reply(ctx, command.Reply{Text: "Please provide a valid Instagram URL"})
	}

	return downloadValidatedURL(ctx, message, safeURL, "", reply)
}

func storyHandler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: "Usage: !story <instagram_username_or_url>"})
	}

	targetURL, err := normalizeStoryTarget(args[0])
	if err != nil {
		return reply(ctx, command.Reply{Text: err.Error()})
	}

	safeURL, err := validateMediaURL(ctx, targetURL)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid URL: %v", err)})
	}

	return handleGalleryOrVideoFallback(ctx, message, safeURL, reply)
}
