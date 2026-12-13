package plugins

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/moderation"
	"github.com/SafwanGanz/Sonicos/internal/owner"
	_ "github.com/mattn/go-sqlite3"
)

func openAccessTestStore(t *testing.T) *moderation.SQLStore {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := moderation.NewSQLStore(context.Background(), db, "sqlite3")
	if err != nil {
		t.Fatalf("NewSQLStore: %v", err)
	}
	return store
}

func TestModeAndSudoCommands(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	owner.Set([]string{"15550001111"})
	owner.SetEnvSudo([]string{"15550002222"})
	store := openAccessTestStore(t)
	ctx := context.Background()

	var replies []string
	collect := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			replies = append(replies, r.Text)
		}
		return nil
	}

	// Sudo can view mode, but cannot change mode.
	sudoMsg := command.Message{
		Chat:            "15550002222@s.whatsapp.net",
		Sender:          "15550002222@s.whatsapp.net",
		ModerationStore: store,
	}
	if err := modeCmd(ctx, sudoMsg, []string{"private"}, collect); err != nil {
		t.Fatalf("modeCmd sudo: %v", err)
	}
	if owner.IsPrivate() || !strings.Contains(replies[len(replies)-1], "Only the bot owner") {
		t.Fatalf("expected sudo blocked from changing mode, mode=%s reply=%q", owner.Mode(), replies[len(replies)-1])
	}

	// Owner switches to private and persists to DB.
	ownerMsg := command.Message{
		Chat:            "15550001111@s.whatsapp.net",
		Sender:          "15550001111@s.whatsapp.net",
		ModerationStore: store,
	}
	if err := modeCmd(ctx, ownerMsg, []string{"private"}, collect); err != nil {
		t.Fatalf("modeCmd owner private: %v", err)
	}
	if !owner.IsPrivate() {
		t.Fatal("expected mode private")
	}
	if raw, ok, err := store.GetBotSetting(ctx, "bot_mode"); err != nil || !ok || raw != "private" {
		t.Fatalf("expected persisted bot_mode=private, got raw=%q ok=%v err=%v", raw, ok, err)
	}

	// Owner adds sudo via group @mention LID resolved through GroupService.
	grpOwnerMsg := command.Message{
		Chat:            "1203630001@g.us",
		Group:           true,
		Sender:          "15550001111@s.whatsapp.net",
		MentionedJIDs:   []string{"99887766@lid"},
		ModerationStore: store,
		GroupService: &stubGroupService{
			info: command.GroupInfo{
				JID: "1203630001@g.us",
				Participants: []command.GroupParticipant{
					{JID: "99887766@lid", LID: "99887766@lid", PhoneNumber: "15550003333@s.whatsapp.net"},
				},
			},
		},
	}
	if err := sudoCmd(ctx, grpOwnerMsg, []string{"add", "@99887766"}, collect); err != nil {
		t.Fatalf("sudoCmd add: %v", err)
	}
	if !owner.IsSudo("15550003333@s.whatsapp.net") {
		t.Fatal("expected 15550003333 to be added to sudo via LID resolution")
	}
	if raw, ok, err := store.GetBotSetting(ctx, "sudo_numbers"); err != nil || !ok || !strings.Contains(raw, "15550003333") {
		t.Fatalf("expected persisted sudo_numbers containing 15550003333, got raw=%q ok=%v err=%v", raw, ok, err)
	}

	// Sudo cannot remove sudo numbers.
	if err := sudoCmd(ctx, sudoMsg, []string{"del", "15550003333"}, collect); err != nil {
		t.Fatalf("sudoCmd del by sudo: %v", err)
	}
	if !owner.IsSudo("15550003333") {
		t.Fatal("sudo user must not remove dynamic sudo")
	}

	// Owner removes dynamic sudo and switches back to public.
	if err := sudoCmd(ctx, ownerMsg, []string{"del", "15550003333"}, collect); err != nil {
		t.Fatalf("sudoCmd del by owner: %v", err)
	}
	if owner.IsSudo("15550003333") {
		t.Fatal("expected 15550003333 removed from sudo")
	}
	if err := publicModeCmd(ctx, ownerMsg, nil, collect); err != nil {
		t.Fatalf("publicModeCmd: %v", err)
	}
	if owner.IsPrivate() {
		t.Fatal("expected mode public")
	}
}

