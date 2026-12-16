package moderation

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	_ "github.com/mattn/go-sqlite3"
)

func openTestSQLStore(t *testing.T) *SQLStore {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3 :memory:: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := NewSQLStore(context.Background(), db, "sqlite3")
	if err != nil {
		t.Fatalf("NewSQLStore: %v", err)
	}
	return store
}

func TestSQLStoreGroupConfigShieldsAndBackground(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupJID := "1203630001@g.us"

	// Default GroupConfig checks.
	defCfg, err := store.GetGroupConfig(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetGroupConfig default: %v", err)
	}
	if !defCfg.BotEnabled || !defCfg.ModerationEnabled || defCfg.WelcomeTheme != "dark" || defCfg.GoodbyeEnabled {
		t.Fatalf("unexpected default GroupConfig: %+v", defCfg)
	}

	updates := map[string]string{
		"bot_enabled":            "0",
		"mod_enabled":            "0",
		"admin_only_commands":    "1",
		"disabled_commands":      `["tts","ptv"]`,
		"welcome_theme":          "light",
		"welcome_autodelete_sec": "300",
		"goodbye_enabled":        "1",
		"goodbye_text":           "See you around, {name}!",
		"anti_raid":              "1",
	}
	for k, v := range updates {
		if err := store.SetGroupConfigField(ctx, groupJID, k, v); err != nil {
			t.Fatalf("SetGroupConfigField(%s): %v", k, err)
		}
	}

	got, err := store.GetGroupConfig(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetGroupConfig updated: %v", err)
	}
	if got.BotEnabled || got.ModerationEnabled || !got.AdminOnlyCommands {
		t.Fatalf("unexpected boolean config flags: %+v", got)
	}
	if !reflect.DeepEqual(got.DisabledCommands, []string{"tts", "ptv"}) {
		t.Fatalf("unexpected DisabledCommands: %+v", got.DisabledCommands)
	}
	if got.WelcomeTheme != "light" || got.WelcomeAutoDeleteSec != 300 || !got.GoodbyeEnabled || got.GoodbyeText != "See you around, {name}!" {
		t.Fatalf("unexpected welcome/goodbye config fields: %+v", got)
	}

	shields, err := store.GetShields(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetShields: %v", err)
	}
	if !shields.AntiRaid {
		t.Fatal("expected AntiRaid shield enabled")
	}

	// Welcome background round-trip.
	sample := []byte{0xff, 0xd8, 0xff, 0xe0, 0x01, 0x02}
	if err := store.SetWelcomeBackground(ctx, groupJID, "image/jpeg", sample); err != nil {
		t.Fatalf("SetWelcomeBackground: %v", err)
	}
	bgData, bgMime, err := store.GetWelcomeBackground(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetWelcomeBackground: %v", err)
	}
	if bgMime != "image/jpeg" || !reflect.DeepEqual(bgData, sample) {
		t.Fatalf("unexpected welcome background mime=%q len=%d", bgMime, len(bgData))
	}
	if err := store.ClearWelcomeBackground(ctx, groupJID); err != nil {
		t.Fatalf("ClearWelcomeBackground: %v", err)
	}
	cleared, _, err := store.GetWelcomeBackground(ctx, groupJID)
	if err != nil || len(cleared) != 0 {
		t.Fatalf("expected cleared welcome background, got len=%d err=%v", len(cleared), err)
	}
}

