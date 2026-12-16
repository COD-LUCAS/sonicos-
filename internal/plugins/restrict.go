package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

type restrictType string

const (
	restrictText     restrictType = "text"
	restrictVideo    restrictType = "video"
	restrictAudio    restrictType = "audio"
	restrictSticker  restrictType = "sticker"
	restrictDocument restrictType = "document"
	restrictImage    restrictType = "image"
)

var allRestrictTypes = []restrictType{
	restrictText,
	restrictVideo,
	restrictAudio,
	restrictSticker,
	restrictDocument,
	restrictImage,
}

var restrictTypeAliases = map[string]restrictType{
	"text":     restrictText,
	"video":    restrictVideo,
	"audio":    restrictAudio,
	"sticker":  restrictSticker,
	"document": restrictDocument,
	"image":    restrictImage,
}

func parseRestrictTypes(raw []string) ([]restrictType, []string) {
	seen := make(map[restrictType]struct{})
	var types []restrictType
	var invalid []string
	for _, value := range raw {
		for _, token := range strings.Split(value, ",") {
			key := strings.ToLower(strings.TrimSpace(token))
			if key == "" {
				continue
			}
			messageType, ok := restrictTypeAliases[key]
			if !ok {
				invalid = append(invalid, strings.TrimSpace(token))
				continue
			}
			if _, duplicate := seen[messageType]; duplicate {
				continue
			}
			seen[messageType] = struct{}{}
			types = append(types, messageType)
		}
	}
	return types, invalid
}

func restrictCommandTypes(args []string) ([]restrictType, []string) {
	var typeArgs []string
	for i, arg := range args {
		if strings.HasPrefix(strings.TrimSpace(arg), "@") {
			for _, trailing := range args[i+1:] {
				if !strings.HasPrefix(strings.TrimSpace(trailing), "@") {
					return nil, []string{strings.TrimSpace(trailing)}
				}
			}
			break
		}
		typeArgs = append(typeArgs, arg)
	}
	return parseRestrictTypes(typeArgs)
}

func resolveRestrictTarget(msg command.Message, info command.GroupInfo) (command.GroupParticipant, bool) {
	var targetJID string
	if len(msg.MentionedJIDs) > 0 {
		mentions := make(map[string]struct{}, len(msg.MentionedJIDs))
		for _, mention := range msg.MentionedJIDs {
			normalized := normalizeRestrictJID(mention)
			if normalized == "" {
				return command.GroupParticipant{}, false
			}
			mentions[normalized] = struct{}{}
		}
		if len(mentions) != 1 {
			return command.GroupParticipant{}, false
		}
		for mention := range mentions {
			targetJID = mention
			break
		}
	} else {
		if strings.TrimSpace(msg.QuotedMessageID) == "" || strings.TrimSpace(msg.QuotedSender) == "" {
			return command.GroupParticipant{}, false
		}
		targetJID = normalizeRestrictJID(msg.QuotedSender)
		if targetJID == "" {
			return command.GroupParticipant{}, false
		}
	}

	for _, participant := range info.Participants {
		if participantHasJID(participant, targetJID) {
			return participant, true
		}
	}
	return command.GroupParticipant{}, false
}

func normalizeRestrictJID(jid string) string {
	jid = strings.ToLower(strings.TrimSpace(jid))
	user, server, ok := strings.Cut(jid, "@")
	if !ok || user == "" || server == "" || strings.Contains(server, "@") {
		return ""
	}
	if device, _, hasDevice := strings.Cut(user, ":"); hasDevice {
		user = device
	}
	if user == "" {
		return ""
	}
	return user + "@" + server
}

func participantJIDs(participant command.GroupParticipant) []string {
	seen := make(map[string]struct{}, 3)
	var jids []string
	for _, jid := range []string{participant.JID, participant.LID, participant.PhoneNumber} {
		jid = normalizeRestrictJID(jid)
		if jid == "" {
			continue
		}
		if _, duplicate := seen[jid]; duplicate {
			continue
		}
		seen[jid] = struct{}{}
		jids = append(jids, jid)
	}
	return jids
}

func participantHasJID(participant command.GroupParticipant, jid string) bool {
	for _, candidate := range participantJIDs(participant) {
		if candidate == jid {
			return true
		}
	}
	return false
}

func isRestrictingSelfOrBot(msg command.Message, info command.GroupInfo, target command.GroupParticipant) bool {
	for _, targetJID := range participantJIDs(target) {
		for _, actorJID := range []string{msg.Sender, msg.SenderAlt, info.BotJID, info.BotLID} {
			if actor := normalizeRestrictJID(actorJID); actor != "" && actor == targetJID {
				return true
			}
		}
	}
	return false
}

