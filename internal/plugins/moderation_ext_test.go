package plugins

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/owner"
)

type memIdemp struct{}

func (memIdemp) Begin(context.Context, string) (string, bool, error) { return "tok", true, nil }
func (memIdemp) Complete(context.Context, string, string) error      { return nil }
func (memIdemp) Release(context.Context, string, string) error       { return nil }
func (memIdemp) Close() error                                        { return nil }

type fakeModGroupService struct {
	command.GroupService
	info    command.GroupInfo
	revoked []string
	kicked  []string
}

func (f *fakeModGroupService) GetInfo(_ context.Context, _ string) (command.GroupInfo, error) {
	return f.info, nil
}

func (f *fakeModGroupService) RevokeMessage(_ context.Context, _ string, _ string, messageID string) error {
	f.revoked = append(f.revoked, messageID)
	return nil
}

func (f *fakeModGroupService) UpdateParticipants(_ context.Context, _ string, targets []string, action command.ParticipantAction) error {
	if action == command.ParticipantRemove {
		f.kicked = append(f.kicked, targets...)
	}
	return nil
}

type stubInactiveStore struct {
	command.ModerationStore
	rows []command.ActivityEntry
}

func (s *stubInactiveStore) GetInactiveActivity(_ context.Context, _ string, _ int64, _ int) ([]command.ActivityEntry, error) {
	return s.rows, nil
}

func TestShouldBlockLinkAndFindBlockedWord(t *testing.T) {
	shields := command.GroupShields{
		AntiLink:      true,
		AntiLinkAllow: []string{"youtube.com", "github.com"},
	}
	if blocked, _ := shouldBlockLink("Check https://gist.github.com/test", shields); blocked {
		t.Fatal("expected subdomain of github.com to be allowed")
	}
	if blocked, host := shouldBlockLink("Join https://evil-phish.example/free", shields); !blocked || host != "evil-phish.example" {
		t.Fatalf("expected unlisted link blocked, got blocked=%v host=%q", blocked, host)
	}

	blockOnly := command.GroupShields{
		AntiLink:      true,
		AntiLinkAllow: []string{"safe.bad.org"},
		AntiLinkBlock: []string{"bad.org"},
	}
	if blocked, _ := shouldBlockLink("See https://safe.bad.org/docs and https://other.net", blockOnly); blocked {
		t.Fatal("expected allowlist and unlisted domain pass when AntiLinkBlock is specific")
	}
	if blocked, _ := shouldBlockLink("Visit bad.org/promo", blockOnly); !blocked {
		t.Fatal("expected bare domain in AntiLinkBlock to be blocked")
	}

	wordShields := command.GroupShields{
		AntiWord:     true,
		AntiWordList: []string{"ass", "bad phrase"},
	}
	if _, ok := findBlockedWord("Welcome to math class today", wordShields); ok {
		t.Fatal("word boundary check should not match 'class' for 'ass'")
	}
	if w, ok := findBlockedWord("No bad phrase! please", wordShields); !ok || w != "bad phrase" {
		t.Fatalf("expected multi-word phrase match, got %q %v", w, ok)
	}
}

func TestExtendedShieldEnforcementModesAndWarnLimit(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()

	owner.Set([]string{"15550009999"})
	owner.SetMode("public")

	grp := &fakeModGroupService{
		info: command.GroupInfo{
			JID:    "1203630001@g.us",
			BotJID: "15550000001@s.whatsapp.net",
			Participants: []command.GroupParticipant{
				{JID: "15550000001@s.whatsapp.net", IsAdmin: true},
				{JID: "15550008888@s.whatsapp.net", IsAdmin: true},
				{JID: "15550007777@s.whatsapp.net"},
			},
		},
	}

	var replies []string
	replyFn := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			replies = append(replies, r.Text)
		}
		return nil
	}
	adminMsg := command.Message{
		Chat:            grp.info.JID,
		Sender:          "15550008888@s.whatsapp.net",
		Group:           true,
		GroupService:    grp,
		ModerationStore: store,
	}

	_ = warnLimitCmd(ctx, adminMsg, []string{"2"}, replyFn)
	_ = antiLinkCmd(ctx, adminMsg, []string{"on"}, replyFn)
	_ = antiLinkCmd(ctx, adminMsg, []string{"mode", "delete"}, replyFn)
	_ = antiLinkCmd(ctx, adminMsg, []string{"allow", "youtube.com"}, replyFn)
	_ = antiWordCmd(ctx, adminMsg, []string{"add", "spoiler"}, replyFn)
	_ = antiStatusCmd(ctx, adminMsg, []string{"on"}, replyFn)

	memberBase := command.Message{
		Chat:            grp.info.JID,
		Sender:          "15550007777@s.whatsapp.net",
		Group:           true,
		GroupService:    grp,
		ModerationStore: store,
	}

	// Allowed domain does not revoke.
	mOK := memberBase
	mOK.ID = "m1"
	mOK.Text = "Watch https://youtube.com/watch?v=123"
	_ = watchBannedStickers(ctx, mOK, replyFn)
	if len(grp.revoked) != 0 {
		t.Fatalf("expected allowed link not revoked, got %v", grp.revoked)
	}

	// Unlisted link in delete mode revokes without adding a strike.
	mLink := memberBase
	mLink.ID = "m2"
	mLink.Text = "Visit https://spam.example.com"
	_ = watchBannedStickers(ctx, mLink, replyFn)
	if len(grp.revoked) != 1 || grp.revoked[0] != "m2" {
		t.Fatalf("expected link revoked, got %v", grp.revoked)
	}
	if strikes, _ := store.GetStrikes(ctx, grp.info.JID, "15550007777"); strikes != 0 {
		t.Fatalf("expected 0 strikes in delete mode, got %d", strikes)
	}

	// Status mention in default delete mode revokes.
	mStatus := memberBase
	mStatus.ID = "m3"
	mStatus.IsGroupStatus = true
	_ = watchBannedStickers(ctx, mStatus, replyFn)
	if len(grp.revoked) != 2 || grp.revoked[1] != "m3" {
		t.Fatalf("expected group status revoked, got %v", grp.revoked)
	}

	// Blocked word twice hits warnlimit=2 and kicks.
	mWord1 := memberBase
	mWord1.ID = "m4"
	mWord1.Text = "Here is a spoiler!"
	_ = watchBannedStickers(ctx, mWord1, replyFn)
	mWord2 := memberBase
	mWord2.ID = "m5"
	mWord2.Text = "Another spoiler!"
	_ = watchBannedStickers(ctx, mWord2, replyFn)
	if len(grp.kicked) != 1 || grp.kicked[0] != memberBase.Sender {
		t.Fatalf("expected member kicked at warnlimit=2, got %v", grp.kicked)
	}
}