func TestSQLStoreGroupMessageRestrictionsPersistAndStayScoped(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupA := "1203630001@g.us"
	groupB := "1203630002@g.us"
	alicePN := "15551234567@s.whatsapp.net"
	aliceLID := "alice-lid@lid"
	bob := "15557654321@s.whatsapp.net"

	if err := store.SetGroupMessageRestrictions(ctx, groupA, []string{alicePN, aliceLID, alicePN}, []string{"text", "video", "text"}); err != nil {
		t.Fatalf("SetGroupMessageRestrictions: %v", err)
	}

	assertRestricted := func(group string, users []string, kind string, want bool) {
		t.Helper()
		got, err := store.IsGroupMessageRestricted(ctx, group, users, kind)
		if err != nil {
			t.Fatalf("IsGroupMessageRestricted(%s, %v, %s): %v", group, users, kind, err)
		}
		if got != want {
			t.Errorf("IsGroupMessageRestricted(%s, %v, %s) = %v, want %v", group, users, kind, got, want)
		}
	}
	assertRestricted(groupA, []string{aliceLID}, "text", true)
	assertRestricted(groupA, []string{alicePN}, "video", true)
	assertRestricted(groupA, []string{alicePN}, "image", false)
	assertRestricted(groupA, []string{bob}, "text", false)
	assertRestricted(groupB, []string{alicePN, aliceLID}, "text", false)

	if err := store.SetGroupMessageRestrictions(ctx, groupA, []string{alicePN, aliceLID}, []string{"image"}); err != nil {
		t.Fatalf("replace GroupMessageRestrictions: %v", err)
	}
	assertRestricted(groupA, []string{aliceLID}, "text", false)
	assertRestricted(groupA, []string{alicePN}, "image", true)

	restartedStore, err := NewSQLStore(ctx, store.db, "sqlite3")
	if err != nil {
		t.Fatalf("reopen SQL store: %v", err)
	}
	got, err := restartedStore.IsGroupMessageRestricted(ctx, groupA, []string{aliceLID}, "image")
	if err != nil || !got {
		t.Fatalf("restriction did not survive store restart: restricted=%v err=%v", got, err)
	}
	if err := restartedStore.SetGroupMessageRestrictions(ctx, groupA, []string{alicePN, aliceLID}, nil); err != nil {
		t.Fatalf("clear GroupMessageRestrictions: %v", err)
	}
	got, err = restartedStore.IsGroupMessageRestricted(ctx, groupA, []string{aliceLID}, "image")
	if err != nil || got {
		t.Fatalf("restriction was not cleared: restricted=%v err=%v", got, err)
	}
	if err := restartedStore.SetGroupMessageRestrictions(ctx, groupA, []string{bob}, []string{"voice"}); err == nil {
		t.Fatal("expected unsupported message type to be rejected")
	}
}

func TestSQLStoreLinkBlacklistPersistsAndStaysScoped(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupA := "1203630001@g.us"
	groupB := "1203630002@g.us"
	alicePN := "15551234567@s.whatsapp.net"
	aliceLID := "alice-lid@lid"
	bob := "15557654321@s.whatsapp.net"

	if err := store.AddLinkBlacklist(ctx, groupA, []string{aliceLID}, "auto:3-links"); err != nil {
		t.Fatalf("AddLinkBlacklist initial LID: %v", err)
	}
	if err := store.AddLinkBlacklist(ctx, groupA, []string{alicePN, aliceLID, alicePN}, "auto:3-links"); err != nil {
		t.Fatalf("AddLinkBlacklist: %v", err)
	}
	assertBlacklisted := func(group string, users []string, want bool) {
		t.Helper()
		got, err := store.IsLinkBlacklisted(ctx, group, users)
		if err != nil {
			t.Fatalf("IsLinkBlacklisted(%s, %v): %v", group, users, err)
		}
		if got != want {
			t.Errorf("IsLinkBlacklisted(%s, %v) = %v, want %v", group, users, got, want)
		}
	}
	assertBlacklisted(groupA, []string{alicePN}, true)
	assertBlacklisted(groupA, []string{aliceLID}, true)
	assertBlacklisted(groupA, []string{bob}, false)
	assertBlacklisted(groupB, []string{alicePN, aliceLID}, false)

	entries, err := store.ListLinkBlacklist(ctx, groupA)
	if err != nil || len(entries) != 1 || entries[0].UserJID != alicePN || entries[0].AddedBy != "auto:3-links" || entries[0].AddedAt == 0 {
		t.Fatalf("unexpected link blacklist entries: %+v err=%v", entries, err)
	}

	restartedStore, err := NewSQLStore(ctx, store.db, "sqlite3")
	if err != nil {
		t.Fatalf("reopen SQL store: %v", err)
	}
	assertBlacklisted = func(group string, users []string, want bool) {
		t.Helper()
		got, err := restartedStore.IsLinkBlacklisted(ctx, group, users)
		if err != nil {
			t.Fatalf("restarted IsLinkBlacklisted(%s, %v): %v", group, users, err)
		}
		if got != want {
			t.Errorf("restarted IsLinkBlacklisted(%s, %v) = %v, want %v", group, users, got, want)
		}
	}
	assertBlacklisted(groupA, []string{aliceLID}, true)

	removed, err := restartedStore.RemoveLinkBlacklist(ctx, groupA, []string{alicePN})
	if err != nil || !removed {
		t.Fatalf("RemoveLinkBlacklist got removed=%v err=%v", removed, err)
	}
	assertBlacklisted(groupA, []string{alicePN, aliceLID}, false)
	entries, err = restartedStore.ListLinkBlacklist(ctx, groupA)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected empty link blacklist after removal, got %+v err=%v", entries, err)
	}
}

