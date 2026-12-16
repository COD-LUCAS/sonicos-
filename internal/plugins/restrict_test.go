package plugins

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func TestParseRestrictTypes(t *testing.T) {
	tests := []struct {
		name        string
		input       []string
		wantTypes   []restrictType
		wantInvalid []string
	}{
		{
			name:      "all supported",
			input:     []string{"text,video,audio", "sticker,document,image"},
			wantTypes: allRestrictTypes,
		},
		{
			name:      "deduplicates and ignores empty values",
			input:     []string{" Text,,video,text, "},
			wantTypes: []restrictType{restrictText, restrictVideo},
		},
		{
			name:        "reports unknown types",
			input:       []string{"text,voice,bogus"},
			wantTypes:   []restrictType{restrictText},
			wantInvalid: []string{"voice", "bogus"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotTypes, gotInvalid := parseRestrictTypes(tt.input)
			if !reflect.DeepEqual(gotTypes, tt.wantTypes) {
				t.Fatalf("parseRestrictTypes() types = %v, want %v", gotTypes, tt.wantTypes)
			}
			if !reflect.DeepEqual(gotInvalid, tt.wantInvalid) {
				t.Fatalf("parseRestrictTypes() invalid = %v, want %v", gotInvalid, tt.wantInvalid)
			}
		})
	}
}

type restrictTestStore struct {
	command.ModerationStore
	sets map[string][]string
}

func (s *restrictTestStore) SetGroupMessageRestrictions(_ context.Context, groupJID string, userJIDs, messageTypes []string) error {
	if s.sets == nil {
		s.sets = make(map[string][]string)
	}
	for _, userJID := range userJIDs {
		s.sets[groupJID+"|"+userJID] = append([]string(nil), messageTypes...)
	}
	return nil
}

type restrictTestGroupService struct {
	command.GroupService
	info command.GroupInfo
}

func (s *restrictTestGroupService) GetInfo(_ context.Context, _ string) (command.GroupInfo, error) {
	return s.info, nil
}

func restrictTestGroupInfo() command.GroupInfo {
	return command.GroupInfo{
		JID:    "1203630001@g.us",
		BotJID: "19990000000@s.whatsapp.net",
		BotLID: "bot-lid@lid",
		Participants: []command.GroupParticipant{
			{JID: "15559990000@s.whatsapp.net", IsAdmin: true},
			{JID: "15551234567@s.whatsapp.net", LID: "alice-lid@lid", PhoneNumber: "15551234567@s.whatsapp.net"},
			{JID: "19990000000@s.whatsapp.net", LID: "bot-lid@lid", IsAdmin: true},
		},
	}
}

func TestDeleteRestrictedCmdSetsMentionedMemberTypes(t *testing.T) {
	store := &restrictTestStore{}
	msg := command.Message{
		Chat:            "1203630001@g.us",
		Sender:          "15559990000@s.whatsapp.net",
		Group:           true,
		MentionedJIDs:   []string{"alice-lid@lid"},
		GroupService:    &restrictTestGroupService{info: restrictTestGroupInfo()},
		ModerationStore: store,
	}
	var response command.Reply
	if err := deleteRestrictedCmd(context.Background(), msg, []string{"text,video", "@Alice"}, func(_ context.Context, got command.Reply) error {
		response = got
		return nil
	}); err != nil {
		t.Fatalf("deleteRestrictedCmd: %v", err)
	}
	for _, alias := range []string{"15551234567@s.whatsapp.net", "alice-lid@lid"} {
		if got := store.sets[msg.Chat+"|"+alias]; !reflect.DeepEqual(got, []string{"text", "video"}) {
			t.Errorf("restriction for %s = %v", alias, got)
		}
	}
	if !strings.Contains(response.Text, "text, video") || !reflect.DeepEqual(response.Mentions, []string{"15551234567@s.whatsapp.net"}) {
		t.Fatalf("unexpected success reply: %+v", response)
	}
}

func TestDeleteRestrictedCmdSetsQuotedMemberTypes(t *testing.T) {
	store := &restrictTestStore{}
	msg := command.Message{
		Chat:            "1203630001@g.us",
		Sender:          "15559990000@s.whatsapp.net",
		Group:           true,
		QuotedMessageID: "quoted-message",
		QuotedSender:    "alice-lid@lid",
		GroupService:    &restrictTestGroupService{info: restrictTestGroupInfo()},
		ModerationStore: store,
	}
	if err := deleteRestrictedCmd(context.Background(), msg, []string{"image,document,sticker"}, func(context.Context, command.Reply) error {
		return nil
	}); err != nil {
		t.Fatalf("deleteRestrictedCmd: %v", err)
	}
	want := []string{"image", "document", "sticker"}
	for _, alias := range []string{"15551234567@s.whatsapp.net", "alice-lid@lid"} {
		if got := store.sets[msg.Chat+"|"+alias]; !reflect.DeepEqual(got, want) {
			t.Errorf("restriction for %s = %v, want %v", alias, got, want)
		}
	}
}

