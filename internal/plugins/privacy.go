package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/privacy"
)

func init() {
	for _, cmd := range []command.Command{
		{
			Name:        "antidelete",
			Aliases:     []string{"antidel", "antirevoke"},
			Category:    "Control",
			Description: "Recover deleted messages & media: !antidelete [off|owner|chat|here|<jid>|status]",
			Permission:  string(command.PermSudo),
			Handler:     antiDeleteCmd,
		},
		{
			Name:        "autovv",
			Aliases:     []string{"autoviewonce"},
			Category:    "Control",
			Description: "Automatically capture incoming view-once media: !autovv [off|owner|here|<jid>|status]",
			Permission:  string(command.PermSudo),
			Handler:     autoVVCmd,
		},
		{
			Name:        "vv",
			Aliases:     []string{"viewonce", "reveal"},
			Category:    "Utilities",
			Description: "Reveal a replied view-once image, video, or audio message",
			Permission:  string(command.PermSudo),
			Handler:     revealViewOnceCmd,
		},
		{
			Name:        "autostatus",
			Aliases:     []string{"statusbot", "autosv"},
			Category:    "Control",
			Description: "Auto-view and optionally react to WhatsApp statuses: !autostatus [view on|off | like on|off | emojis ...]",
			Permission:  string(command.PermSudo),
			Handler:     autoStatusCmd,
		},
	} {
		command.Register(cmd)
	}
}

func antiDeleteCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	p := botPrefix()
	mgr := privacy.Default()
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		cfg := mgr.Config()
		return reply(ctx, command.Reply{
			Text: fmt.Sprintf(
				"🗑️ *Anti-Delete:* `%s`\nCached Messages in RAM: *%d*\nTargets: `%[3]santidelete off` · `%[3]santidelete owner` · `%[3]santidelete chat` · `%[3]santidelete here` · `%[3]santidelete <jid>`",
				cfg.AntiDeleteTarget, mgr.Cache().Len(), p,
			),
		})
	}
	target := strings.TrimSpace(args[0])
	if strings.EqualFold(target, "here") {
		target = msg.Chat
	} else if !strings.EqualFold(target, "off") && !strings.EqualFold(target, "owner") && !strings.EqualFold(target, "chat") {
		if norm := NormalizeChatTarget(target); norm != "" {
			target = norm
		}
	}
	saved, err := mgr.SetAntiDeleteTarget(ctx, msg.ModerationStore, target)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ %v", err)})
	}
	if saved == "off" {
		return reply(ctx, command.Reply{Text: "🗑️ Anti-Delete turned *OFF*."})
	}
	return reply(ctx, command.Reply{Text: fmt.Sprintf("🗑️ Anti-Delete enabled -> destination: `%s`.", saved)})
}

func autoVVCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	p := botPrefix()
	mgr := privacy.Default()
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		cfg := mgr.Config()
		return reply(ctx, command.Reply{
			Text: fmt.Sprintf(
				"👁️ *Auto View-Once:* `%s`\nTargets: `%[2]sautovv off` · `%[2]sautovv owner` · `%[2]sautovv here` · `%[2]sautovv <jid>`",
				cfg.AutoVVTarget, p,
			),
		})
	}
	target := strings.TrimSpace(args[0])
	if strings.EqualFold(target, "here") {
		target = msg.Chat
	} else if !strings.EqualFold(target, "off") && !strings.EqualFold(target, "owner") {
		if norm := NormalizeChatTarget(target); norm != "" {
			target = norm
		}
	}
	saved, err := mgr.SetAutoVVTarget(ctx, msg.ModerationStore, target)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ %v", err)})
	}
	if saved == "off" {
		return reply(ctx, command.Reply{Text: "👁️ Auto View-Once turned *OFF*."})
	}
	return reply(ctx, command.Reply{Text: fmt.Sprintf("👁️ Auto View-Once enabled -> destination: `%s`.", saved)})
}