func TestSQLStoreActivityAndReminders(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupJID := "1203630002@g.us"

	for i := 0; i < 3; i++ {
		if err := store.RecordActivity(ctx, groupJID, "111@s.whatsapp.net", "Alice", i == 0); err != nil {
			t.Fatalf("RecordActivity Alice: %v", err)
		}
	}
	if err := store.RecordActivity(ctx, groupJID, "222@s.whatsapp.net", "Bob", false); err != nil {
		t.Fatalf("RecordActivity Bob: %v", err)
	}

	top, totalMsgs, totalStickers, err := store.GetTopActivity(ctx, groupJID, 5)
	if err != nil {
		t.Fatalf("GetTopActivity: %v", err)
	}
	if totalMsgs != 4 || totalStickers != 1 || len(top) != 2 {
		t.Fatalf("unexpected activity summary: msgs=%d stickers=%d len=%d", totalMsgs, totalStickers, len(top))
	}
	if top[0].DisplayName != "Alice" || top[0].Messages != 3 || top[0].Stickers != 1 {
		t.Fatalf("expected Alice #1 with 3 msgs / 1 sticker, got %+v", top[0])
	}

	now := time.Now().Unix()
	oneOff := command.Reminder{
		ID:         "abc11111",
		ChatJID:    groupJID,
		CreatorJID: "111@s.whatsapp.net",
		Text:       "One-shot reminder",
		FireAt:     now - 5,
		CreatedAt:  now - 60,
	}
	recurring := command.Reminder{
		ID:          "def22222",
		ChatJID:     groupJID,
		CreatorJID:  "222@s.whatsapp.net",
		Text:        "Recurring standup",
		FireAt:      now - 1,
		IntervalSec: 3600,
		CreatedAt:   now - 60,
	}
	if err := store.AddReminder(ctx, oneOff); err != nil {
		t.Fatalf("AddReminder oneOff: %v", err)
	}
	if err := store.AddReminder(ctx, recurring); err != nil {
		t.Fatalf("AddReminder recurring: %v", err)
	}

	listed, err := store.ListReminders(ctx, groupJID)
	if err != nil || len(listed) != 2 {
		t.Fatalf("expected 2 reminders listed, got len=%d err=%v", len(listed), err)
	}

	due, err := store.PopDueReminders(ctx, now, 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("expected 2 due reminders popped, got len=%d err=%v", len(due), err)
	}

	// One-shot must be removed; recurring must be rescheduled ahead of now.
	afterPop, err := store.ListReminders(ctx, groupJID)
	if err != nil {
		t.Fatalf("ListReminders after pop: %v", err)
	}
	if len(afterPop) != 1 || afterPop[0].ID != "def22222" || afterPop[0].FireAt <= now {
		t.Fatalf("expected recurring reminder rescheduled > %d, got %+v", now, afterPop)
	}

	// Delete by ID prefix.
	deleted, err := store.DeleteReminder(ctx, groupJID, "def2")
	if err != nil || !deleted {
		t.Fatalf("DeleteReminder by prefix failed: deleted=%v err=%v", deleted, err)
	}
	remaining, err := store.ListReminders(ctx, groupJID)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 remaining reminders, got len=%d err=%v", len(remaining), err)
	}
}

