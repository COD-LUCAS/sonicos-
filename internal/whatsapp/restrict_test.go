package whatsapp

import (
	"testing"

	"github.com/polymorfa/hypermeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func boolPtr(v bool) *bool { return &v }

func TestClassifyRestrictedKind(t *testing.T) {
	cases := []struct {
		name string
		msg  *waE2E.Message
		want string
	}{
		{"text", &waE2E.Message{Conversation: proto.String("hi")}, "text"},
		{"video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}}, "video"},
		{"audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}, "audio"},
		{"voice", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: boolPtr(true)}}, "voice"},
		{"sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, "sticker"},
		{"viewonce-audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{ViewOnce: proto.Bool(true)}}, "voice"},
		{"viewonce-video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{ViewOnce: proto.Bool(true)}}, "video"},
		{"viewonce-sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, "sticker"},
		{"image-not-restrictable", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}, "image"},
		{"empty", &waE2E.Message{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyRestrictedKind(tc.msg); got != tc.want {
				t.Fatalf("classifyRestrictedKind() = %q, want %q", got, tc.want)
			}
		})
	}
}
