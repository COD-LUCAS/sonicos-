package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/owner"
)

func init() {
	command.Watch(watchAFK)
	command.WatchDM(watchAFK)

	command.Register(command.Command{
		Name:        "afk",
		Aliases:     []string{"away", "brb"},
		Category:    "Group (Members)",
		Description: "Set your AFK status: !afk [reason] | !afk off",
		Handler:     afkCmd,
	})
}

var afkNoticeCooldown struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func shouldNotifyAFK(chatJID, targetUser string) bool {
	key := chatJID + "|" + targetUser
	now := time.Now()
	afkNoticeCooldown.mu.Lock()
	defer afkNoticeCooldown.mu.Unlock()
	if afkNoticeCooldown.seen == nil {
		afkNoticeCooldown.seen = make(map[string]time.Time)
	}
	for k, exp := range afkNoticeCooldown.seen {
		if now.After(exp) {
			delete(afkNoticeCooldown.seen, k)
		}
	}
	if exp, ok := afkNoticeCooldown.seen[key]; ok && now.Before(exp) {
		return false
	}
	afkNoticeCooldown.seen[key] = now.Add(20 * time.Second)
	return true
}

func canonicalAFKUsers(ctx context.Context, msg command.Message, jids ...string) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, dup := seen[u]; dup {
			return
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	for _, j := range jids {
		add(jidUser(j))
	}
	if msg.Group && msg.GroupService != nil && len(out) > 0 {
		if info, err := msg.GroupService.GetInfo(ctx, msg.Chat); err == nil {
			for _, p := range info.Participants {
				pj := jidUser(p.JID)
				pl := jidUser(p.LID)
				pp := jidUser(p.PhoneNumber)
				for _, existing := range append([]string(nil), out...) {
					if existing == pj || (pl != "" && existing == pl) || (pp != "" && existing == pp) {
						add(pj)
						add(pl)
						add(pp)
					}
				}
			}
		}
	}
	return out
}

func afkCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	afkStore, ok := msg.ModerationStore.(command.AFKStore)
	if !ok {
		return reply(ctx, command.Reply{Text: "AFK storage is unavailable right now."})
	}
	keys := canonicalAFKUsers(ctx, msg, msg.Sender, msg.SenderAlt)
	if len(keys) == 0 {
		return reply(ctx, command.Reply{Text: "Could not identify your user ID."})
	}
	primary := keys[0]

	if len(args) > 0 && (strings.EqualFold(args[0], "off") || strings.EqualFold(args[0], "back") || strings.EqualFold(args[0], "clear")) {
		cleared := false
		for _, k := range keys {
			if ok, _ := afkStore.ClearAFK(ctx, k); ok {
				cleared = true
			}
		}
		if cleared {
			return reply(ctx, command.Reply{Text: "👋 AFK status cleared. Welcome back!"})
		}
		return reply(ctx, command.Reply{Text: "You are not currently marked AFK."})
	}

	reason := strings.TrimSpace(strings.Join(args, " "))
	if reason == "" {
		reason = "AFK"
	}
	if err := afkStore.SetAFK(ctx, primary, reason, time.Now().Unix()); err != nil {
		slog.Error("set afk", "user", primary, "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't save your AFK status."})
	}
	return reply(ctx, command.Reply{
		Text:     fmt.Sprintf("💤 @%s is now AFK: _%s_", jidUser(msg.Sender), reason),
		Mentions: []string{msg.Sender},
	})
}

func watchAFK(ctx context.Context, msg command.Message, reply command.ReplyFunc) error {
	if msg.FromMe || msg.ModerationStore == nil || owner.IsPrivate() {
		return nil
	}
	afkStore, ok := msg.ModerationStore.(command.AFKStore)
	if !ok {
		return nil
	}

	senderKeys := canonicalAFKUsers(ctx, msg, msg.Sender, msg.SenderAlt)
	for _, sk := range senderKeys {
		if entry, found, err := afkStore.GetAFK(ctx, sk); err == nil && found {
			for _, k := range senderKeys {
				_, _ = afkStore.ClearAFK(ctx, k)
			}
			elapsed := time.Since(time.Unix(entry.Since, 0))
			if elapsed < time.Second {
				elapsed = time.Second
			}
			_ = reply(ctx, command.Reply{
				Text:     fmt.Sprintf("👋 Welcome back @%s! You were AFK for *%s*.", jidUser(msg.Sender), formatDurationShort(elapsed)),
				Mentions: []string{msg.Sender},
			})
			break
		}
	}

	if !msg.Group {
		return nil
	}

	var targets []string
	seenTarget := make(map[string]struct{})
	addTarget := func(j string) {
		j = strings.TrimSpace(j)
		if j == "" || jidUser(j) == jidUser(msg.Sender) {
			return
		}
		u := jidUser(j)
		if _, dup := seenTarget[u]; dup {
			return
		}
		seenTarget[u] = struct{}{}
		targets = append(targets, j)
	}
	for _, m := range msg.MentionedJIDs {
		addTarget(m)
	}
	if msg.QuotedSender != "" {
		addTarget(msg.QuotedSender)
	}

	for _, t := range targets {
		tKeys := canonicalAFKUsers(ctx, msg, t)
		for _, tk := range tKeys {
			entry, found, err := afkStore.GetAFK(ctx, tk)
			if err != nil || !found {
				continue
			}
			if !shouldNotifyAFK(msg.Chat, entry.UserID) {
				break
			}
			elapsed := time.Since(time.Unix(entry.Since, 0))
			if elapsed < time.Second {
				elapsed = time.Second
			}
			reason := entry.Reason
			if reason == "" {
				reason = "AFK"
			}
			_ = reply(ctx, command.Reply{
				Text:     fmt.Sprintf("💤 @%s is currently AFK (%s ago)\nReason: _%s_", jidUser(t), formatDurationShort(elapsed), reason),
				Mentions: []string{t},
			})
			break
		}
	}
	return nil
}
