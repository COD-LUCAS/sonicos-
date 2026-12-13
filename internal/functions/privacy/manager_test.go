package privacy

import (
	"fmt"
	"testing"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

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
