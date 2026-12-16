package whatsapp

import (
	"context"
	"errors"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestClassifyRestrictedKind(t *testing.T) {
	tests := []struct {
		name string
		msg  *waE2E.Message
		want string
	}{
		{"conversation", &waE2E.Message{Conversation: proto.String("hi")}, "text"},
		{"extended-text", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("hi")}}, "text"},
		{"video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}}, "video"},
		{"audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}, "audio"},
		{"voice-note-is-audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true)}}, "audio"},
		{"sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, "sticker"},
		{"document", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{}}, "document"},
		{"image", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}, "image"},
		{
			"image-caption-remains-image",
			&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("caption")}},
			"image",
		},
		{
			"ephemeral-video",
			&waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}},
			}},
			"video",
		},
		{
			"view-once-image",
			&waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}},
			}},
			"image",
		},
		{
			"document-with-caption-wrapper",
			&waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{}},
			}},
			"document",
		},
		{"unsupported", &waE2E.Message{}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyRestrictedKind(tt.msg); got != tt.want {
				t.Fatalf("classifyRestrictedKind() = %q, want %q", got, tt.want)
			}
		})
	}
}

type restrictionCheckStore struct {
	command.ModerationStore
	rules map[string]bool
}

func (s *restrictionCheckStore) IsGroupMessageRestricted(_ context.Context, groupJID string, userJIDs []string, messageType string) (bool, error) {
	if s.rules["error"] {
		return false, errors.New("storage unavailable")
	}
	for _, userJID := range userJIDs {
		if s.rules[groupJID+"|"+userJID+"|"+messageType] {
			return true, nil
		}
	}
	return false, nil
}

type restrictedMessageDeletion struct {
	chat   string
	sender string
	id     string
}

type restrictionGroupService struct {
	command.GroupService
	deleted []restrictedMessageDeletion
	err     error
}

func (s *restrictionGroupService) RevokeMessage(_ context.Context, chat, sender, id string) error {
	s.deleted = append(s.deleted, restrictedMessageDeletion{chat: chat, sender: sender, id: id})
	return s.err
}

func makeRestrictionEvent(groupID, senderID, messageID string, message *waE2E.Message) *events.Message {
	evt := &events.Message{Message: message}
	evt.Info.Chat = types.NewJID(groupID, types.GroupServer)
	evt.Info.Sender = types.NewJID(senderID, types.DefaultUserServer)
	evt.Info.ID = types.MessageID(messageID)
	evt.Info.IsGroup = true
	return evt
}

