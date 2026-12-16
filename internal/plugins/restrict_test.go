package plugins

import (
	"context"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func TestParseRestrictTypes(t *testing.T) {
	types, invalid := parseRestrictTypes([]string{"text", "video", "audio", "voice", "viewonce", "sticker"})
	if len(invalid) != 0 {
		t.Fatalf("unexpected invalid tokens: %v", invalid)
	}
	if len(types) != 6 {
		t.Fatalf("expected 6 types, got %d", len(types))
	}

	// Aliases collapse to viewonce.
	types, invalid = parseRestrictTypes([]string{"vv", "view-once"})
	if len(invalid) != 0 {
		t.Fatalf("unexpected invalid: %v", invalid)
	}
	if len(types) != 1 || types[0] != restrictViewOnce {
		t.Fatalf("expected single viewonce, got %v", types)
	}

	// Unknown option reported, valid ones kept.
	types, invalid = parseRestrictTypes([]string{"text", "bogus"})
	if len(invalid) != 1 || invalid[0] != "bogus" {
		t.Fatalf("expected bogus invalid, got %v", invalid)
	}
	if len(types) != 1 || types[0] != restrictText {
		t.Fatalf("expected text only, got %v", types)
	}
}

func TestRestrictedStoreRecordAndRestrict(t *testing.T) {
	s := newRestrictedStore()
	chat := "1203630001@g.us"
	alice := "15551234567@s.whatsapp.net"
	bob := "15557654321@s.whatsapp.net"
	base := time.Now()

	s.Record(chat, alice, restrictedEntry{MessageID: "a1", Kind: restrictText, Timestamp: base})
	s.Record(chat, alice, restrictedEntry{MessageID: "a2", Kind: restrictVideo, Timestamp: base})
	s.Record(chat, alice, restrictedEntry{MessageID: "a3", Kind: restrictVoice, Timestamp: base})
	s.Record(chat, bob, restrictedEntry{MessageID: "b1", Kind: restrictText, Timestamp: base})

	// Restrict alice text only: removes a1, keeps a2/a3.
	entries := s.Entries(chat, alice)
	matched := matchedEntries(entries, []restrictType{restrictText})
	if len(matched) != 1 || matched[0].MessageID != "a1" {
		t.Fatalf("expected a1 matched, got %+v", matched)
	}
	s.Remove(chat, alice, matched)
	remaining := s.Entries(chat, alice)
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining for alice, got %d", len(remaining))
	}

	// Restrict all types for bob: removes b1.
	all := matchedEntries(s.Entries(chat, bob), nil)
	if len(all) != 1 {
		t.Fatalf("expected 1 for bob all, got %d", len(all))
	}
	s.Remove(chat, bob, all)
	if got := len(s.Entries(chat, bob)); got != 0 {
		t.Fatalf("expected bob empty, got %d", got)
	}
}

