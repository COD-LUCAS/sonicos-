package privacy

import (
	"context"
	"fmt"
	"testing"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

type memSettingsStore struct {
	command.ModerationStore
	settings map[string]string
}

func (s *memSettingsStore) GetBotSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := s.settings[key]
	return v, ok, nil
}

func (s *memSettingsStore) SetBotSetting(_ context.Context, key, value string) error {
	if s.settings == nil {
		s.settings = make(map[string]string)
	}
	s.settings[key] = value
	return nil
}

func TestMessageCacheBoundsAndBotRevokeSuppression(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cache := NewMessageCache()
	cache.now = func() time.Time { return now }

	// Entry eviction by maxEntries
	for i := 0; i < maxCacheEntries+25; i++ {
		cache.Put(CachedMessage{
			ChatJID:   "chat@g.us",
			MessageID: fmt.Sprintf("m%d", i),
			Text:      "hi",
		})
	}
	if cache.Len() != maxCacheEntries {
		t.Fatalf("expected cache len capped at %d, got %d", maxCacheEntries, cache.Len())
	}
	if _, ok := cache.Pop("chat@g.us", "m0"); ok {
		t.Fatal("expected oldest entry evicted")
	}
	if _, ok := cache.Pop("chat@g.us", fmt.Sprintf("m%d", maxCacheEntries+24)); !ok {
		t.Fatal("expected newest entry present")
	}

	// Media memory byte eviction (64 MiB cap)
	c2 := NewMessageCache()
	c2.now = func() time.Time { return now }
	chunk := make([]byte, 10<<20) // 10 MiB each
	for i := 0; i < 8; i++ {
		c2.Put(CachedMessage{
			ChatJID:   "chat@g.us",
			MessageID: fmt.Sprintf("med%d", i),
			MediaKind: command.MediaImage,
			MediaData: chunk,
		})
	}
	if c2.MediaBytes() > maxCacheMediaBytes {
		t.Fatalf("expected MediaBytes <= %d, got %d", maxCacheMediaBytes, c2.MediaBytes())
	}
	if _, ok := c2.Pop("chat@g.us", "med0"); ok {
		t.Fatal("expected oldest media evicted under 64MiB cap")
	}

	// Bot revoke suppression drops cached message and ignores revoke.
	c2.Put(CachedMessage{ChatJID: "chat@g.us", MessageID: "botdel", Text: "spam"})
	c2.MarkBotRevoked("chat@g.us", "botdel")
	if !c2.IsBotRevoked("chat@g.us", "botdel") {
		t.Fatal("expected IsBotRevoked true")
	}
	if _, ok := c2.Pop("chat@g.us", "botdel"); ok {
		t.Fatal("expected MarkBotRevoked to purge entry")
	}

	// Duplicate revoke suppression
	if !c2.TryMarkRevokeHandled("chat@g.us", "rev1") {
		t.Fatal("first revoke should succeed")
	}
	if c2.TryMarkRevokeHandled("chat@g.us", "rev1") {
		t.Fatal("second duplicate revoke should be deduplicated")
	}
}

func TestManagerDefaultsAndTargetNormalization(t *testing.T) {
	m := NewManager()
	cfg := m.Config()
	if cfg.AntiDeleteTarget != "off" || cfg.AutoVVTarget != "off" || cfg.AutoStatusView || cfg.AutoStatusLike {
		t.Fatalf("all privacy toggles must default OFF, got %+v", cfg)
	}
	if got, err := NormalizeTarget("+1 (555) 123-4567", false); err != nil || got != "15551234567@s.whatsapp.net" {
		t.Fatalf("expected phone normalization, got %q err=%v", got, err)
	}
	if _, err := NormalizeTarget("chat", false); err == nil {
		t.Fatal("expected 'chat' rejected when allowChat=false")
	}
	if got, err := NormalizeTarget("chat", true); err != nil || got != "chat" {
		t.Fatalf("expected 'chat' accepted when allowChat=true, got %q err=%v", got, err)
	}
}

func TestManagerScopedChatsIsolationAndPersistence(t *testing.T) {
	ctx := context.Background()
	store := &memSettingsStore{}
	m := NewManager()

	const groupA = "1203630001@g.us"
	const groupB = "1203630002@g.us"
	const dmLID = "999888@lid"
	const dmPN = "15551230000@s.whatsapp.net"

	if err := m.EnableAutoVVChat(ctx, store, groupA); err != nil {
		t.Fatalf("EnableAutoVVChat: %v", err)
	}
	if err := m.EnableAntiDeleteChat(ctx, store, groupA, dmLID, dmPN); err != nil {
		t.Fatalf("EnableAntiDeleteChat: %v", err)
	}

	if got := m.ResolveAutoVVTarget(groupA); got != groupA {
		t.Fatalf("expected Group A auto-vv target %q, got %q", groupA, got)
	}
	if got := m.ResolveAutoVVTarget(groupB); got != "off" {
		t.Fatalf("expected Group B auto-vv isolated (off), got %q", got)
	}
	if got := m.ResolveAntiDeleteTarget(groupB); got != "off" {
		t.Fatalf("expected Group B anti-delete isolated (off), got %q", got)
	}
	// ChatAlt match resolves to active chat JID.
	if got := m.ResolveAntiDeleteTarget("15551230000@s.whatsapp.net", dmLID); got != dmPN {
		t.Fatalf("expected DMPN via ChatAlt match, got %q", got)
	}

	// Global target applies only to non-scoped chats unless overridden.
	if _, err := m.SetAutoVVTarget(ctx, store, "owner"); err != nil {
		t.Fatalf("SetAutoVVTarget owner: %v", err)
	}
	if got := m.ResolveAutoVVTarget(groupA); got != groupA {
		t.Fatalf("expected scoped Group A to stay %q over global owner, got %q", groupA, got)
	}
	if got := m.ResolveAutoVVTarget(groupB); got != "owner" {
		t.Fatalf("expected non-scoped Group B to use global owner, got %q", got)
	}

	// Reload into fresh manager preserves scoped chats.
	reloaded := NewManager()
	reloaded.LoadFromStore(ctx, store)
	if !reloaded.IsAutoVVChatEnabled(groupA) || reloaded.IsAutoVVChatEnabled(groupB) {
		t.Fatalf("reloaded AutoVV chats mismatch: %+v", reloaded.Config().AutoVVChats)
	}
	if !reloaded.IsAntiDeleteChatEnabled(groupA) || !reloaded.IsAntiDeleteChatEnabled(dmLID) {
		t.Fatalf("reloaded AntiDelete chats mismatch: %+v", reloaded.Config().AntiDeleteChats)
	}

	if removed, err := reloaded.DisableAutoVVChat(ctx, store, groupA); err != nil || !removed {
		t.Fatalf("DisableAutoVVChat: removed=%v err=%v", removed, err)
	}
	if got := reloaded.ResolveAutoVVTarget(groupA); got != "owner" {
		t.Fatalf("expected Group A after disable to fall back to global owner, got %q", got)
	}

	if err := reloaded.ClearAntiDeleteChats(ctx, store); err != nil {
		t.Fatalf("ClearAntiDeleteChats: %v", err)
	}
	if len(reloaded.Config().AntiDeleteChats) != 0 {
		t.Fatalf("expected cleared AntiDeleteChats, got %+v", reloaded.Config().AntiDeleteChats)
	}
}
