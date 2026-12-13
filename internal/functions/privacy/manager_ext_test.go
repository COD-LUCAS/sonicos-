package privacy

import (
	"context"
	"database/sql"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/functions/moderation"
	_ "github.com/mattn/go-sqlite3"
)

func TestAntiEditAndAntiCallPersistence(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3: %v", err)
	}
	defer db.Close()

	store, err := moderation.NewSQLStore(ctx, db, "sqlite3")
	if err != nil {
		t.Fatalf("NewSQLStore: %v", err)
	}

	mgr := NewManager()
	if _, err := mgr.SetAntiEditTarget(ctx, store, "chat"); err != nil {
		t.Fatalf("SetAntiEditTarget: %v", err)
	}
	if err := mgr.EnableAntiEditChat(ctx, store, "1203630001@g.us"); err != nil {
		t.Fatalf("EnableAntiEditChat: %v", err)
	}
	if err := mgr.SetAntiCallEnabled(ctx, store, true); err != nil {
		t.Fatalf("SetAntiCallEnabled: %v", err)
	}
	if err := mgr.SetAntiCallMessage(ctx, store, "No calls please"); err != nil {
		t.Fatalf("SetAntiCallMessage: %v", err)
	}

	reloaded := NewManager()
	reloaded.LoadFromStore(ctx, store)
	cfg := reloaded.Config()
	if cfg.AntiEditTarget != "chat" || !reloaded.IsAntiEditChatEnabled("1203630001@g.us") {
		t.Fatalf("unexpected anti-edit config after reload: %+v", cfg)
	}
	if !cfg.AntiCallEnabled || cfg.AntiCallMessage != "No calls please" {
		t.Fatalf("unexpected anti-call config after reload: %+v", cfg)
	}
}

func TestMessageCacheUpdateTextPreservesEntryForSubsequentEdits(t *testing.T) {
	cache := NewMessageCache()
	cache.Put(CachedMessage{
		ChatJID:   "1203630001@g.us",
		MessageID: "msg-1",
		SenderJID: "15551112222@s.whatsapp.net",
		Text:      "v1",
	})

	prev, ok := cache.UpdateText("1203630001@g.us", "msg-1", "v2")
	if !ok || prev.Text != "v1" {
		t.Fatalf("first UpdateText got ok=%v prev=%q", ok, prev.Text)
	}
	prev2, ok := cache.UpdateText("1203630001@g.us", "msg-1", "v3")
	if !ok || prev2.Text != "v2" {
		t.Fatalf("second UpdateText got ok=%v prev=%q", ok, prev2.Text)
	}
	// Still cached for anti-delete!
	popped, ok := cache.Pop("1203630001@g.us", "msg-1")
	if !ok || popped.Text != "v3" {
		t.Fatalf("Pop after edits got ok=%v text=%q", ok, popped.Text)
	}
}
