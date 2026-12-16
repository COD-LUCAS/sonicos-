package whatsapp

import (
	"context"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

type linkBlacklistLookupStore struct {
	command.ModerationStore
	entries map[string]bool
	checked [][]string
}

func (s *linkBlacklistLookupStore) IsLinkBlacklisted(_ context.Context, groupJID string, userJIDs []string) (bool, error) {
	s.checked = append(s.checked, append([]string(nil), userJIDs...))
	for _, jid := range userJIDs {
		if s.entries[groupJID+"|"+normalizeMessageJID(jid)] {
			return true, nil
		}
	}
	return false, nil
}

type linkBlacklistGroupService struct {
	command.GroupService
	info    command.GroupInfo
	removed []string
}

func (s *linkBlacklistGroupService) GetInfo(context.Context, string) (command.GroupInfo, error) {
	return s.info, nil
}

func (s *linkBlacklistGroupService) UpdateParticipants(_ context.Context, _ string, targets []string, action command.ParticipantAction) error {
	if action == command.ParticipantRemove {
		s.removed = append(s.removed, targets...)
	}
	return nil
}

func TestEnforceLinkBlacklistJoinersUsesParticipantAliasesAndGroupScope(t *testing.T) {
	ctx := context.Background()
	const groupJID = "1203630001@g.us"
	const alicePN = "15551234567@s.whatsapp.net"
	const aliceLID = "alice-lid@lid"
	store := &linkBlacklistLookupStore{
		entries: map[string]bool{groupJID + "|" + alicePN: true},
	}
	groups := &linkBlacklistGroupService{
		info: command.GroupInfo{
			BotJID: "15550000001@s.whatsapp.net",
			Participants: []command.GroupParticipant{
				{JID: "15550000001@s.whatsapp.net", IsAdmin: true},
				{JID: alicePN, LID: aliceLID},
			},
		},
	}

	if err := enforceLinkBlacklistJoiners(ctx, groupJID, []string{aliceLID}, store, groups, nil, []string{"15550000001@s.whatsapp.net"}); err != nil {
		t.Fatalf("enforceLinkBlacklistJoiners: %v", err)
	}
	if len(groups.removed) != 1 || groups.removed[0] != alicePN {
		t.Fatalf("expected blacklisted joiner removed by canonical JID, got %v", groups.removed)
	}
	if len(store.checked) != 1 || len(store.checked[0]) != 2 {
		t.Fatalf("expected blacklist lookup to include participant aliases, got %v", store.checked)
	}

	groups.removed = nil
	if err := enforceLinkBlacklistJoiners(ctx, "1203630002@g.us", []string{aliceLID}, store, groups, nil, []string{"15550000001@s.whatsapp.net"}); err != nil {
		t.Fatalf("enforceLinkBlacklistJoiners other group: %v", err)
	}
	if len(groups.removed) != 0 {
		t.Fatalf("group-scoped blacklist affected another group: %v", groups.removed)
	}
}

func TestEnforceLinkBlacklistJoinersRequiresBotAdmin(t *testing.T) {
	ctx := context.Background()
	const groupJID = "1203630001@g.us"
	const alice = "15551234567@s.whatsapp.net"
	store := &linkBlacklistLookupStore{
		entries: map[string]bool{groupJID + "|" + alice: true},
	}
	groups := &linkBlacklistGroupService{
		info: command.GroupInfo{
			Participants: []command.GroupParticipant{{JID: alice}},
		},
	}
	if err := enforceLinkBlacklistJoiners(ctx, groupJID, []string{alice}, store, groups, nil, nil); err != nil {
		t.Fatalf("enforceLinkBlacklistJoiners without bot admin: %v", err)
	}
	if len(groups.removed) != 0 {
		t.Fatalf("blacklisted member was removed without bot admin permission: %v", groups.removed)
	}
}
