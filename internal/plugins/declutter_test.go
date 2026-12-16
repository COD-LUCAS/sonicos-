package plugins

import (
	"bytes"
	"context"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

type stubDeclutterModStore struct {
	command.ModerationStore
	shields  command.GroupShields
	cfg      command.GroupConfig
	welcome  command.WelcomeSettings
	topItems []command.ActivityEntry
	totalMsg int
	totalStk int
}

func (s *stubDeclutterModStore) GetShields(_ context.Context, _ string) (command.GroupShields, error) {
	return s.shields, nil
}
func (s *stubDeclutterModStore) GetGroupConfig(_ context.Context, _ string) (command.GroupConfig, error) {
	return s.cfg, nil
}
func (s *stubDeclutterModStore) GetWelcomeSettings(_ context.Context, _ string) (command.WelcomeSettings, error) {
	return s.welcome, nil
}
func (s *stubDeclutterModStore) GetWelcomeBackground(_ context.Context, _ string) ([]byte, string, error) {
	return nil, "", nil
}
func (s *stubDeclutterModStore) GetTopActivity(_ context.Context, _ string, _ int) ([]command.ActivityEntry, int, int, error) {
	return s.topItems, s.totalMsg, s.totalStk, nil
}

func TestPingAndStatusCommandsShareUnifiedCleanStyle(t *testing.T) {
	var pingReply command.Reply
	if err := ping(context.Background(), command.Message{}, nil, func(_ context.Context, r command.Reply) error {
		pingReply = r
		return nil
	}); err != nil {
		t.Fatalf("ping error: %v", err)
	}
	if !strings.Contains(pingReply.Text, "*SONICOS // LIVE STATUS*\n━━━━━━━━━━━━━━━━━━━━━") || strings.Contains(pingReply.Text, "🏓") {
		t.Fatalf("unexpected !ping reply format:\n%s", pingReply.Text)
	}

	msg := command.Message{
		Chat:   "1203630001@g.us",
		Sender: "15559990000@s.whatsapp.net",
		Group:  true,
		GroupService: &stubGroupService{
			info: command.GroupInfo{
				JID: "1203630001@g.us",
				Participants: []command.GroupParticipant{
					{JID: "15559990000@s.whatsapp.net", IsAdmin: true},
				},
			},
		},
		ModerationStore: &stubDeclutterModStore{
			shields: command.GroupShields{AntiLink: true, AntiRaid: true, AntiLoudDB: -6},
			cfg:     command.GroupConfig{WelcomeTheme: "dark"},
			welcome: command.WelcomeSettings{Enabled: true},
		},
	}

	var shieldReply command.Reply
	if err := shieldsStatusCmd(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		shieldReply = r
		return nil
	}); err != nil {
		t.Fatalf("shieldsStatusCmd error: %v", err)
	}
	if !strings.Contains(shieldReply.Text, "*GROUP SHIELDS*\n━━━━━━━━━━━━━━━━━━━━━") || strings.Contains(shieldReply.Text, "🛡️") {
		t.Fatalf("unexpected !shields format:\n%s", shieldReply.Text)
	}

	var welcomeReply command.Reply
	if err := setWelcome(context.Background(), msg, []string{"status"}, func(_ context.Context, r command.Reply) error {
		welcomeReply = r
		return nil
	}); err != nil {
		t.Fatalf("setWelcome(status) error: %v", err)
	}
	if !strings.Contains(welcomeReply.Text, "*WELCOME SETTINGS*") || strings.Contains(welcomeReply.Text, "Usage:\n•") {
		t.Fatalf("expected compact !welcome status without Usage wall, got:\n%s", welcomeReply.Text)
	}
}

func TestTopCommandCaptionAvoidsDuplicatingRankedRows(t *testing.T) {
	msg := command.Message{
		Chat:  "1203630001@g.us",
		Group: true,
		GroupService: &stubGroupService{
			info: command.GroupInfo{JID: "1203630001@g.us", Name: "Builders Hub"},
		},
		ModerationStore: &stubDeclutterModStore{
			cfg: command.GroupConfig{WelcomeTheme: "dark"},
			topItems: []command.ActivityEntry{
				{UserJID: "111@s.whatsapp.net", DisplayName: "Alice", Messages: 50, Stickers: 10},
				{UserJID: "222@s.whatsapp.net", DisplayName: "Bob", Messages: 30, Stickers: 5},
			},
			totalMsg: 80,
			totalStk: 15,
		},
	}

	var got command.Reply
	if err := groupTopCmd(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		got = r
		return nil
	}); err != nil {
		t.Fatalf("groupTopCmd error: %v", err)
	}
	if got.Image == nil || got.Image.Width != 1600 || got.Image.Height != 1200 {
		t.Fatalf("expected 1600x1200 leaderboard image, got %+v", got.Image)
	}
	if _, err := jpeg.Decode(bytes.NewReader(got.Image.Data)); err != nil {
		t.Fatalf("decoded invalid leaderboard JPEG: %v", err)
	}
	if !strings.Contains(got.Image.Caption, "*TOP CONTRIBUTORS — BUILDERS HUB*") || !strings.Contains(got.Image.Caption, "_80 messages · 15 stickers tracked_") {
		t.Fatalf("expected totals summary caption, got:\n%s", got.Image.Caption)
	}
	if strings.Contains(got.Image.Caption, "Alice") || strings.Contains(got.Image.Caption, "1.") {
		t.Fatalf("did not expect duplicate ranked rows in caption when card rendered, got:\n%s", got.Image.Caption)
	}
}
