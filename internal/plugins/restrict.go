package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

// restrictType identifies the media category that !restrict can target.
type restrictType string

const (
	restrictText     restrictType = "text"
	restrictVideo    restrictType = "video"
	restrictAudio    restrictType = "audio"
	restrictVoice    restrictType = "voice"
	restrictViewOnce restrictType = "viewonce"
	restrictSticker  restrictType = "sticker"
)

// AllRestrictTypes lists every restrictable category in canonical order.
var AllRestrictTypes = []restrictType{
	restrictText,
	restrictVideo,
	restrictAudio,
	restrictVoice,
	restrictViewOnce,
	restrictSticker,
}

var restrictTypeAliases = map[string]restrictType{
	"text":      restrictText,
	"video":     restrictVideo,
	"audio":     restrictAudio,
	"voice":     restrictVoice,
	"viewonce":  restrictViewOnce,
	"view-once": restrictViewOnce,
	"view_once": restrictViewOnce,
	"vv":        restrictViewOnce,
	"sticker":   restrictSticker,
	"stickers":  restrictSticker,
}

// parseRestrictTypes splits raw tokens into a deduplicated category list and
// returns any tokens that were not recognized options.
func parseRestrictTypes(raw []string) ([]restrictType, []string) {
	seen := make(map[restrictType]struct{})
	var out []restrictType
	var invalid []string
	for _, tok := range raw {
		key := strings.ToLower(strings.TrimSpace(tok))
		if key == "" {
			continue
		}
		t, ok := restrictTypeAliases[key]
		if !ok {
			invalid = append(invalid, tok)
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out, invalid
}

// restrictedEntry is one recorded message eligible for revocation.
type restrictedEntry struct {
	MessageID string
	Sender    string
	Kind      restrictType
	Timestamp time.Time
}

// restrictedStore tracks observed group messages per sender so admins can revoke
// a member's messages of a specific category. It only holds what the bot has
// actually seen (live or recently synced), since WhatsApp exposes no
// "list all messages by type" API.
type restrictedStore struct {
	mu         sync.RWMutex
	byChat     map[string]map[string][]restrictedEntry // chat -> sender -> entries
	ttl        time.Duration
	perSender  int
	maxEntries int
}

func newRestrictedStore() *restrictedStore {
	return &restrictedStore{
		byChat:     make(map[string]map[string][]restrictedEntry),
		ttl:        7 * 24 * time.Hour,
		perSender:  1000,
		maxEntries: 50000,
	}
}

// Record stores an observed group message for its sender under its category.
func (s *restrictedStore) Record(chatJID, senderJID string, entry restrictedEntry) {
	if s == nil || chatJID == "" || senderJID == "" || entry.MessageID == "" {
		return
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-s.ttl)
	bySender := s.byChat[chatJID]
	if bySender == nil {
		bySender = make(map[string][]restrictedEntry)
		s.byChat[chatJID] = bySender
	}
	entries := append(bySender[senderJID], restrictedEntry{
		MessageID: entry.MessageID,
		Sender:    senderJID,
		Kind:      entry.Kind,
		Timestamp: entry.Timestamp,
	})
	kept := entries[:0]
	for _, e := range entries {
		if e.Timestamp.IsZero() || e.Timestamp.After(cutoff) {
			kept = append(kept, e)
		}
	}
	if len(kept) > s.perSender {
		kept = kept[len(kept)-s.perSender:]
	}
	bySender[senderJID] = kept
}

// Entries returns a snapshot of recorded entries for a sender.
func (s *restrictedStore) Entries(chatJID, senderJID string) []restrictedEntry {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	bySender := s.byChat[chatJID]
	if bySender == nil {
		return nil
	}
	entries := bySender[senderJID]
	out := make([]restrictedEntry, len(entries))
	copy(out, entries)
	return out
}

var (
	restrictedStoreMu       sync.RWMutex
	restrictedStoreInstance *restrictedStore
)

func getRestrictedStore() *restrictedStore {
	restrictedStoreMu.RLock()
	s := restrictedStoreInstance
	restrictedStoreMu.RUnlock()
	if s != nil {
		return s
	}
	restrictedStoreMu.Lock()
	defer restrictedStoreMu.Unlock()
	if restrictedStoreInstance == nil {
		restrictedStoreInstance = newRestrictedStore()
	}
	return restrictedStoreInstance
}

// revokeRecorded deletes the given recorded messages via the group service and
// returns the number successfully revoked.
func revokeRecorded(ctx context.Context, msg command.Message, entries []restrictedEntry) int {
	if msg.GroupService == nil || len(entries) == 0 {
		return 0
	}
	revoked := 0
	for _, e := range entries {
		if err := msg.GroupService.RevokeMessage(ctx, msg.Chat, e.Sender, e.MessageID); err != nil {
			slog.Warn("restrict revoke failed", "chat", msg.Chat, "sender", e.Sender, "message_id", e.MessageID, "error", err)
			continue
		}
		revoked++
	}
	return revoked
}

// RecordRestricted records an observed group message under its category so
// admins can later revoke it with !restrict. It is a no-op for empty inputs or
// unknown kinds. sender must be the group sender JID (not the bot).
func RecordRestricted(chatJID, senderJID, kind string, messageID string, ts time.Time) {
	if chatJID == "" || senderJID == "" || messageID == "" || kind == "" {
		return
	}
	if _, ok := restrictTypeAliases[kind]; !ok {
		return
	}
	getRestrictedStore().Record(chatJID, senderJID, restrictedEntry{
		MessageID: messageID,
		Kind:      restrictType(kind),
		Timestamp: ts,
	})
}

// mentionOrReplyTargets returns targets named via @mentions or a reply-to.
// Bare positional arguments are type options, never targets.
func mentionOrReplyTargets(msg command.Message) []string {
	seen := make(map[string]struct{})
	var targets []string
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		key := jidUser(t)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		targets = append(targets, t)
	}
	for _, jid := range msg.MentionedJIDs {
		add(jid)
	}
	if len(targets) == 0 && msg.QuotedSender != "" {
		add(msg.QuotedSender)
	}
	return targets
}

// lookupSender resolves a mention/reply JID (which may be a LID or alt) to the
// recorded sender key for chatJID, matching on the phone-number suffix.
func (s *restrictedStore) lookupSender(chatJID, targetJID string) string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	bySender := s.byChat[chatJID]
	if bySender == nil {
		return ""
	}
	if _, ok := bySender[targetJID]; ok {
		return targetJID
	}
	want := jidUser(targetJID)
	if want == "" {
		return ""
	}
	for sender := range bySender {
		if jidUser(sender) == want {
			return sender
		}
	}
	return ""
}

func deleteRestrictedCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	if _, ok, err := requireGroupAdmin(ctx, msg, reply, true); !ok || err != nil {
		return err
	}

	tokens, invalid := parseRestrictTypes(args)
	if len(invalid) > 0 {
		return reply(ctx, command.Reply{Text: "Unknown option(s): " + strings.Join(invalid, ", ") + ".\n" + restrictUsageHelp()})
	}
	if len(tokens) == 0 {
		return reply(ctx, command.Reply{Text: restrictUsageHelp()})
	}

	// Targets come only from @mentions or a reply-to; every other positional arg
	// was consumed as a type option above, so it must not be treated as a target.
	targets := mentionOrReplyTargets(msg)
	store := getRestrictedStore()

	if len(targets) == 0 {
		// "all members": revoke every recorded sender's matching messages.
		total := store.restrictAll(msg.Chat, tokens, func(matched []restrictedEntry) int {
			return revokeRecorded(ctx, msg, matched)
		})
		if total == 0 {
			return reply(ctx, command.Reply{Text: "No recorded messages match those options in this group."})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Deleted *%d* message(s) for *all members* (%s).", total, typeLabels(tokens))})
	}

	total := 0
	var missed []string
	for _, target := range targets {
		key := store.lookupSender(msg.Chat, target)
		if key == "" {
			missed = append(missed, target)
			continue
		}
		entries := store.Entries(msg.Chat, key)
		matched := matchedEntries(entries, tokens)
		if len(matched) == 0 {
			missed = append(missed, target)
			continue
		}
		revoked := revokeRecorded(ctx, msg, matched)
		// Remove the revoked ids from the index.
		store.Remove(msg.Chat, key, matched)
		total += revoked
	}
	if total == 0 {
		return reply(ctx, command.Reply{Text: "No recorded messages found for the selected target(s) and options."})
	}
	out := fmt.Sprintf("Deleted *%d* message(s) matching (%s).", total, typeLabels(tokens))
	if len(missed) > 0 {
		out += "\n⚠️ No recorded messages for: " + strings.Join(missed, ", ")
	}
	return reply(ctx, command.Reply{Text: out})
}

