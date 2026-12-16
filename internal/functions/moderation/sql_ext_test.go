package moderation

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	_ "github.com/mattn/go-sqlite3"
)

func newExtTestStore(t *testing.T) *SQLStore {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, err := NewSQLStore(context.Background(), db, "sqlite3")
	if err != nil {
		t.Fatalf("NewSQLStore: %v", err)
	}
	return s
}

func TestSQLStoreAFKCRUD(t *testing.T) {
	ctx := context.Background()
	s := newExtTestStore(t)

	if err := s.SetAFK(ctx, "15551234567", "lunch break", 1700000000); err != nil {
		t.Fatalf("SetAFK: %v", err)
	}
	entry, ok, err := s.GetAFK(ctx, "15551234567")
	if err != nil || !ok {
		t.Fatalf("GetAFK got ok=%v err=%v", ok, err)
	}
	if entry.Reason != "lunch break" || entry.Since != 1700000000 {
		t.Fatalf("unexpected AFK entry: %+v", entry)
	}
	if cleared, err := s.ClearAFK(ctx, "15551234567"); err != nil || !cleared {
		t.Fatalf("ClearAFK got cleared=%v err=%v", cleared, err)
	}
	if _, ok, err := s.GetAFK(ctx, "15551234567"); err != nil || ok {
		t.Fatalf("expected AFK to be cleared, got ok=%v err=%v", ok, err)
	}
}

func TestSQLStoreFAQCRUDAndCacheInvalidation(t *testing.T) {
	ctx := context.Background()
	s := newExtTestStore(t)

	if err := s.AddFAQ(ctx, command.FAQTrigger{
		ID:          "f1",
		GroupJID:    "1203630001@g.us",
		TriggerType: "keyword",
		Pattern:     "rules",
		Aliases:     []string{"rule"},
		Response:    "Be kind",
		CreatedBy:   "admin",
	}); err != nil {
		t.Fatalf("AddFAQ: %v", err)
	}

	items, err := s.ListFAQ(ctx, "1203630001@g.us")
	if err != nil || len(items) != 1 || items[0].Pattern != "rules" || len(items[0].Aliases) != 1 {
		t.Fatalf("unexpected FAQ list: %+v err=%v", items, err)
	}

	if deleted, err := s.DeleteFAQ(ctx, "1203630001@g.us", "rules"); err != nil || !deleted {
		t.Fatalf("DeleteFAQ got deleted=%v err=%v", deleted, err)
	}
	items, err = s.ListFAQ(ctx, "1203630001@g.us")
	if err != nil || len(items) != 0 {
		t.Fatalf("expected empty FAQ list after delete, got %+v err=%v", items, err)
	}
}

func TestSQLStoreScheduledActionsAndNewShields(t *testing.T) {
	ctx := context.Background()
	s := newExtTestStore(t)

	now := time.Now().Unix()
	if err := s.UpsertScheduledAction(ctx, command.ScheduledAction{
		GroupJID: "1203630001@g.us",
		Action:   "mute",
		FireAt:   now - 5,
	}); err != nil {
		t.Fatalf("UpsertScheduledAction one-off: %v", err)
	}
	if err := s.UpsertScheduledAction(ctx, command.ScheduledAction{
		GroupJID:    "1203630001@g.us",
		Action:      "top_daily",
		FireAt:      now - 5,
		IntervalSec: 86400,
	}); err != nil {
		t.Fatalf("UpsertScheduledAction recurring: %v", err)
	}

	due, err := s.PopDueScheduledActions(ctx, now, 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("PopDueScheduledActions got %d err=%v", len(due), err)
	}
	// One-off is deleted; recurring is rescheduled in the future.
	rem, err := s.ListScheduledActions(ctx, "1203630001@g.us")
	if err != nil || len(rem) != 1 || rem[0].Action != "top_daily" || rem[0].FireAt <= now {
		t.Fatalf("unexpected remaining scheduled actions: %+v err=%v", rem, err)
	}

	_ = s.SetShield(ctx, "1203630001@g.us", "anti_tag", "1")
	_ = s.SetShield(ctx, "1203630001@g.us", "anti_tag_limit", "7")
	_ = s.SetShield(ctx, "1203630001@g.us", "anti_tag_mode", "kick")
	_ = s.SetShield(ctx, "1203630001@g.us", "anti_foreign", "1")
	_ = s.SetShield(ctx, "1203630001@g.us", "anti_foreign_allow", "1,91")
	_ = s.SetShield(ctx, "1203630001@g.us", "anti_demote", "1")
	_ = s.SetShield(ctx, "1203630001@g.us", "anti_promote", "1")
	_ = s.SetShield(ctx, "1203630001@g.us", "top_digest", "weekly")

	sh, err := s.GetShields(ctx, "1203630001@g.us")
	if err != nil {
		t.Fatalf("GetShields: %v", err)
	}
	if !sh.AntiTag || sh.AntiTagLimit != 7 || sh.AntiTagMode != "kick" ||
		!sh.AntiForeign || len(sh.AntiForeignAllow) != 2 ||
		!sh.AntiDemote || !sh.AntiPromote || sh.TopDigest != "weekly" {
		t.Fatalf("unexpected GroupShields: %+v", sh)
	}
}