func TestEnforceRestrictedMessagesByGroupSenderAndType(t *testing.T) {
	cases := []struct {
		name       string
		group      string
		sender     string
		kind       string
		restricted []string
		wantDelete bool
	}{
		{name: "text only matches text", group: "1203630001", sender: "alice", kind: "text", restricted: []string{"text"}, wantDelete: true},
		{name: "text only leaves video", group: "1203630002", sender: "alice", kind: "video", restricted: []string{"text"}},
		{name: "video only matches video", group: "1203630003", sender: "alice", kind: "video", restricted: []string{"video"}, wantDelete: true},
		{name: "video only leaves image", group: "1203630004", sender: "alice", kind: "image", restricted: []string{"video"}},
		{name: "text and video match both", group: "1203630005", sender: "alice", kind: "video", restricted: []string{"text", "video"}, wantDelete: true},
		{name: "text and video leave audio", group: "1203630006", sender: "alice", kind: "audio", restricted: []string{"text", "video"}},
		{name: "all six match text", group: "1203630011", sender: "alice", kind: "text", restricted: []string{"text", "video", "audio", "sticker", "document", "image"}, wantDelete: true},
		{name: "all six match video", group: "1203630012", sender: "alice", kind: "video", restricted: []string{"text", "video", "audio", "sticker", "document", "image"}, wantDelete: true},
		{name: "all six match audio", group: "1203630013", sender: "alice", kind: "audio", restricted: []string{"text", "video", "audio", "sticker", "document", "image"}, wantDelete: true},
		{name: "all six match document", group: "1203630007", sender: "alice", kind: "document", restricted: []string{"text", "video", "audio", "sticker", "document", "image"}, wantDelete: true},
		{name: "all six match sticker", group: "1203630008", sender: "alice", kind: "sticker", restricted: []string{"text", "video", "audio", "sticker", "document", "image"}, wantDelete: true},
		{name: "all six match image", group: "1203630014", sender: "alice", kind: "image", restricted: []string{"text", "video", "audio", "sticker", "document", "image"}, wantDelete: true},
		{name: "another sender is untouched", group: "1203630009", sender: "bob", kind: "text", restricted: []string{"text"}},
		{name: "same sender in another group is untouched", group: "1203630010", sender: "alice", kind: "text", restricted: nil},
	}

	for i, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			store := &restrictionCheckStore{rules: make(map[string]bool)}
			for _, kind := range tt.restricted {
				store.rules[tt.group+"@g.us|15551234567@s.whatsapp.net|"+kind] = true
			}
			groups := &restrictionGroupService{}
			message := &waE2E.Message{Conversation: proto.String("hello")}
			switch tt.kind {
			case "video":
				message = &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}}
			case "audio":
				message = &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}
			case "sticker":
				message = &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}
			case "document":
				message = &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{}}
			case "image":
				message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}
			}
			senderID := "15551234567"
			if tt.sender == "bob" {
				senderID = "15557654321"
			}
			evt := makeRestrictionEvent(tt.group, senderID, "restrict-test-"+string(rune('a'+i)), message)
			deleted := enforceRestrictedMessage(context.Background(), evt, store, groups, nil, nil)
			if deleted != tt.wantDelete {
				t.Fatalf("enforceRestrictedMessage() = %v, want %v", deleted, tt.wantDelete)
			}
			if got := len(groups.deleted); (got == 1) != tt.wantDelete {
				t.Fatalf("deleted %d messages, wantDelete=%v", got, tt.wantDelete)
			}
			if tt.wantDelete {
				got := groups.deleted[0]
				if got.chat != tt.group+"@g.us" || got.sender != evt.Info.Sender.ToNonAD().String() || got.id != string(evt.Info.ID) {
					t.Fatalf("revoked wrong message: %+v", got)
				}
				enforceRestrictedMessage(context.Background(), evt, store, groups, nil, nil)
				if len(groups.deleted) != 1 {
					t.Fatalf("duplicate event caused repeated deletion: %v", groups.deleted)
				}
			}
		})
	}
}

func TestEnforceRestrictedMessageSkipsRestrictionCommandsAndHandlesDeleteError(t *testing.T) {
	group := "1203630099"
	sender := "15551234567@s.whatsapp.net"
	store := &restrictionCheckStore{rules: map[string]bool{
		group + "@g.us|" + sender + "|text": true,
	}}
	groups := &restrictionGroupService{err: errors.New("not an admin")}
	previous := command.CurrentPrefix()
	command.SetCurrentPrefix("!")
	t.Cleanup(func() { command.SetCurrentPrefix(previous) })

	for _, text := range []string{"!restrict text @someone", "!unrestrict @someone"} {
		commandEvent := makeRestrictionEvent(group, "15551234567", "command-"+text, &waE2E.Message{
			Conversation: proto.String(text),
		})
		if enforceRestrictedMessage(context.Background(), commandEvent, store, groups, nil, nil) {
			t.Fatalf("restriction management command %q should not be deleted", text)
		}
		if len(groups.deleted) != 0 {
			t.Fatalf("restriction management command was revoked: %v", groups.deleted)
		}
	}

	event := makeRestrictionEvent(group, "15551234567", "restricted-delete-error", &waE2E.Message{
		Conversation: proto.String("ordinary text"),
	})
	if !enforceRestrictedMessage(context.Background(), event, store, groups, nil, nil) {
		t.Fatal("matching restricted message should be handled even when deletion fails")
	}
	if len(groups.deleted) != 1 {
		t.Fatalf("expected one deletion attempt, got %d", len(groups.deleted))
	}
}