func revealViewOnceCmd(ctx context.Context, msg command.Message, _ []string, reply command.ReplyFunc) error {
	src := msg.QuotedMedia
	if src == nil && msg.IsViewOnce {
		src = msg.MediaSource
	}
	if src == nil {
		if msg.QuotedViewOnce {
			if txt := strings.TrimSpace(msg.QuotedText); txt != "" {
				return reply(ctx, command.Reply{Text: "👁️ *View-Once Revealed*\n\n" + txt})
			}
			if msg.QuotedViewOnceUnavailable {
				return reply(ctx, command.Reply{Text: "WhatsApp withheld this view-once media from the bot's linked companion session (`unavailable: view_once`) and stripped its media keys from the quote, so WhatsApp's servers never delivered the media to decrypt."})
			}
			return reply(ctx, command.Reply{Text: "This view-once quote had its media keys stripped by WhatsApp (common when replying from Desktop), and the original message wasn't seen live by the bot while online."})
		}
		if msg.IsViewOnce {
			return reply(ctx, command.Reply{Text: "This view-once message had its media keys stripped or withheld by WhatsApp, so there is no downloadable media to reveal."})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Reply to a view-once photo, video, or audio message with `%svv`.", botPrefix())})
	}
	att, err := src.Download(ctx)
	if err != nil || len(att.Data) == 0 {
		slog.Warn("vv: view-once download failed", "chat", msg.Chat, "quoted_id", msg.QuotedMessageID, "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't download that view-once media (it may have already been opened/purged on WhatsApp servers, or its keys expired)."})
	}

	caption := "👁️ *View-Once Revealed*"
	if msg.QuotedText != "" {
		caption += "\n" + msg.QuotedText
	}
	switch att.Kind {
	case command.MediaImage:
		return reply(ctx, command.Reply{
			Image: &command.ImageReply{
				Data:     att.Data,
				MIMEType: att.MIMEType,
				Caption:  caption,
			},
		})
	case command.MediaVideo:
		return reply(ctx, command.Reply{
			Video: &command.VideoReply{
				Data:    att.Data,
				Caption: caption,
			},
		})
	case command.MediaAudio:
		return reply(ctx, command.Reply{
			Audio: &command.AudioReply{
				Data:     att.Data,
				MIMEType: att.MIMEType,
				PTT:      strings.Contains(strings.ToLower(att.MIMEType), "ogg") || strings.Contains(strings.ToLower(att.MIMEType), "opus"),
			},
		})
	default:
		return reply(ctx, command.Reply{Text: "Replied message does not contain image, video, or audio media."})
	}
}

func autoStatusCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	p := botPrefix()
	mgr := privacy.Default()
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		cfg := mgr.Config()
		return reply(ctx, command.Reply{
			Text: fmt.Sprintf(
				"👀 *Auto-Status Automation*\n"+
					"> View Statuses: *%s*\n"+
					"> Like Reactions: *%s*\n"+
					"> Emojis: %s\n\n"+
					"Usage:\n"+
					"• `%[4]sautostatus view on|off`\n"+
					"• `%[4]sautostatus like on|off`\n"+
					"• `%[4]sautostatus emojis ❤️ 🔥 👏`\n"+
					"• `%[4]sautostatus off`",
				boolLabel(cfg.AutoStatusView, "ON", "OFF"),
				boolLabel(cfg.AutoStatusLike, "ON", "OFF"),
				strings.Join(cfg.AutoStatusEmojis, " "),
				p,
			),
		})
	}

	sub := strings.ToLower(strings.TrimSpace(args[0]))
	switch sub {
	case "on", "enable":
		if err := mgr.SetAutoStatusView(ctx, msg.ModerationStore, true); err != nil {
			return reply(ctx, command.Reply{Text: "Failed to save Auto-Status view setting."})
		}
		return reply(ctx, command.Reply{Text: "👀 Auto-Status viewing turned *ON* (paced 2-6s delay)."})
	case "off", "disable":
		if err := mgr.SetAutoStatusView(ctx, msg.ModerationStore, false); err != nil {
			return reply(ctx, command.Reply{Text: "Failed to update Auto-Status setting."})
		}
		if err := mgr.SetAutoStatusLike(ctx, msg.ModerationStore, false); err != nil {
			return reply(ctx, command.Reply{Text: "Failed to update Auto-Status like setting."})
		}
		return reply(ctx, command.Reply{Text: "👀 Auto-Status view and likes turned *OFF*."})
	case "view":
		if len(args) < 2 {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sautostatus view <on|off>`", p)})
		}
		enable, ok := parseOnOff(args[1])
		if !ok {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sautostatus view <on|off>`", p)})
		}
		if err := mgr.SetAutoStatusView(ctx, msg.ModerationStore, enable); err != nil {
			return reply(ctx, command.Reply{Text: "Failed to save Auto-Status view setting."})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("👀 Auto-Status viewing turned *%s*.", boolLabel(enable, "ON", "OFF"))})
	case "like", "react":
		if len(args) < 2 {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sautostatus like <on|off>`", p)})
		}
		enable, ok := parseOnOff(args[1])
		if !ok {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sautostatus like <on|off>`", p)})
		}
		if err := mgr.SetAutoStatusLike(ctx, msg.ModerationStore, enable); err != nil {
			return reply(ctx, command.Reply{Text: "Failed to save Auto-Status like setting."})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("❤️ Auto-Status reactions turned *%s*.", boolLabel(enable, "ON", "OFF"))})
	case "emoji", "emojis":
		if len(args) < 2 {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sautostatus emojis ❤️ 🔥 👏`", p)})
		}
		emojis := privacy.ParseEmojiList(strings.Join(args[1:], " "))
		saved, err := mgr.SetAutoStatusEmojis(ctx, msg.ModerationStore, emojis)
		if err != nil {
			return reply(ctx, command.Reply{Text: "Failed to save status emojis."})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("✅ Auto-Status reaction pool: %s", strings.Join(saved, " "))})
	default:
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sautostatus <status|view on|off|like on|off|emojis ...|off>`", p)})
	}
}