func TestBotToggleCommandCurrentAndRemoteChats(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	owner.SetEnvSudo([]string{"15550002222"})
	store := openAccessTestStore(t)
	ctx := context.Background()

	var lastReply string
	collect := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			lastReply = r.Text
		}
		return nil
	}

	// Disable current DM addressed via LID with PN in ChatAlt -> canonical PN key disabled.
	dmMsg := command.Message{
		Chat:            "776655@lid",
		ChatAlt:         "15558889999@s.whatsapp.net",
		Sender:          "15550002222@s.whatsapp.net",
		Group:           false,
		ModerationStore: store,
	}
	if err := botToggleCmd(ctx, dmMsg, []string{"off"}, collect); err != nil {
		t.Fatalf("bot off current DM: %v", err)
	}
	cfg, err := store.GetGroupConfig(ctx, "15558889999@s.whatsapp.net")
	if err != nil || cfg.BotEnabled {
		t.Fatalf("expected DM disabled under canonical PN key, got cfg=%+v err=%v", cfg, err)
	}

	// Remote disable another DM by phone number and a group by JID.
	if err := botToggleCmd(ctx, dmMsg, []string{"off", "+1 555-777-6666"}, collect); err != nil {
		t.Fatalf("bot off remote DM: %v", err)
	}
	if err := botToggleCmd(ctx, dmMsg, []string{"off", "1203630099@g.us"}, collect); err != nil {
		t.Fatalf("bot off remote group: %v", err)
	}

	if err := botToggleCmd(ctx, dmMsg, []string{"list"}, collect); err != nil {
		t.Fatalf("bot list: %v", err)
	}
	for _, want := range []string{"15558889999@s.whatsapp.net", "15557776666@s.whatsapp.net", "1203630099@g.us"} {
		if !strings.Contains(lastReply, want) {
			t.Fatalf("expected !bot list to include %q, got:\n%s", want, lastReply)
		}
	}

	// Re-enable current DM.
	if err := botToggleCmd(ctx, dmMsg, []string{"on"}, collect); err != nil {
		t.Fatalf("bot on current DM: %v", err)
	}
	cfg, err = store.GetGroupConfig(ctx, "15558889999@s.whatsapp.net")
	if err != nil || !cfg.BotEnabled {
		t.Fatalf("expected DM re-enabled, got cfg=%+v err=%v", cfg, err)
	}
}

func TestRequireGroupAdminAllowsSudoWithoutWhatsAppAdmin(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	owner.SetEnvSudo([]string{"15550002222"})

	msg := command.Message{
		Chat:   "1203630001@g.us",
		Group:  true,
		Sender: "15550002222@s.whatsapp.net",
		GroupService: &stubGroupService{
			info: command.GroupInfo{
				JID:    "1203630001@g.us",
				BotJID: "15550000001@s.whatsapp.net",
				Participants: []command.GroupParticipant{
					{JID: "15550000001@s.whatsapp.net", IsAdmin: true},
					{JID: "15550002222@s.whatsapp.net", IsAdmin: false},
				},
			},
		},
	}

	_, ok, err := requireGroupAdmin(context.Background(), msg, func(context.Context, command.Reply) error {
		return nil
	}, true)
	if err != nil || !ok {
		t.Fatalf("expected sudo to pass requireGroupAdmin when bot is admin, ok=%v err=%v", ok, err)
	}
}

func TestGetJIDCommandListsSortedGroupsWithStatusAndFilter(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()

	if err := store.SetGroupConfigField(ctx, "1203630002@g.us", "bot_enabled", "0"); err != nil {
		t.Fatalf("disable group: %v", err)
	}

	reg, err := command.Default()
	if err != nil {
		t.Fatalf("command.Default: %v", err)
	}
	cmd, ok := reg.Lookup("getJID")
	if !ok {
		t.Fatal("expected getjid command registered (case-insensitive lookup)")
	}
	if cmd.Permission != string(command.PermSudo) {
		t.Fatalf("expected PermSudo on getjid, got %q", cmd.Permission)
	}

	msg := command.Message{
		Chat:            "15550002222@s.whatsapp.net",
		Sender:          "15550002222@s.whatsapp.net",
		ModerationStore: store,
		GroupService: &stubGroupService{
			joined: []command.GroupInfo{
				{
					JID:          "1203630002@g.us",
					Name:         "Zeta Squad",
					Participants: make([]command.GroupParticipant, 12),
				},
				{
					JID:          "1203630001@g.us",
					Name:         "Alpha Builders",
					Participants: make([]command.GroupParticipant, 5),
				},
			},
		},
	}

	var got string
	collect := func(_ context.Context, r command.Reply) error {
		got = r.Text
		return nil
	}

	if err := getJIDCmd(ctx, msg, nil, collect); err != nil {
		t.Fatalf("getJIDCmd: %v", err)
	}
	for _, want := range []string{
		"*JOINED GROUPS & JIDS (2)*",
		"> *This Chat:* `15550002222@s.whatsapp.net`",
		"1. *Alpha Builders* (5 members)\n   `1203630001@g.us`",
		"2. *Zeta Squad* (12 members) [OFF]\n   `1203630002@g.us`",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in !getjid output, got:\n%s", want, got)
		}
	}

	// Filter by query.
	if err := getJIDCmd(ctx, msg, []string{"alpha"}, collect); err != nil {
		t.Fatalf("getJIDCmd filter: %v", err)
	}
	if !strings.Contains(got, "1203630001@g.us") || strings.Contains(got, "1203630002@g.us") {
		t.Fatalf("expected filtered output containing only Alpha Builders, got:\n%s", got)
	}
}