func TestSQLStoreBotSettingsAndDisabledChats(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)

	if _, ok, err := store.GetBotSetting(ctx, "bot_mode"); err != nil || ok {
		t.Fatalf("expected missing setting, got ok=%v err=%v", ok, err)
	}
	if err := store.SetBotSetting(ctx, "bot_mode", "private"); err != nil {
		t.Fatalf("SetBotSetting bot_mode: %v", err)
	}
	if err := store.SetBotSetting(ctx, "sudo_numbers", `["15550001111","15550002222"]`); err != nil {
		t.Fatalf("SetBotSetting sudo_numbers: %v", err)
	}
	if val, ok, err := store.GetBotSetting(ctx, "bot_mode"); err != nil || !ok || val != "private" {
		t.Fatalf("unexpected bot_mode: val=%q ok=%v err=%v", val, ok, err)
	}
	if err := store.SetBotSetting(ctx, "bot_mode", "public"); err != nil {
		t.Fatalf("SetBotSetting overwrite: %v", err)
	}
	if val, ok, err := store.GetBotSetting(ctx, "bot_mode"); err != nil || !ok || val != "public" {
		t.Fatalf("unexpected overwritten bot_mode: val=%q ok=%v err=%v", val, ok, err)
	}

	groupJID := "1203630009@g.us"
	dmJID := "15551234567@s.whatsapp.net"
	if err := store.SetGroupConfigField(ctx, groupJID, "bot_enabled", "0"); err != nil {
		t.Fatalf("disable group: %v", err)
	}
	if err := store.SetGroupConfigField(ctx, dmJID, "bot_enabled", "0"); err != nil {
		t.Fatalf("disable dm: %v", err)
	}
	disabled, err := store.ListDisabledChats(ctx)
	if err != nil {
		t.Fatalf("ListDisabledChats: %v", err)
	}
	if !reflect.DeepEqual(disabled, []string{groupJID, dmJID}) {
		t.Fatalf("unexpected disabled chats: %v", disabled)
	}

	if err := store.SetGroupConfigField(ctx, dmJID, "bot_enabled", "1"); err != nil {
		t.Fatalf("re-enable dm: %v", err)
	}
	disabled, err = store.ListDisabledChats(ctx)
	if err != nil {
		t.Fatalf("ListDisabledChats after re-enable: %v", err)
	}
	if !reflect.DeepEqual(disabled, []string{groupJID}) {
		t.Fatalf("expected only group remaining disabled, got: %v", disabled)
	}

	if err := store.SetGroupConfigField(ctx, groupJID, "sudo_only", "1"); err != nil {
		t.Fatalf("set sudo_only: %v", err)
	}
	cfg, err := store.GetGroupConfig(ctx, groupJID)
	if err != nil || !cfg.SudoOnly {
		t.Fatalf("expected SudoOnly persisted on GroupConfig, got cfg=%+v err=%v", cfg, err)
	}
	privates, err := store.ListPrivateChats(ctx)
	if err != nil {
		t.Fatalf("ListPrivateChats: %v", err)
	}
	if !reflect.DeepEqual(privates, []string{groupJID}) {
		t.Fatalf("expected [%s] in ListPrivateChats, got %v", groupJID, privates)
	}
	if err := store.SetGroupConfigField(ctx, groupJID, "sudo_only", "0"); err != nil {
		t.Fatalf("clear sudo_only: %v", err)
	}
	privates, err = store.ListPrivateChats(ctx)
	if err != nil {
		t.Fatalf("ListPrivateChats after clear: %v", err)
	}
	if len(privates) != 0 {
		t.Fatalf("expected empty ListPrivateChats after clear, got %v", privates)
	}
}