// matchedEntries returns entries whose kind is in types. An empty/nil list
// matches every kind (all types).
func matchedEntries(entries []restrictedEntry, types []restrictType) []restrictedEntry {
	var want map[restrictType]struct{}
	if len(types) == 0 {
		want = make(map[restrictType]struct{}, len(AllRestrictTypes))
		for _, t := range AllRestrictTypes {
			want[t] = struct{}{}
		}
	} else {
		want = make(map[restrictType]struct{}, len(types))
		for _, t := range types {
			want[t] = struct{}{}
		}
	}
	out := make([]restrictedEntry, 0, len(entries))
	for _, e := range entries {
		if _, ok := want[e.Kind]; ok {
			out = append(out, e)
		}
	}
	return out
}

// Remove drops the given entries from the index.
func (s *restrictedStore) Remove(chatJID, senderJID string, entries []restrictedEntry) {
	if s == nil || len(entries) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	bySender := s.byChat[chatJID]
	if bySender == nil {
		return
	}
	drop := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		drop[e.MessageID] = struct{}{}
	}
	remaining := bySender[senderJID][:0]
	for _, e := range bySender[senderJID] {
		if _, ok := drop[e.MessageID]; !ok {
			remaining = append(remaining, e)
		}
	}
	bySender[senderJID] = remaining
}

// restrictAll removes and returns the total number of matching entries across
// every recorded sender. Revocation is performed by the caller per sender so
// the correct sender JID is used.
func (s *restrictedStore) restrictAll(chatJID string, types []restrictType, revoke func([]restrictedEntry) int) int {
	s.mu.RLock()
	senders := make([]string, 0, len(s.byChat[chatJID]))
	for sender := range s.byChat[chatJID] {
		senders = append(senders, sender)
	}
	s.mu.RUnlock()
	total := 0
	for _, sender := range senders {
		entries := s.Entries(chatJID, sender)
		matched := matchedEntries(entries, types)
		if len(matched) == 0 {
			continue
		}
		total += revoke(matched)
		s.Remove(chatJID, sender, matched)
	}
	return total
}

func typeLabels(types []restrictType) string {
	if len(types) == 0 {
		return "all types"
	}
	labels := make([]string, len(types))
	for i, t := range types {
		labels[i] = string(t)
	}
	return strings.Join(labels, ", ")
}

func restrictUsageHelp() string {
	return "Usage: `!restrict <text|video|audio|voice|viewonce|sticker> [@user|reply|all]`\n" +
		"• Options: " + strings.Join([]string{"text", "video", "audio", "voice", "viewonce", "sticker"}, ", ") + "\n" +
		"• Omit the target to apply to all members; mention or reply to target one.\n" +
		"• Requires group admin + bot admin. Only messages the bot has observed are affected."
}