func isRestrictGroupAdmin(info command.GroupInfo, jid string) bool {
	jid = normalizeRestrictJID(jid)
	if jid == "" {
		return false
	}
	for _, participant := range info.Participants {
		if participantHasJID(participant, jid) {
			return participant.IsAdmin || participant.IsSuperAdmin
		}
	}
	return false
}

func isRestrictBotAdmin(info command.GroupInfo) bool {
	return isRestrictGroupAdmin(info, info.BotJID) || isRestrictGroupAdmin(info, info.BotLID)
}

func deleteRestrictedCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	info, ok, err := requireGroup(ctx, msg, reply)
	if !ok || err != nil {
		return err
	}
	if !isRestrictGroupAdmin(info, msg.Sender) && !isRestrictGroupAdmin(info, msg.SenderAlt) {
		return reply(ctx, command.Reply{Text: "Only current group admins can use this command."})
	}
	if !isRestrictBotAdmin(info) {
		return reply(ctx, command.Reply{Text: "I need to be a group admin to delete restricted messages."})
	}
	if msg.ModerationStore == nil {
		return reply(ctx, command.Reply{Text: "Restriction storage is unavailable right now."})
	}

	types, invalid := restrictCommandTypes(args)
	if len(invalid) > 0 {
		return reply(ctx, command.Reply{
			Text: "Unknown message type(s): " + strings.Join(invalid, ", ") + ".\n" + restrictUsageHelp(),
		})
	}
	if len(types) == 0 {
		return reply(ctx, command.Reply{Text: restrictUsageHelp()})
	}

	target, ok := resolveRestrictTarget(msg, info)
	if !ok {
		return reply(ctx, command.Reply{Text: "Mention one valid group member or reply to one of their messages.\n" + restrictUsageHelp()})
	}
	if isRestrictingSelfOrBot(msg, info, target) {
		return reply(ctx, command.Reply{Text: "You cannot restrict yourself or the bot."})
	}
	userJIDs := participantJIDs(target)
	if len(userJIDs) == 0 {
		return reply(ctx, command.Reply{Text: "The selected member has no valid WhatsApp JID."})
	}

	values := make([]string, len(types))
	for i, messageType := range types {
		values[i] = string(messageType)
	}
	if err := msg.ModerationStore.SetGroupMessageRestrictions(ctx, msg.Chat, userJIDs, values); err != nil {
		slog.Error("save group message restrictions", "chat", msg.Chat, "target", userJIDs[0], "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't save the restriction. Try again."})
	}

	return reply(ctx, command.Reply{
		Text:     fmt.Sprintf("✅ Restricting *%s* messages from this member in this group.", restrictTypeLabels(types)),
		Mentions: []string{userJIDs[0]},
	})
}

func unrestrictCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	info, ok, err := requireGroup(ctx, msg, reply)
	if !ok || err != nil {
		return err
	}
	if !isRestrictGroupAdmin(info, msg.Sender) && !isRestrictGroupAdmin(info, msg.SenderAlt) {
		return reply(ctx, command.Reply{Text: "Only current group admins can use this command."})
	}
	if msg.ModerationStore == nil {
		return reply(ctx, command.Reply{Text: "Restriction storage is unavailable right now."})
	}
	for _, arg := range args {
		if !strings.HasPrefix(strings.TrimSpace(arg), "@") {
			return reply(ctx, command.Reply{Text: unrestrictUsageHelp()})
		}
	}

	target, ok := resolveRestrictTarget(msg, info)
	if !ok {
		return reply(ctx, command.Reply{Text: "Mention one valid group member or reply to one of their messages.\n" + unrestrictUsageHelp()})
	}
	userJIDs := participantJIDs(target)
	if len(userJIDs) == 0 {
		return reply(ctx, command.Reply{Text: "The selected member has no valid WhatsApp JID."})
	}
	if err := msg.ModerationStore.SetGroupMessageRestrictions(ctx, msg.Chat, userJIDs, nil); err != nil {
		slog.Error("clear group message restrictions", "chat", msg.Chat, "target", userJIDs[0], "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't clear the restriction. Try again."})
	}
	return reply(ctx, command.Reply{
		Text:     "✅ Cleared message restrictions for this member in this group.",
		Mentions: []string{userJIDs[0]},
	})
}

func restrictTypeLabels(types []restrictType) string {
	labels := make([]string, len(types))
	for i, messageType := range types {
		labels[i] = string(messageType)
	}
	return strings.Join(labels, ", ")
}

func restrictUsageHelp() string {
	prefix := command.CurrentPrefix()
	return fmt.Sprintf(
		"Usage: `%srestrict <type>[,<type>...] [@member]` or reply to a member's message.\nSupported types: %s.",
		prefix,
		restrictTypeLabels(allRestrictTypes),
	)
}

func unrestrictUsageHelp() string {
	return fmt.Sprintf(
		"Usage: `%sunrestrict [@member]` or reply to one of the member's messages.",
		command.CurrentPrefix(),
	)
}