func TestToggleCommandAndInactiveMembers(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()
	owner.Set([]string{"15550009999"})
	owner.SetMode("public")

	grp := &fakeModGroupService{
		info: command.GroupInfo{
			JID:    "1203630002@g.us",
			BotJID: "15550000001@s.whatsapp.net",
			Participants: []command.GroupParticipant{
				{JID: "15550000001@s.whatsapp.net", IsAdmin: true},
				{JID: "15550008888@s.whatsapp.net", IsAdmin: true},
				{JID: "15550007777@s.whatsapp.net"},
			},
		},
	}

	var replies []string
	replyFn := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			replies = append(replies, r.Text)
		}
		return nil
	}
	adminMsg := command.Message{
		Chat:            grp.info.JID,
		Sender:          "15550008888@s.whatsapp.net",
		Group:           true,
		GroupService:    grp,
		ModerationStore: store,
	}

	if err := toggleCommandCmd(ctx, adminMsg, []string{"ping", "off"}, replyFn); err != nil {
		t.Fatalf("toggleCommandCmd off: %v", err)
	}
	cfg, err := store.GetGroupConfig(ctx, grp.info.JID)
	if err != nil || len(cfg.DisabledCommands) != 1 || cfg.DisabledCommands[0] != "ping" {
		t.Fatalf("expected disabled_commands=[ping], got %+v err=%v", cfg.DisabledCommands, err)
	}

	// Verify command.NewProcessor blocks !ping in this group.
	reg, err := command.Default()
	if err != nil {
		t.Fatalf("command.Default: %v", err)
	}
	proc, err := command.NewProcessor(reg, memIdemp{}, "!", 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	replies = nil
	if err := proc.Handle(ctx, command.Message{
		ID:              "msg-disabled-ping",
		Chat:            grp.info.JID,
		Sender:          "15550007777@s.whatsapp.net",
		Text:            "!ping",
		Group:           true,
		ModerationStore: store,
	}, replyFn); err != nil || len(replies) == 0 || !strings.Contains(replies[0], "disabled") {
		t.Fatalf("expected processor to block disabled !ping, err=%v replies=%v", err, replies)
	}

	// Verify !inactive filters out admins and kicks only stale non-admin members.
	inStore := &stubInactiveStore{
		ModerationStore: store,
		rows: []command.ActivityEntry{
			{UserJID: "15550008888@s.whatsapp.net", LastSeen: time.Now().Add(-40 * 24 * time.Hour).Unix(), Messages: 3}, // admin: must skip
			{UserJID: "15550007777@s.whatsapp.net", LastSeen: time.Now().Add(-40 * 24 * time.Hour).Unix(), Messages: 1}, // non-admin stale
		},
	}
	adminMsg.ModerationStore = inStore
	replies = nil
	if err := inactiveMembersCmd(ctx, adminMsg, []string{"30d", "kick"}, replyFn); err != nil {
		t.Fatalf("inactiveMembersCmd kick: %v", err)
	}
	if len(grp.kicked) != 1 || grp.kicked[0] != "15550007777@s.whatsapp.net" {
		t.Fatalf("expected only non-admin stale member kicked, got %v (replies=%v)", grp.kicked, replies)
	}
}
