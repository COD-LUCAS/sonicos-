package whatsapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waCommon"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"
)

type accountService struct {
	client *whatsmeow.Client
	groups *groupService
}

func newAccountService(client *whatsmeow.Client, groups *groupService) command.AccountService {
	if client == nil {
		return nil
	}
	return &accountService{client: client, groups: groups}
}

func (a *accountService) PinMessage(ctx context.Context, chatJID, senderJID, messageID string, fromMe bool, pin bool, durationSec uint32) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("WhatsApp client unavailable")
	}
	chat, err := types.ParseJID(strings.TrimSpace(chatJID))
	if err != nil || chat.IsEmpty() {
		return fmt.Errorf("invalid chat JID: %w", err)
	}
	msgID := strings.TrimSpace(messageID)
	if msgID == "" {
		return fmt.Errorf("message ID is required")
	}

	key := &waCommon.MessageKey{
		RemoteJID: proto.String(chat.ToNonAD().String()),
		FromMe:    proto.Bool(fromMe),
		ID:        proto.String(msgID),
	}
	if chat.Server == types.GroupServer && !fromMe && strings.TrimSpace(senderJID) != "" {
		if pj, perr := types.ParseJID(strings.TrimSpace(senderJID)); perr == nil && !pj.IsEmpty() {
			key.Participant = proto.String(pj.ToNonAD().String())
		}
	}

	pinType := waE2E.PinInChatMessage_PIN_FOR_ALL
	if !pin {
		pinType = waE2E.PinInChatMessage_UNPIN_FOR_ALL
	}
	if pin && durationSec == 0 {
		durationSec = 7 * 24 * 3600
	}

	msg := &waE2E.Message{
		PinInChatMessage: &waE2E.PinInChatMessage{
			Key:               key,
			Type:              pinType.Enum(),
			SenderTimestampMS: proto.Int64(time.Now().UnixMilli()),
		},
	}
	if pin && durationSec > 0 {
		msg.MessageContextInfo = &waE2E.MessageContextInfo{
			MessageAddOnDurationInSecs: proto.Uint32(durationSec),
		}
	}

	_, err = a.client.SendMessage(ctx, chat, msg)
	return err
}

func (a *accountService) JoinGroupByLink(ctx context.Context, codeOrURL string) (string, error) {
	if a == nil || a.client == nil {
		return "", fmt.Errorf("WhatsApp client unavailable")
	}
	code := strings.TrimSpace(codeOrURL)
	if code == "" {
		return "", fmt.Errorf("invite link or code is required")
	}
	code = strings.TrimPrefix(code, "https://chat.whatsapp.com/")
	code = strings.TrimPrefix(code, "http://chat.whatsapp.com/")
	code = strings.TrimPrefix(code, "chat.whatsapp.com/")
	code = strings.Trim(code, "/")
	if idx := strings.IndexAny(code, "?# \t\n"); idx >= 0 {
		code = code[:idx]
	}
	if code == "" {
		return "", fmt.Errorf("invalid WhatsApp group invite link")
	}
	jid, err := a.client.JoinGroupWithLink(ctx, code)
	if err != nil {
		return "", err
	}
	if a.groups != nil {
		a.groups.Invalidate(jid.String())
	}
	return jid.String(), nil
}

func (a *accountService) SetSelfPhoto(ctx context.Context, jpegData []byte) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("WhatsApp client unavailable")
	}
	_, err := a.client.SetGroupPhoto(ctx, types.EmptyJID, jpegData)
	return err
}

func (a *accountService) GetPrivacySettings(ctx context.Context) (map[string]string, error) {
	if a == nil || a.client == nil {
		return nil, fmt.Errorf("WhatsApp client unavailable")
	}
	ps, err := a.client.TryFetchPrivacySettings(ctx, true)
	if err != nil {
		return nil, err
	}
	return privacySettingsMap(*ps), nil
}

func (a *accountService) SetPrivacySetting(ctx context.Context, setting, value string) (map[string]string, error) {
	if a == nil || a.client == nil {
		return nil, fmt.Errorf("WhatsApp client unavailable")
	}
	st, ok := parsePrivacySettingType(setting)
	if !ok {
		return nil, fmt.Errorf("unknown privacy setting %q (use lastseen, online, pp, status, groupadd, calls, readreceipts)", setting)
	}
	val, ok := parsePrivacySettingValue(st, value)
	if !ok {
		return nil, fmt.Errorf("invalid value %q for %s", value, setting)
	}
	ps, err := a.client.SetPrivacySetting(ctx, st, val)
	if err != nil {
		return nil, err
	}
	return privacySettingsMap(ps), nil
}

func privacySettingsMap(ps types.PrivacySettings) map[string]string {
	return map[string]string{
		"lastseen":     string(ps.LastSeen),
		"online":       string(ps.Online),
		"pp":           string(ps.Profile),
		"status":       string(ps.Status),
		"groupadd":     string(ps.GroupAdd),
		"calls":        string(ps.CallAdd),
		"readreceipts": string(ps.ReadReceipts),
	}
}

func parsePrivacySettingType(raw string) (types.PrivacySettingType, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "lastseen", "last_seen":
		return types.PrivacySettingTypeLastSeen, true
	case "online":
		return types.PrivacySettingTypeOnline, true
	case "pp", "profile", "photo":
		return types.PrivacySettingTypeProfile, true
	case "status", "about", "bio":
		return types.PrivacySettingTypeStatus, true
	case "groupadd", "groups":
		return types.PrivacySettingTypeGroupAdd, true
	case "calls", "calladd":
		return types.PrivacySettingTypeCallAdd, true
	case "readreceipts", "receipts":
		return types.PrivacySettingTypeReadReceipts, true
	default:
		return "", false
	}
}

func parsePrivacySettingValue(st types.PrivacySettingType, raw string) (types.PrivacySetting, bool) {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch st {
	case types.PrivacySettingTypeOnline:
		switch low {
		case "all", "everyone":
			return types.PrivacySettingAll, true
		case "match_last_seen", "match", "same":
			return types.PrivacySettingMatchLastSeen, true
		default:
			return "", false
		}
	case types.PrivacySettingTypeCallAdd:
		switch low {
		case "all", "everyone":
			return types.PrivacySettingAll, true
		case "known", "contacts":
			return types.PrivacySettingKnown, true
		default:
			return "", false
		}
	case types.PrivacySettingTypeReadReceipts:
		switch low {
		case "all", "on", "everyone":
			return types.PrivacySettingAll, true
		case "none", "off", "nobody":
			return types.PrivacySettingNone, true
		default:
			return "", false
		}
	default:
		switch low {
		case "all", "everyone":
			return types.PrivacySettingAll, true
		case "contacts":
			return types.PrivacySettingContacts, true
		case "contact_blacklist", "blacklist", "except":
			return types.PrivacySettingContactBlacklist, true
		case "none", "nobody", "off":
			return types.PrivacySettingNone, true
		default:
			return "", false
		}
	}
}