func TestDeleteRestrictedCmdRequiresGroupAdmins(t *testing.T) {
	tests := []struct {
		name        string
		group       bool
		issuerAdmin bool
		botAdmin    bool
		wantText    string
	}{
		{name: "not a group", group: false, issuerAdmin: true, botAdmin: true, wantText: "only be used in a group"},
		{name: "issuer not admin", group: true, issuerAdmin: false, botAdmin: true, wantText: "Only current group admins"},
		{name: "bot not admin", group: true, issuerAdmin: true, botAdmin: false, wantText: "I need to be a group admin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := restrictTestGroupInfo()
			info.Participants[0].IsAdmin = tt.issuerAdmin
			info.Participants[2].IsAdmin = tt.botAdmin
			store := &restrictTestStore{}
			msg := command.Message{
				Chat:            info.JID,
				Sender:          info.Participants[0].JID,
				Group:           tt.group,
				MentionedJIDs:   []string{"alice-lid@lid"},
				GroupService:    &restrictTestGroupService{info: info},
				ModerationStore: store,
			}
			var response command.Reply
			err := deleteRestrictedCmd(context.Background(), msg, []string{"text"}, func(_ context.Context, got command.Reply) error {
				response = got
				return nil
			})
			if err != nil {
				t.Fatalf("deleteRestrictedCmd: %v", err)
			}
			if !strings.Contains(response.Text, tt.wantText) {
				t.Fatalf("response %q does not contain %q", response.Text, tt.wantText)
			}
			if len(store.sets) != 0 {
				t.Fatalf("restriction was saved despite denied request: %v", store.sets)
			}
		})
	}
}

func TestDeleteRestrictedCmdDoesNotTrustMatchingJIDUserAcrossServers(t *testing.T) {
	info := restrictTestGroupInfo()
	msg := command.Message{
		Chat:            info.JID,
		Sender:          "15559990000@lid",
		Group:           true,
		MentionedJIDs:   []string{"alice-lid@lid"},
		GroupService:    &restrictTestGroupService{info: info},
		ModerationStore: &restrictTestStore{},
	}
	var response command.Reply
	if err := deleteRestrictedCmd(context.Background(), msg, []string{"text"}, func(_ context.Context, got command.Reply) error {
		response = got
		return nil
	}); err != nil {
		t.Fatalf("deleteRestrictedCmd: %v", err)
	}
	if !strings.Contains(response.Text, "Only current group admins") {
		t.Fatalf("expected unverified sender JID to be denied, got %q", response.Text)
	}
}

func TestDeleteRestrictedCmdRejectsInvalidTargetsAndTypes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		msg  command.Message
		want string
	}{
		{
			name: "missing types",
			msg:  command.Message{MentionedJIDs: []string{"alice-lid@lid"}},
			want: "Usage:",
		},
		{
			name: "missing target",
			args: []string{"text"},
			want: "Mention one valid group member",
		},
		{
			name: "invalid mention metadata",
			args: []string{"text", "@Alice"},
			msg:  command.Message{MentionedJIDs: []string{"unverified@lid"}},
			want: "Mention one valid group member",
		},
		{
			name: "cannot target command issuer",
			args: []string{"text"},
			msg:  command.Message{MentionedJIDs: []string{"15559990000@s.whatsapp.net"}},
			want: "cannot restrict yourself",
		},
		{
			name: "cannot target bot",
			args: []string{"text"},
			msg:  command.Message{MentionedJIDs: []string{"bot-lid@lid"}},
			want: "cannot restrict yourself",
		},
		{
			name: "invalid type",
			args: []string{"voice"},
			msg:  command.Message{MentionedJIDs: []string{"alice-lid@lid"}},
			want: "Unknown message type",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := restrictTestGroupInfo()
			store := &restrictTestStore{}
			msg := tt.msg
			msg.Chat = info.JID
			msg.Sender = info.Participants[0].JID
			msg.Group = true
			msg.GroupService = &restrictTestGroupService{info: info}
			msg.ModerationStore = store
			var response command.Reply
			if err := deleteRestrictedCmd(context.Background(), msg, tt.args, func(_ context.Context, got command.Reply) error {
				response = got
				return nil
			}); err != nil {
				t.Fatalf("deleteRestrictedCmd: %v", err)
			}
			if !strings.Contains(response.Text, tt.want) {
				t.Fatalf("response %q does not contain %q", response.Text, tt.want)
			}
			if len(store.sets) != 0 {
				t.Fatalf("unexpected saved restrictions: %v", store.sets)
			}
		})
	}
}

