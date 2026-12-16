package plugins

import (
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func TestIsBotAdminWithLID(t *testing.T) {
	info := command.GroupInfo{
		BotJID: "15551234567@s.whatsapp.net",
		BotLID: "998877665544@lid",
		Participants: []command.GroupParticipant{
			{
				JID:     "998877665544@lid",
				LID:     "998877665544@lid",
				IsAdmin: true,
			},
		},
	}

	if !isBotAdmin(info) {
		t.Fatal("expected isBotAdmin to return true when bot is listed by LID")
	}

	info.Participants[0].IsAdmin = false
	if isBotAdmin(info) {
		t.Fatal("expected isBotAdmin to return false when bot is not admin")
	}
}