func TestDeleteRestrictedCmdRequiresAdminAndBotAdmin(t *testing.T) {
	// Non-admin sender should be rejected before touching the store.
	msg := command.Message{
		Chat:         "1203630001@g.us",
		Sender:       "15551234567@s.whatsapp.net",
		Group:        true,
		GroupService: &stubGroupService{info: command.GroupInfo{JID: "1203630001@g.us"}},
	}
	var got command.Reply
	err := deleteRestrictedCmd(context.Background(), msg, []string{"text"}, func(_ context.Context, r command.Reply) error {
		got = r
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Text == "" {
		t.Fatal("expected a denial reply for non-admin")
	}
}

func TestDeleteRestrictedCmdAllMembers(t *testing.T) {
	s := newRestrictedStore()
	// Reset the singleton to a fresh store so the test is isolated.
	restrictedStoreInstance = s

	chat := "1203630001@g.us"
	alice := "15551234567@s.whatsapp.net"
	bob := "15557654321@s.whatsapp.net"
	base := time.Now()
	s.Record(chat, alice, restrictedEntry{MessageID: "a1", Kind: restrictText, Timestamp: base})
	s.Record(chat, bob, restrictedEntry{MessageID: "b1", Kind: restrictVideo, Timestamp: base})

	info := command.GroupInfo{
		JID:    chat,
		BotJID: "120000000000000000000@s.whatsapp.net",
		Participants: []command.GroupParticipant{
			{JID: "15559990000@s.whatsapp.net", IsAdmin: true},
			{JID: alice},
			{JID: bob},
			{JID: "120000000000000000000@s.whatsapp.net", IsAdmin: true},
		},
	}
	svc := &revokingGroupService{info: info}
	msg := command.Message{
		Chat:         chat,
		Sender:       "15559990000@s.whatsapp.net",
		Group:        true,
		GroupService: svc,
	}

	var got command.Reply
	if err := deleteRestrictedCmd(context.Background(), msg, []string{"text"}, func(_ context.Context, r command.Reply) error {
		got = r
		return nil
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// text option applies to all: a1 (text) revoked; b1 is video and should remain.
	if len(svc.revoked) != 1 || svc.revoked[0] != "a1" {
		t.Fatalf("expected a1 revoked, got %v", svc.revoked)
	}
	if !containsText(got.Text, "1") {
		t.Fatalf("expected success reply mentioning 1 deletion, got: %s", got.Text)
	}
}

type revokingGroupService struct {
	command.GroupService
	info    command.GroupInfo
	revoked []string
}

func (r *revokingGroupService) GetInfo(_ context.Context, _ string) (command.GroupInfo, error) {
	return r.info, nil
}

func (r *revokingGroupService) RevokeMessage(_ context.Context, _, sender, messageID string) error {
	r.revoked = append(r.revoked, messageID)
	return nil
}

func TestLookupSenderMatchesLID(t *testing.T) {
	s := newRestrictedStore()
	chat := "1203630001@g.us"
	s.Record(chat, "15551234567@s.whatsapp.net", restrictedEntry{MessageID: "m1", Kind: restrictText})
	// LID form should resolve to the phone JID key.
	if got := s.lookupSender(chat, "15551234567:1234@lid"); got != "15551234567@s.whatsapp.net" {
		t.Fatalf("expected LID to resolve to phone JID, got %q", got)
	}
	// Unknown target resolves to "".
	if got := s.lookupSender(chat, "9999999999@s.whatsapp.net"); got != "" {
		t.Fatalf("expected empty for unknown, got %q", got)
	}
}

func TestDeleteRestrictedCmdSingleTarget(t *testing.T) {
	restrictedStoreInstance = newRestrictedStore()
	s := restrictedStoreInstance
	chat := "1203630001@g.us"
	admin := "15559990000@s.whatsapp.net"
	alice := "15551234567@s.whatsapp.net"
	bob := "15557654321@s.whatsapp.net"
	base := time.Now()
	s.Record(chat, alice, restrictedEntry{MessageID: "a-text", Kind: restrictText, Timestamp: base})
	s.Record(chat, alice, restrictedEntry{MessageID: "a-video", Kind: restrictVideo, Timestamp: base})
	s.Record(chat, bob, restrictedEntry{MessageID: "b-text", Kind: restrictText, Timestamp: base})

	info := command.GroupInfo{JID: chat, BotJID: "120000000000000000000@s.whatsapp.net", Participants: []command.GroupParticipant{
		{JID: admin, IsAdmin: true},
		{JID: alice}, {JID: bob},
		{JID: "120000000000000000000@s.whatsapp.net", IsAdmin: true},
	}}
	svc := &revokingGroupService{info: info}
	msg := command.Message{
		Chat:          chat,
		Sender:        admin,
		Group:         true,
		GroupService:  svc,
		MentionedJIDs: []string{alice},
	}

	var got command.Reply
	if err := deleteRestrictedCmd(context.Background(), msg, []string{"text"}, func(_ context.Context, r command.Reply) error {
		got = r
		return nil
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Only alice's text revoked; alice's video and bob's text remain.
	if len(svc.revoked) != 1 || svc.revoked[0] != "a-text" {
		t.Fatalf("expected only a-text revoked, got %v", svc.revoked)
	}
	if !containsText(got.Text, "1") {
		t.Fatalf("expected 1 deletion in reply, got: %s", got.Text)
	}
	if got := len(s.Entries(chat, alice)); got != 1 {
		t.Fatalf("expected alice to have 1 remaining (video), got %d", got)
	}
}

func containsText(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