func TestRestrictUsageUsesConfiguredPrefix(t *testing.T) {
	previous := command.CurrentPrefix()
	command.SetCurrentPrefix("#")
	t.Cleanup(func() { command.SetCurrentPrefix(previous) })
	if got := restrictUsageHelp(); !strings.Contains(got, "#restrict") || strings.Contains(got, "!restrict") {
		t.Fatalf("usage does not use configured prefix: %q", got)
	}
}

func TestUnrestrictCmdClearsMentionedTargetWithoutBotAdmin(t *testing.T) {
	info := restrictTestGroupInfo()
	info.Participants[2].IsAdmin = false
	store := &restrictTestStore{sets: map[string][]string{
		info.JID + "|15551234567@s.whatsapp.net": {"text", "video"},
		info.JID + "|alice-lid@lid":              {"text", "video"},
	}}
	msg := command.Message{
		Chat:            info.JID,
		Sender:          info.Participants[0].JID,
		Group:           true,
		MentionedJIDs:   []string{"alice-lid@lid"},
		GroupService:    &restrictTestGroupService{info: info},
		ModerationStore: store,
	}
	var response command.Reply
	if err := unrestrictCmd(context.Background(), msg, []string{"@Alice"}, func(_ context.Context, got command.Reply) error {
		response = got
		return nil
	}); err != nil {
		t.Fatalf("unrestrictCmd: %v", err)
	}
	for _, alias := range []string{"15551234567@s.whatsapp.net", "alice-lid@lid"} {
		if got := store.sets[info.JID+"|"+alias]; len(got) != 0 {
			t.Errorf("restrictions for %s remain: %v", alias, got)
		}
	}
	if !strings.Contains(response.Text, "Cleared message restrictions") {
		t.Fatalf("unexpected response: %q", response.Text)
	}
}

func TestUnrestrictCmdClearsQuotedTarget(t *testing.T) {
	info := restrictTestGroupInfo()
	store := &restrictTestStore{sets: map[string][]string{
		info.JID + "|15551234567@s.whatsapp.net": {"image", "document", "sticker"},
		info.JID + "|alice-lid@lid":              {"image", "document", "sticker"},
	}}
	msg := command.Message{
		Chat:            info.JID,
		Sender:          info.Participants[0].JID,
		Group:           true,
		QuotedMessageID: "quoted-message",
		QuotedSender:    "alice-lid@lid",
		GroupService:    &restrictTestGroupService{info: info},
		ModerationStore: store,
	}
	if err := unrestrictCmd(context.Background(), msg, nil, func(context.Context, command.Reply) error {
		return nil
	}); err != nil {
		t.Fatalf("unrestrictCmd: %v", err)
	}
	for _, alias := range []string{"15551234567@s.whatsapp.net", "alice-lid@lid"} {
		if got := store.sets[info.JID+"|"+alias]; len(got) != 0 {
			t.Errorf("restrictions for %s remain: %v", alias, got)
		}
	}
}

func TestUnrestrictCmdRejectsNonAdminAndMissingTarget(t *testing.T) {
	tests := []struct {
		name        string
		issuerAdmin bool
		target      command.Message
		want        string
	}{
		{name: "non-admin", issuerAdmin: false, target: command.Message{MentionedJIDs: []string{"alice-lid@lid"}}, want: "Only current group admins"},
		{name: "missing target", issuerAdmin: true, want: "Mention one valid group member"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := restrictTestGroupInfo()
			info.Participants[0].IsAdmin = tt.issuerAdmin
			store := &restrictTestStore{sets: map[string][]string{
				info.JID + "|15551234567@s.whatsapp.net": {"text"},
			}}
			msg := tt.target
			msg.Chat = info.JID
			msg.Sender = info.Participants[0].JID
			msg.Group = true
			msg.GroupService = &restrictTestGroupService{info: info}
			msg.ModerationStore = store
			var response command.Reply
			if err := unrestrictCmd(context.Background(), msg, nil, func(_ context.Context, got command.Reply) error {
				response = got
				return nil
			}); err != nil {
				t.Fatalf("unrestrictCmd: %v", err)
			}
			if !strings.Contains(response.Text, tt.want) {
				t.Fatalf("response %q does not contain %q", response.Text, tt.want)
			}
			if len(store.sets[info.JID+"|15551234567@s.whatsapp.net"]) == 0 && tt.issuerAdmin {
				t.Fatal("restriction was unexpectedly cleared without a valid target")
			}
		})
	}
}

func TestUnrestrictUsageUsesConfiguredPrefix(t *testing.T) {
	previous := command.CurrentPrefix()
	command.SetCurrentPrefix("#")
	t.Cleanup(func() { command.SetCurrentPrefix(previous) })
	if got := unrestrictUsageHelp(); !strings.Contains(got, "#unrestrict") || strings.Contains(got, "!unrestrict") {
		t.Fatalf("usage does not use configured prefix: %q", got)
	}
}