func TestBotOffReplyTargetsCurrentGroupAndCanonicalPrefersPN(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()

	var lastReply string
	collect := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			lastReply = r.Text
		}
		return nil
	}

	// Plain "!bot off" sent as a reply to someone's message in a group must disable the group, not the quoted user's DM.
	grpReplyMsg := command.Message{
		Chat:            "1203630055@g.us",
		Group:           true,
		Sender:          "15550001111@s.whatsapp.net",
		QuotedSender:    "15559998888@s.whatsapp.net",
		ModerationStore: store,
	}
	if err := botToggleCmd(ctx, grpReplyMsg, []string{"off"}, collect); err != nil {
		t.Fatalf("botToggleCmd off reply: %v", err)
	}
	grpCfg, _ := store.GetGroupConfig(ctx, "1203630055@g.us")
	dmCfg, _ := store.GetGroupConfig(ctx, "15559998888@s.whatsapp.net")
	if grpCfg.BotEnabled || !dmCfg.BotEnabled {
		t.Fatalf("expected group disabled and quoted DM untouched, got grp=%+v dm=%+v", grpCfg, dmCfg)
	}

	// canonicalChatKey in DM must prefer @s.whatsapp.net over @lid even if ChatAlt is @lid.
	if got := canonicalChatKey(command.Message{
		Chat:    "15551234567@s.whatsapp.net",
		ChatAlt: "99887766@lid",
		Group:   false,
	}); got != "15551234567@s.whatsapp.net" {
		t.Fatalf("expected PN JID from canonicalChatKey, got %q (lastReply=%q)", got, lastReply)
	}
}

func TestBotPrivatePublicStatusAndList(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()

	var lastReply string
	collect := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			lastReply = r.Text
		}
		return nil
	}

	grpMsg := command.Message{
		Chat:            "1203630099@g.us",
		Group:           true,
		Sender:          "15550001111@s.whatsapp.net",
		ModerationStore: store,
		GroupService: &stubGroupService{
			joined: []command.GroupInfo{
				{JID: "1203630099@g.us", Name: "VIP Room"},
			},
		},
	}

	if err := botToggleCmd(ctx, grpMsg, []string{"private"}, collect); err != nil {
		t.Fatalf("botToggleCmd private: %v", err)
	}
	cfg, _ := store.GetGroupConfig(ctx, "1203630099@g.us")
	if !cfg.SudoOnly {
		t.Fatalf("expected SudoOnly=true after !bot private, got %+v", cfg)
	}
	if !strings.Contains(lastReply, "PRIVATE (Owner & Sudo only)") {
		t.Fatalf("unexpected !bot private reply: %q", lastReply)
	}

	if err := botToggleCmd(ctx, grpMsg, []string{"status"}, collect); err != nil {
		t.Fatalf("botToggleCmd status: %v", err)
	}
	if !strings.Contains(lastReply, "Owner & Sudo Only (Private)") {
		t.Fatalf("expected status to show private access, got:\n%s", lastReply)
	}

	if err := botToggleCmd(ctx, grpMsg, []string{"list"}, collect); err != nil {
		t.Fatalf("botToggleCmd list: %v", err)
	}
	if !strings.Contains(lastReply, "PRIVATE CHATS") || !strings.Contains(lastReply, "1203630099@g.us") {
		t.Fatalf("expected private group in !bot list, got:\n%s", lastReply)
	}

	if err := botToggleCmd(ctx, grpMsg, []string{"public"}, collect); err != nil {
		t.Fatalf("botToggleCmd public: %v", err)
	}
	cfg, _ = store.GetGroupConfig(ctx, "1203630099@g.us")
	if cfg.SudoOnly {
		t.Fatalf("expected SudoOnly=false after !bot public, got %+v", cfg)
	}

	// Remote group JID target
	if err := botToggleCmd(ctx, grpMsg, []string{"private", "1203630088@g.us"}, collect); err != nil {
		t.Fatalf("botToggleCmd remote private: %v", err)
	}
	remoteCfg, _ := store.GetGroupConfig(ctx, "1203630088@g.us")
	if !remoteCfg.SudoOnly {
		t.Fatalf("expected remote SudoOnly=true, got %+v", remoteCfg)
	}
	if err := botToggleCmd(ctx, grpMsg, []string{"public", "1203630088@g.us"}, collect); err != nil {
		t.Fatalf("botToggleCmd remote public: %v", err)
	}
	remoteCfg, _ = store.GetGroupConfig(ctx, "1203630088@g.us")
	if remoteCfg.SudoOnly {
		t.Fatalf("expected remote SudoOnly=false after public, got %+v", remoteCfg)
	}
}