func TestSQLStoreExtendedShieldsInactiveAndMediaReminders(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupJID := "1203630088@g.us"

	for _, kv := range [][2]string{
		{"anti_link", "1"},
		{"anti_link_mode", "delete"},
		{"anti_link_allow", "YouTube.com, github.com"},
		{"anti_word", "1"},
		{"anti_word_mode", "kick"},
		{"anti_word_preset", "1"},
		{"anti_word_list", "spamword, badword"},
		{"anti_status", "1"},
		{"anti_status_mode", "warn"},
		{"warn_limit", "5"},
		{"auto_dl", "1"},
		{"ai_chat_enabled", "1"},
	} {
		if err := store.SetShield(ctx, groupJID, kv[0], kv[1]); err != nil {
			t.Fatalf("SetShield(%s): %v", kv[0], err)
		}
	}

	sh, err := store.GetShields(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetShields: %v", err)
	}
	if !sh.AntiLink || sh.AntiLinkMode != "delete" || !reflect.DeepEqual(sh.AntiLinkAllow, []string{"youtube.com", "github.com"}) {
		t.Fatalf("unexpected antilink shield: %+v", sh)
	}
	if !sh.AntiWord || sh.AntiWordMode != "kick" || !sh.AntiWordPreset || !reflect.DeepEqual(sh.AntiWordList, []string{"spamword", "badword"}) {
		t.Fatalf("unexpected antiword shield: %+v", sh)
	}
	if !sh.AntiStatus || sh.AntiStatusMode != "warn" || sh.WarnLimit != 5 || !sh.AutoDL || !sh.AIChatEnabled {
		t.Fatalf("unexpected remaining shields: %+v", sh)
	}

	// Inactive query + persistent stage cleanup on DeleteReminder.
	if err := store.RecordActivity(ctx, groupJID, "111@s.whatsapp.net", "Alice", false); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE sonicos_group_activity SET last_seen = 100 WHERE user_jid = '111@s.whatsapp.net'`); err != nil {
		t.Fatalf("backdate activity: %v", err)
	}
	inactive, err := store.GetInactiveActivity(ctx, groupJID, 1000, 10)
	if err != nil || len(inactive) != 1 || inactive[0].UserJID != "111@s.whatsapp.net" {
		t.Fatalf("unexpected inactive entries: %+v err=%v", inactive, err)
	}

	stageKey := "remind:med123"
	if err := store.SaveStage(ctx, stageKey, command.StagedMedia{Kind: command.MediaImage, MIMEType: "image/jpeg", Data: []byte("img")}, -1); err != nil {
		t.Fatalf("SaveStage persistent: %v", err)
	}
	if err := store.AddReminder(ctx, command.Reminder{
		ID:            "med123",
		ChatJID:       groupJID,
		CreatorJID:    "111@s.whatsapp.net",
		FireAt:        time.Now().Unix() + 300,
		MediaScopeKey: stageKey,
		MediaKind:     command.MediaImage,
	}); err != nil {
		t.Fatalf("AddReminder media: %v", err)
	}
	if ok, err := store.DeleteReminder(ctx, groupJID, "med1"); err != nil || !ok {
		t.Fatalf("DeleteReminder media: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.LoadStage(ctx, stageKey); err != nil || ok {
		t.Fatalf("expected reminder stage cleaned up on delete, got ok=%v err=%v", ok, err)
	}
}
