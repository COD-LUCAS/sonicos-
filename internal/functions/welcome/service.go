package welcome

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/moderation"
	"github.com/SafwanGanz/Sonicos/internal/functions/welcomecard"
	"github.com/SafwanGanz/Sonicos/internal/owner"
	"github.com/SafwanGanz/Sonicos/internal/shared"
	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	_ "golang.org/x/image/webp"
	"google.golang.org/protobuf/proto"
)

const (
	fallbackMemberName    = "New Member"
	fallbackGroupName     = "the group"
	joinDedupWindow       = 5 * time.Minute
	avatarCacheTTL        = 15 * time.Minute
	avatarCacheMaxEntries = 256
	maxTaglineRunes      = 140
	raidJoinLimit        = 5
	raidWindowSeconds    = 10
	raidAlertCooldownSec = 60
)

// whatsappReadMore triggers WhatsApp's native "Read more" collapse fold at the
// chosen line boundary so long group descriptions stay compact until expanded.
var whatsappReadMore = strings.Repeat("\u200e", 4001)

type SettingsStore interface {
	GetWelcomeSettings(ctx context.Context, groupJID string) (moderation.WelcomeSettings, error)
}

type avatarEntry struct {
	id        string
	img       image.Image
	expiresAt time.Time
}

type Service struct {
	client *whatsmeow.Client
	store  SettingsStore
	logger *slog.Logger
	http   *http.Client

	avatarMu    sync.Mutex
	avatarCache map[string]avatarEntry

	seenMu sync.Mutex
	seen   map[string]time.Time
}

func NewService(client *whatsmeow.Client, store SettingsStore, logger *slog.Logger) *Service {
	if client == nil || store == nil || logger == nil {
		return nil
	}
	return &Service{
		client:      client,
		store:       store,
		logger:      logger,
		http:        &http.Client{Timeout: 20 * time.Second},
		avatarCache: make(map[string]avatarEntry),
		seen:        make(map[string]time.Time),
	}
}

func (s *Service) HandleGroupInfo(ctx context.Context, evt *events.GroupInfo) error {
	if s == nil || s.client == nil || s.store == nil || evt == nil || (len(evt.Join) == 0 && len(evt.Leave) == 0 && len(evt.Promote) == 0 && len(evt.Demote) == 0) {
		return nil
	}
	if owner.IsPrivate() {
		return nil
	}

	groupJID := evt.JID.String()
	modStore, _ := s.store.(command.ModerationStore)
	if modStore != nil {
		if cfg, err := modStore.GetGroupConfig(ctx, groupJID); err == nil && !cfg.BotEnabled {
			return nil
		}
	}
	var groupInfo *types.GroupInfo
	ensureGroupInfo := func() *types.GroupInfo {
		if groupInfo == nil {
			groupInfo = s.fetchGroupInfo(ctx, evt.JID)
		}
		return groupInfo
	}

	if (len(evt.Promote) > 0 || len(evt.Demote) > 0) && modStore != nil {
		s.checkAdminGuard(ctx, evt, modStore, ensureGroupInfo)
	}

	if len(evt.Join) > 0 {
		var kickedByAntiForeign map[string]bool
		if modStore != nil {
			s.checkAntiRaid(ctx, evt, modStore, ensureGroupInfo)
			kickedByAntiForeign = s.checkAntiForeign(ctx, evt, modStore, ensureGroupInfo)
		}

		settings, err := s.store.GetWelcomeSettings(ctx, groupJID)
		if err != nil {
			s.logger.Error("get welcome settings", "group", groupJID, "error", err)
		} else if settings.Enabled && !s.isDuplicateEvent("join", evt.JID, evt.Join, evt.Timestamp) {
			gi := ensureGroupInfo()
			groupName := groupNameFrom(gi, evt)
			groupIcon := s.getGroupIcon(ctx, evt.JID, gi)
			for _, joinJID := range evt.Join {
				if s.isSelf(joinJID) || kickedByAntiForeign[joinJID.ToNonAD().String()] {
					continue
				}
				nameHint := joinNotifyHint(evt, joinJID)
				if err := s.welcomeMember(ctx, evt.JID, joinJID, gi, groupName, groupIcon, settings.CustomText, nameHint, true); err != nil {
					s.logger.Error("send welcome", "group", groupJID, "user", joinJID.String(), "error", err)
				}
			}
		}
	}

	if len(evt.Leave) > 0 && modStore != nil {
		if cfg, err := modStore.GetGroupConfig(ctx, groupJID); err == nil && cfg.GoodbyeEnabled {
			if !s.isDuplicateEvent("leave", evt.JID, evt.Leave, evt.Timestamp) {
				gi := ensureGroupInfo()
				groupName := groupNameFrom(gi, evt)
				for _, leaveJID := range evt.Leave {
					if s.isSelf(leaveJID) {
						continue
					}
					if err := s.goodbyeMember(ctx, evt.JID, leaveJID, gi, groupName, cfg.GoodbyeText); err != nil {
						s.logger.Error("send goodbye", "group", groupJID, "user", leaveJID.String(), "error", err)
					}
				}
			}
		}
	}

	return nil
}

func (s *Service) checkAntiRaid(ctx context.Context, evt *events.GroupInfo, modStore command.ModerationStore, ensureGroupInfo func() *types.GroupInfo) {
	shields, err := modStore.GetShields(ctx, evt.JID.String())
	if err != nil || !shields.AntiRaid {
		return
	}
	var count int
	for _, j := range evt.Join {
		if s.isSelf(j) {
			continue
		}
		count, _ = modStore.IncrementRate(ctx, evt.JID.String(), "raid_join", "*", raidWindowSeconds)
	}
	if count < raidJoinLimit {
		return
	}
	alert, _ := modStore.IncrementRate(ctx, evt.JID.String(), "raid_alert", "*", raidAlertCooldownSec)
	if alert != 1 {
		return
	}

	approvalEnabled := false
	if err := s.client.SetGroupJoinApprovalMode(ctx, evt.JID, true); err == nil {
		approvalEnabled = true
	} else {
		s.logger.Warn("anti-raid failed to enable join approval", "group", evt.JID.String(), "error", err)
	}

	gi := ensureGroupInfo()
	var mentions []string
	var tags []string
	if gi != nil {
		for _, p := range gi.Participants {
			if !p.IsAdmin && !p.IsSuperAdmin {
				continue
			}
			j := p.JID.ToNonAD()
			if j.IsEmpty() || s.isSelf(j) {
				continue
			}
			mentions = append(mentions, j.String())
			tags = append(tags, "@"+j.User)
		}
	}

	statusLine := "Join approval could not be enabled automatically (bot needs admin rights)."
	if approvalEnabled {
		statusLine = "Join approval has been turned *ON* automatically to stop the raid."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "*ANTI-RAID SHIELD TRIGGERED*\n%d joins detected within %ds. %s", count, raidWindowSeconds, statusLine)
	if len(tags) > 0 {
		fmt.Fprintf(&b, "\n\nAdmins: %s", strings.Join(tags, " "))
	}
	msg := &waE2E.ExtendedTextMessage{
		Text: proto.String(b.String()),
	}
	if len(mentions) > 0 {
		msg.ContextInfo = &waE2E.ContextInfo{MentionedJID: mentions}
	}
	if _, err := s.client.SendMessage(ctx, evt.JID, &waE2E.Message{ExtendedTextMessage: msg}); err != nil {
		s.logger.Warn("anti-raid admin alert failed", "group", evt.JID.String(), "error", err)
	}
}

func (s *Service) checkAntiForeign(ctx context.Context, evt *events.GroupInfo, modStore command.ModerationStore, ensureGroupInfo func() *types.GroupInfo) map[string]bool {
	shields, err := modStore.GetShields(ctx, evt.JID.String())
	if err != nil || !shields.AntiForeign || len(shields.AntiForeignAllow) == 0 {
		return nil
	}
	gi := ensureGroupInfo()
	var toKick []types.JID
	kicked := make(map[string]bool)

	for _, joinJID := range evt.Join {
		nonAD := joinJID.ToNonAD()
		if nonAD.IsEmpty() || s.isSelf(nonAD) {
			continue
		}
		phoneDigits := ""
		phoneJIDStr := ""
		isAdmin := false
		if gi != nil {
			for _, p := range gi.Participants {
				if p.JID.ToNonAD() == nonAD || p.LID.ToNonAD() == nonAD {
					isAdmin = p.IsAdmin || p.IsSuperAdmin
					if !p.PhoneNumber.IsEmpty() {
						phoneJIDStr = p.PhoneNumber.ToNonAD().String()
						phoneDigits = digitsOnly(p.PhoneNumber.User)
					} else if p.JID.Server == types.DefaultUserServer {
						phoneJIDStr = p.JID.ToNonAD().String()
						phoneDigits = digitsOnly(p.JID.User)
					}
					break
				}
			}
		}
		if phoneDigits == "" && nonAD.Server == types.DefaultUserServer {
			phoneJIDStr = nonAD.String()
			phoneDigits = digitsOnly(nonAD.User)
		}
		if phoneDigits == "" && nonAD.Server == types.HiddenUserServer && s.client.Store != nil && s.client.Store.LIDs != nil {
			if pn, lerr := s.client.Store.LIDs.GetPNForLID(ctx, nonAD); lerr == nil && !pn.IsEmpty() {
				phoneJIDStr = pn.ToNonAD().String()
				phoneDigits = digitsOnly(pn.User)
			}
		}
		if isAdmin || owner.IsAuthorized(false, nonAD.String(), phoneJIDStr) {
			continue
		}
		if phoneDigits == "" {
			continue
		}
		allowed := false
		for _, code := range shields.AntiForeignAllow {
			c := digitsOnly(code)
			if c != "" && strings.HasPrefix(phoneDigits, c) {
				allowed = true
				break
			}
		}
		if !allowed {
			toKick = append(toKick, nonAD)
			kicked[nonAD.String()] = true
		}
	}
	if len(toKick) == 0 {
		return nil
	}
	if _, err := s.client.UpdateGroupParticipants(ctx, evt.JID, toKick, whatsmeow.ParticipantChangeRemove); err != nil {
		s.logger.Warn("anti-foreign remove failed", "group", evt.JID.String(), "error", err)
		return nil
	}
	var tags []string
	var mentions []string
	for _, j := range toKick {
		tags = append(tags, "@"+j.User)
		mentions = append(mentions, j.String())
	}
	text := fmt.Sprintf("🌍 *Anti-Foreign Shield*: Removed %s (allowed country codes: %s).", strings.Join(tags, ", "), strings.Join(shields.AntiForeignAllow, ", "))
	_, _ = s.client.SendMessage(ctx, evt.JID, &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String(text),
			ContextInfo: &waE2E.ContextInfo{MentionedJID: mentions},
		},
	})
	return kicked
}

func (s *Service) checkAdminGuard(ctx context.Context, evt *events.GroupInfo, modStore command.ModerationStore, ensureGroupInfo func() *types.GroupInfo) {
	shields, err := modStore.GetShields(ctx, evt.JID.String())
	if err != nil || (!shields.AntiDemote && !shields.AntiPromote) {
		return
	}
	actor := types.EmptyJID
	if evt.Sender != nil {
		actor = evt.Sender.ToNonAD()
	}
	actorPN := types.EmptyJID
	if evt.SenderPN != nil {
		actorPN = evt.SenderPN.ToNonAD()
	}
	if (!actor.IsEmpty() && s.isSelf(actor)) || (!actorPN.IsEmpty() && s.isSelf(actorPN)) {
		return
	}
	if owner.IsAuthorized(false, actor.String(), actorPN.String()) {
		return
	}
	gi := ensureGroupInfo()
	if gi != nil && !gi.OwnerJID.IsEmpty() {
		ownerNonAD := gi.OwnerJID.ToNonAD()
		if actor == ownerNonAD || actorPN == ownerNonAD {
			return
		}
	}

	if len(evt.Demote) > 0 && shields.AntiDemote {
		var targets []types.JID
		for _, j := range evt.Demote {
			nonAD := j.ToNonAD()
			if !nonAD.IsEmpty() && !s.isSelf(nonAD) {
				targets = append(targets, nonAD)
			}
		}
		if len(targets) > 0 {
			if _, err := s.client.UpdateGroupParticipants(ctx, evt.JID, targets, whatsmeow.ParticipantChangePromote); err != nil {
				s.logger.Warn("anti-demote revert failed", "group", evt.JID.String(), "error", err)
			} else {
				_, _ = s.client.SendMessage(ctx, evt.JID, &waE2E.Message{
					ExtendedTextMessage: &waE2E.ExtendedTextMessage{
						Text: proto.String("🛡️ *Anti-Demote Guard*: Unauthorized admin demotion has been reverted."),
					},
				})
			}
		}
	}

	if len(evt.Promote) > 0 && shields.AntiPromote {
		var targets []types.JID
		for _, j := range evt.Promote {
			nonAD := j.ToNonAD()
			if !nonAD.IsEmpty() && !s.isSelf(nonAD) {
				targets = append(targets, nonAD)
			}
		}
		if len(targets) > 0 {
			if _, err := s.client.UpdateGroupParticipants(ctx, evt.JID, targets, whatsmeow.ParticipantChangeDemote); err != nil {
				s.logger.Warn("anti-promote revert failed", "group", evt.JID.String(), "error", err)
			} else {
				_, _ = s.client.SendMessage(ctx, evt.JID, &waE2E.Message{
					ExtendedTextMessage: &waE2E.ExtendedTextMessage{
						Text: proto.String("🛡️ *Anti-Promote Guard*: Unauthorized admin promotion has been reverted."),
					},
				})
			}
		}
	}
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SendWelcomePreview renders and sends a live welcome card for targetJID inside
// groupJID regardless of whether welcome messages are currently enabled.
func (s *Service) SendWelcomePreview(ctx context.Context, groupJIDStr, targetJIDStr, nameHint string) error {
	if s == nil || s.client == nil || s.store == nil {
		return fmt.Errorf("welcome service unavailable")
	}
	groupJID, err := types.ParseJID(groupJIDStr)
	if err != nil {
		return fmt.Errorf("invalid group JID: %w", err)
	}
	targetJID, err := types.ParseJID(targetJIDStr)
	if err != nil {
		return fmt.Errorf("invalid target JID: %w", err)
	}

	settings, err := s.store.GetWelcomeSettings(ctx, groupJID.String())
	if err != nil {
		s.logger.Warn("get welcome settings for preview", "group", groupJID.String(), "error", err)
	}

	groupInfo := s.fetchGroupInfo(ctx, groupJID)
	groupName := groupNameFrom(groupInfo, nil)
	groupIcon := s.getGroupIcon(ctx, groupJID, groupInfo)

	return s.welcomeMember(ctx, groupJID, targetJID, groupInfo, groupName, groupIcon, settings.CustomText, nameHint, false)
}

// SendGoodbyePreview sends a live farewell message preview for targetJID inside groupJID.
func (s *Service) SendGoodbyePreview(ctx context.Context, groupJIDStr, targetJIDStr, nameHint string) error {
	if s == nil || s.client == nil || s.store == nil {
		return fmt.Errorf("welcome service unavailable")
	}
	groupJID, err := types.ParseJID(groupJIDStr)
	if err != nil {
		return fmt.Errorf("invalid group JID: %w", err)
	}
	targetJID, err := types.ParseJID(targetJIDStr)
	if err != nil {
		return fmt.Errorf("invalid target JID: %w", err)
	}
	var customGoodbye string
	if modStore, ok := s.store.(command.ModerationStore); ok {
		if cfg, err := modStore.GetGroupConfig(ctx, groupJID.String()); err == nil {
			customGoodbye = cfg.GoodbyeText
		}
	}
	groupInfo := s.fetchGroupInfo(ctx, groupJID)
	groupName := groupNameFrom(groupInfo, nil)
	return s.goodbyeMember(ctx, groupJID, targetJID, groupInfo, groupName, customGoodbye)
}

// RenderWelcomePreview renders an HD JPEG welcome preview for the web dashboard.
func (s *Service) RenderWelcomePreview(ctx context.Context, groupJIDStr string) ([]byte, error) {
	if s == nil || s.client == nil || s.store == nil {
		return nil, fmt.Errorf("welcome service unavailable")
	}
	groupJID, err := types.ParseJID(groupJIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid group JID: %w", err)
	}

	groupInfo := s.fetchGroupInfo(ctx, groupJID)
	groupName := groupNameFrom(groupInfo, nil)
	groupIcon := s.getGroupIcon(ctx, groupJID, groupInfo)
	memberCount := memberCountFrom(groupInfo)

	var targetJID types.JID
	if s.client.Store != nil && s.client.Store.ID != nil {
		targetJID = s.client.Store.ID.ToNonAD()
	}
	memberName := "Alex Rivera"
	var avatarImg image.Image
	if !targetJID.IsEmpty() {
		if resolved := s.resolveMemberName(ctx, targetJID, groupInfo, ""); resolved != fallbackMemberName {
			memberName = resolved
		}
		avatarImg = s.getMemberAvatar(ctx, groupJID, targetJID, groupInfo)
	}

	var themeMode string
	var bgBytes []byte
	if modStore, ok := s.store.(command.ModerationStore); ok {
		if cfg, err := modStore.GetGroupConfig(ctx, groupJID.String()); err == nil {
			themeMode = cfg.WelcomeTheme
		}
		if raw, _, err := modStore.GetWelcomeBackground(ctx, groupJID.String()); err == nil {
			bgBytes = raw
		}
	}

	release, err := shared.AcquireRenderSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	jpegData, _, _, _, err := welcomecard.GenerateJPEGWithThumb(welcomecard.Options{
		Width:           1600,
		Height:          1200,
		Scale:           1,
		Eyebrow:         "Welcome to",
		GroupName:       groupName,
		MemberName:      memberName,
		MemberNumber:    memberCount,
		ThemeMode:       themeMode,
		JoinedAt:        time.Now(),
		AvatarImage:     avatarImg,
		GroupIconImage:  groupIcon,
		BackgroundBytes: bgBytes,
	})
	return jpegData, err
}

// ResolvePublicName implements command.ProfileLookup.
func (s *Service) ResolvePublicName(ctx context.Context, groupJIDStr, targetJIDStr, nameHint string) string {
	if hint := strings.TrimSpace(nameHint); hint != "" && !strings.EqualFold(hint, fallbackMemberName) {
		return hint
	}
	targetJID, err := types.ParseJID(targetJIDStr)
	if err != nil {
		return fallbackMemberName
	}
	var groupInfo *types.GroupInfo
	if groupJID, err := types.ParseJID(groupJIDStr); err == nil && !groupJID.IsEmpty() {
		groupInfo = s.fetchGroupInfo(ctx, groupJID)
	}
	return s.resolveMemberName(ctx, targetJID, groupInfo, nameHint)
}

// FetchAvatar implements command.ProfileLookup.
func (s *Service) FetchAvatar(ctx context.Context, groupJIDStr, targetJIDStr string) image.Image {
	targetJID, err := types.ParseJID(targetJIDStr)
	if err != nil {
		return nil
	}
	var groupJID types.JID
	var groupInfo *types.GroupInfo
	if gj, err := types.ParseJID(groupJIDStr); err == nil && !gj.IsEmpty() {
		groupJID = gj
		groupInfo = s.fetchGroupInfo(ctx, gj)
	}
	return s.getMemberAvatar(ctx, groupJID, targetJID, groupInfo)
}

// FetchGroupIcon implements command.ProfileLookup.
func (s *Service) FetchGroupIcon(ctx context.Context, groupJIDStr string) image.Image {
	groupJID, err := types.ParseJID(groupJIDStr)
	if err != nil {
		return nil
	}
	groupInfo := s.fetchGroupInfo(ctx, groupJID)
	return s.getGroupIcon(ctx, groupJID, groupInfo)
}

func (s *Service) goodbyeMember(
	ctx context.Context,
	groupJID types.JID,
	leaveJID types.JID,
	groupInfo *types.GroupInfo,
	groupName string,
	customText string,
) error {
	memberName := s.resolveMemberName(ctx, leaveJID, groupInfo, "")
	mentionJID, mentionUser := s.resolveMentionJID(ctx, leaveJID, groupInfo)
	memberCount := memberCountFrom(groupInfo)
	caption := buildGoodbyeCaption(memberName, mentionUser, groupName, customText, memberCount)
	_, err := s.sendWelcomeText(ctx, groupJID, caption, mentionJID)
	return err
}

func buildGoodbyeCaption(memberName, mentionUser, groupName, customText string, memberCount int) string {
	mentionTag := ""
	if mentionUser != "" {
		mentionTag = "@" + mentionUser
	}
	group := strings.TrimSpace(groupName)
	if group == "" {
		group = fallbackGroupName
	}
	displayUser := mentionTag
	if displayUser == "" {
		displayUser = memberName
	}

	if custom := strings.TrimSpace(customText); custom != "" {
		countLabel := ""
		if memberCount > 0 {
			countLabel = fmt.Sprintf("%d", memberCount)
		}
		replacer := strings.NewReplacer(
			"{user}", displayUser,
			"{name}", memberName,
			"{group}", group,
			"{count}", countLabel,
		)
		return strings.TrimSpace(replacer.Replace(custom))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*GOODBYE FROM %s*\n", strings.ToUpper(group))
	if mentionTag != "" {
		fmt.Fprintf(&b, "_Farewell,_ *%s*", mentionTag)
	} else {
		fmt.Fprintf(&b, "_Farewell,_ *%s*", memberName)
	}
	if memberCount > 0 {
		fmt.Fprintf(&b, "  \u00b7  `%d MEMBERS LEFT`", memberCount)
	}
	b.WriteString("\n\n`■ SONICOS`")
	return b.String()
}

func (s *Service) welcomeMember(
	ctx context.Context,
	groupJID types.JID,
	joinJID types.JID,
	groupInfo *types.GroupInfo,
	groupName string,
	groupIcon image.Image,
	customText string,
	nameHint string,
	allowAutoDelete bool,
) error {
	memberName := s.resolveMemberName(ctx, joinJID, groupInfo, nameHint)
	mentionJID, mentionUser := s.resolveMentionJID(ctx, joinJID, groupInfo)
	memberCount := memberCountFrom(groupInfo)

	var themeMode string
	var autoDeleteSec int
	var bgBytes []byte
	if modStore, ok := s.store.(command.ModerationStore); ok {
		if cfg, err := modStore.GetGroupConfig(ctx, groupJID.String()); err == nil {
			themeMode = cfg.WelcomeTheme
			autoDeleteSec = cfg.WelcomeAutoDeleteSec
		}
		if raw, _, err := modStore.GetWelcomeBackground(ctx, groupJID.String()); err == nil {
			bgBytes = raw
		}
	}

	avatarImg := s.getMemberAvatar(ctx, groupJID, joinJID, groupInfo)
	groupDesc := cleanGroupDescription(groupInfo, 0)
	caption := buildCaption(mentionUser, groupName, groupDesc, customText, memberCount)

	release, err := shared.AcquireRenderSlot(ctx)
	if err != nil {
		s.logger.Warn("welcome render slot interrupted; sending text fallback", "group", groupJID.String(), "error", err)
		msgID, sendErr := s.sendWelcomeText(ctx, groupJID, caption, mentionJID)
		if sendErr == nil && allowAutoDelete {
			s.scheduleAutoDelete(groupJID, msgID, autoDeleteSec)
		}
		return sendErr
	}
	jpegData, thumbBytes, width, height, renderErr := welcomecard.GenerateJPEGWithThumb(welcomecard.Options{
		Width:           1600,
		Height:          1200,
		Scale:           1,
		Eyebrow:         "Welcome to",
		GroupName:       groupName,
		MemberName:      memberName,
		MemberNumber:    memberCount,
		ThemeMode:       themeMode,
		JoinedAt:        time.Now(),
		AvatarImage:     avatarImg,
		GroupIconImage:  groupIcon,
		BackgroundBytes: bgBytes,
	})
	release()

	if renderErr != nil {
		s.logger.Error("generate welcome card; falling back to text", "group", groupJID.String(), "user", joinJID.String(), "error", renderErr)
		msgID, sendErr := s.sendWelcomeText(ctx, groupJID, caption, mentionJID)
		if sendErr == nil && allowAutoDelete {
			s.scheduleAutoDelete(groupJID, msgID, autoDeleteSec)
		}
		return sendErr
	}

	msgID, err := s.sendWelcomeImage(ctx, groupJID, jpegData, "image/jpeg", thumbBytes, width, height, caption, mentionJID)
	if err != nil {
		s.logger.Warn("send welcome card image failed; falling back to text", "group", groupJID.String(), "user", joinJID.String(), "error", err)
		msgID, sendErr := s.sendWelcomeText(ctx, groupJID, caption, mentionJID)
		if sendErr == nil && allowAutoDelete {
			s.scheduleAutoDelete(groupJID, msgID, autoDeleteSec)
		}
		return sendErr
	}
	if allowAutoDelete {
		s.scheduleAutoDelete(groupJID, msgID, autoDeleteSec)
	}
	return nil
}

func (s *Service) scheduleAutoDelete(groupJID types.JID, msgID types.MessageID, seconds int) {
	if seconds <= 0 || msgID == "" || s.client == nil {
		return
	}
	time.AfterFunc(time.Duration(seconds)*time.Second, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := s.client.SendMessage(ctx, groupJID, s.client.BuildRevoke(groupJID, types.EmptyJID, msgID)); err != nil && s.logger != nil {
			s.logger.Debug("welcome auto-delete revoke failed", "group", groupJID.String(), "message_id", string(msgID), "error", err)
		}
	})
}

func (s *Service) sendWelcomeText(ctx context.Context, chatJID types.JID, text, mentionJID string) (types.MessageID, error) {
	msg := &waE2E.ExtendedTextMessage{
		Text: proto.String(text),
	}
	if mentionJID != "" {
		msg.ContextInfo = &waE2E.ContextInfo{MentionedJID: []string{mentionJID}}
	}
	resp, err := s.client.SendMessage(ctx, chatJID, &waE2E.Message{ExtendedTextMessage: msg})
	return resp.ID, err
}

func buildCaption(mentionUser, groupName, groupDesc, customText string, memberCount int) string {
	mentionTag := ""
	if mentionUser != "" {
		mentionTag = "@" + mentionUser
	}
	group := strings.TrimSpace(groupName)
	if group == "" {
		group = fallbackGroupName
	}

	custom := strings.TrimSpace(customText)
	if custom != "" {
		hasUser := strings.Contains(custom, "{user}")
		countLabel := ""
		if memberCount > 0 {
			countLabel = fmt.Sprintf("#%d", memberCount)
		}
		replacer := strings.NewReplacer(
			"{user}", mentionTag,
			"{group}", group,
			"{count}", countLabel,
			"{desc}", groupDesc,
		)
		rendered := strings.TrimSpace(replacer.Replace(custom))
		if !hasUser && mentionTag != "" {
			if rendered != "" {
				return fmt.Sprintf("*%s*\n\n%s", mentionTag, rendered)
			}
			return fmt.Sprintf("*%s* — _welcome to_ *%s*", mentionTag, group)
		}
		return rendered
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*WELCOME TO %s*\n", strings.ToUpper(group))

	switch {
	case mentionTag != "" && memberCount > 0:
		fmt.Fprintf(&b, "_Glad to have you,_ *%s*  \u00b7  `MEMBER #%d`", mentionTag, memberCount)
	case mentionTag != "":
		fmt.Fprintf(&b, "_Glad to have you,_ *%s*", mentionTag)
	case memberCount > 0:
		fmt.Fprintf(&b, "_Glad to have you here_  \u00b7  `MEMBER #%d`", memberCount)
	default:
		b.WriteString("_Glad to have you here_")
	}

	if desc := strings.TrimSpace(groupDesc); desc != "" {
		lines := strings.Split(desc, "\n")
		quoted := make([]string, 0, len(lines))
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln != "" {
				quoted = append(quoted, "> "+ln)
			}
		}
		if len(quoted) > 0 {
			b.WriteString("\n\n── *About this group* ──\n")
			b.WriteString("_Click here →_ " + whatsappReadMore + "\n")
			b.WriteString(strings.Join(quoted, "\n"))
		}
	}

	b.WriteString("\n\n`■ SONICOS`")
	return b.String()
}

func cleanGroupDescription(groupInfo *types.GroupInfo, maxRunes int) string {
	if groupInfo == nil {
		return ""
	}
	var lines []string
	for _, raw := range strings.Split(groupInfo.Topic, "\n") {
		line := strings.Join(strings.Fields(raw), " ")
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	joined := strings.Join(lines, "\n")
	runes := []rune(joined)
	if maxRunes > 1 && len(runes) > maxRunes {
		return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
	}
	return joined
}

func pickCardTagline(customText string, groupInfo *types.GroupInfo) string {
	if groupInfo != nil {
		var parts []string
		for _, line := range strings.Split(groupInfo.Topic, "\n") {
			line = strings.Join(strings.Fields(line), " ")
			if line == "" {
				continue
			}
			lower := strings.ToLower(line)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.Contains(lower, "chat.whatsapp.com/") {
				continue
			}
			parts = append(parts, line)
			if len([]rune(strings.Join(parts, " \u00b7 "))) >= maxTaglineRunes {
				break
			}
		}
		if len(parts) > 0 {
			return truncateRunes(strings.Join(parts, " \u00b7 "), maxTaglineRunes)
		}
	}
	if custom := strings.TrimSpace(customText); custom != "" {
		cleaned := strings.NewReplacer("{user}", "", "{group}", "", "{count}", "", "{desc}", "").Replace(custom)
		cleaned = strings.Join(strings.Fields(cleaned), " ")
		if cleaned != "" && !strings.Contains(cleaned, "http://") && !strings.Contains(cleaned, "https://") {
			return truncateRunes(cleaned, maxTaglineRunes)
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.Join(strings.Fields(s), " "))
	if len(runes) <= max {
		return string(runes)
	}
	if max <= 1 {
		return string(runes[:max])
	}
	return strings.TrimSpace(string(runes[:max-1])) + "…"
}

func (s *Service) sendWelcomeImage(
	ctx context.Context,
	chatJID types.JID,
	imgData []byte,
	mimeType string,
	thumbBytes []byte,
	width int,
	height int,
	caption string,
	mentionJID string,
) (types.MessageID, error) {
	if strings.TrimSpace(mimeType) == "" {
		mimeType = "image/jpeg"
	}
	upload, err := s.client.Upload(ctx, imgData, whatsmeow.MediaImage)
	if err != nil {
		return "", fmt.Errorf("upload welcome image: %w", err)
	}

	msg := &waE2E.ImageMessage{
		URL:               proto.String(upload.URL),
		Mimetype:          proto.String(mimeType),
		FileSHA256:        upload.FileSHA256,
		FileLength:        proto.Uint64(upload.FileLength),
		MediaKey:          upload.MediaKey,
		FileEncSHA256:     upload.FileEncSHA256,
		DirectPath:        proto.String(upload.DirectPath),
		MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
		Caption:           proto.String(caption),
	}
	if width > 0 {
		msg.Width = proto.Uint32(uint32(width))
	}
	if height > 0 {
		msg.Height = proto.Uint32(uint32(height))
	}
	if len(thumbBytes) > 0 {
		msg.JPEGThumbnail = thumbBytes
	}
	if mentionJID != "" {
		msg.ContextInfo = &waE2E.ContextInfo{MentionedJID: []string{mentionJID}}
	}

	resp, err := s.client.SendMessage(ctx, chatJID, &waE2E.Message{ImageMessage: msg})
	return resp.ID, err
}

// publicContactName extracts only user-chosen public WhatsApp profile names,
// intentionally excluding private saved address-book names (FullName/FirstName).
func publicContactName(info types.ContactInfo) string {
	for _, v := range []string{info.PushName, info.Username, info.BusinessName} {
		if name := strings.TrimSpace(v); name != "" {
			return name
		}
	}
	return ""
}

// resolveMemberName resolves the joiner's public WhatsApp name across public
// contact profile fields, group participant metadata, and WhatsApp user info.
// Private address-book names (FullName/FirstName) are never used.
func (s *Service) resolveMemberName(ctx context.Context, joinJID types.JID, groupInfo *types.GroupInfo, nameHint string) string {
	if hint := strings.TrimSpace(nameHint); hint != "" {
		return hint
	}

	candidates := s.participantCandidates(ctx, joinJID, groupInfo)

	if s.client != nil && s.client.Store != nil && s.client.Store.Contacts != nil {
		for _, candidate := range candidates {
			info, err := s.client.Store.Contacts.GetContact(ctx, candidate)
			if err != nil {
				s.logger.Debug("get contact for welcome name", "user", candidate.String(), "error", err)
				continue
			}
			if name := publicContactName(info); name != "" {
				return name
			}
		}
	}

	if groupInfo != nil {
		for _, p := range groupInfo.Participants {
			if !sameParticipant(p, joinJID) {
				continue
			}
			for _, v := range []string{p.Username, p.DisplayName} {
				if name := strings.TrimSpace(v); name != "" {
					return name
				}
			}
		}
	}

	if s.client != nil {
		var pnCandidates []types.JID
		for _, c := range candidates {
			if c.Server == types.DefaultUserServer {
				pnCandidates = append(pnCandidates, c)
			}
		}
		if len(pnCandidates) > 0 {
			infoCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			users, err := s.client.GetUserInfo(infoCtx, pnCandidates)
			cancel()
			if err == nil {
				for _, c := range pnCandidates {
					if ui, ok := users[c]; ok {
						if ui.VerifiedName != nil && ui.VerifiedName.Details != nil {
							if vn := strings.TrimSpace(ui.VerifiedName.Details.GetVerifiedName()); vn != "" {
								return vn
							}
						}
						if un := strings.TrimSpace(ui.Username); un != "" {
							return un
						}
					}
				}
			}
		}
	}

	s.logger.Debug("display name unavailable for welcome; using fallback", "user", joinJID.String())
	return fallbackMemberName
}

func (s *Service) participantCandidates(ctx context.Context, joinJID types.JID, groupInfo *types.GroupInfo) []types.JID {
	var raw []types.JID
	add := func(j types.JID) {
		j = j.ToNonAD()
		if !j.IsEmpty() {
			raw = append(raw, j)
		}
	}

	// Prefer group participant entries first so PN/LID pairs are included together.
	if groupInfo != nil {
		for _, p := range groupInfo.Participants {
			if sameParticipant(p, joinJID) {
				add(p.PhoneNumber)
				add(p.JID)
				add(p.LID)
			}
		}
	}

	base := joinJID.ToNonAD()
	if base.Server == types.HiddenUserServer {
		if s.client != nil && s.client.Store != nil && s.client.Store.LIDs != nil {
			if pn, err := s.client.Store.LIDs.GetPNForLID(ctx, base); err == nil && !pn.IsEmpty() {
				add(pn)
			}
		}
		add(base)
	} else {
		add(base)
		if s.client != nil && s.client.Store != nil && s.client.Store.LIDs != nil {
			if lid, err := s.client.Store.LIDs.GetLIDForPN(ctx, base); err == nil && !lid.IsEmpty() {
				add(lid)
			}
		}
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]types.JID, 0, len(raw))
	for _, j := range raw {
		k := j.String()
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, j)
	}
	return out
}

// resolveMentionJID returns the MentionedJID value and the corresponding @<user>
// token expected in message text so WhatsApp creates a live clickable mention.
func (s *Service) resolveMentionJID(ctx context.Context, joinJID types.JID, groupInfo *types.GroupInfo) (string, string) {
	if groupInfo != nil {
		for _, p := range groupInfo.Participants {
			if sameParticipant(p, joinJID) && !p.JID.IsEmpty() {
				j := p.JID.ToNonAD()
				return j.String(), j.User
			}
		}
	}
	jid := joinJID.ToNonAD()
	if jid.Server == types.HiddenUserServer && s.client != nil && s.client.Store != nil && s.client.Store.LIDs != nil {
		if pn, err := s.client.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			jid = pn.ToNonAD()
		}
	}
	return jid.String(), jid.User
}

func sameParticipant(p types.GroupParticipant, jid types.JID) bool {
	j := jid.ToNonAD()
	if j.IsEmpty() {
		return false
	}
	return p.JID.ToNonAD() == j || p.LID.ToNonAD() == j || p.PhoneNumber.ToNonAD() == j
}

func (s *Service) fetchGroupInfo(ctx context.Context, groupJID types.JID) *types.GroupInfo {
	info, err := s.client.GetGroupInfo(ctx, groupJID)
	if err != nil {
		s.logger.Debug("get group info for welcome failed", "group", groupJID.String(), "error", err)
		return nil
	}
	return info
}

func groupNameFrom(info *types.GroupInfo, evt *events.GroupInfo) string {
	if info != nil && strings.TrimSpace(info.Name) != "" {
		return info.Name
	}
	if evt != nil && evt.Name != nil && strings.TrimSpace(evt.Name.Name) != "" {
		return evt.Name.Name
	}
	return fallbackGroupName
}

func memberCountFrom(info *types.GroupInfo) int {
	if info == nil {
		return 0
	}
	if len(info.Participants) > 0 {
		return len(info.Participants)
	}
	return info.ParticipantCount
}

func (s *Service) getGroupIcon(ctx context.Context, groupJID types.JID, groupInfo *types.GroupInfo) image.Image {
	isCommunity := groupInfo != nil && groupInfo.IsParent
	return s.getProfileImage(ctx, []types.JID{groupJID.ToNonAD()}, types.EmptyJID, isCommunity)
}

func (s *Service) getMemberAvatar(ctx context.Context, groupJID, joinJID types.JID, groupInfo *types.GroupInfo) image.Image {
	candidates := s.participantCandidates(ctx, joinJID, groupInfo)
	return s.getProfileImage(ctx, candidates, groupJID.ToNonAD(), false)
}

func (s *Service) getProfileImage(ctx context.Context, candidates []types.JID, commonGID types.JID, isCommunity bool) image.Image {
	now := time.Now()
	for _, target := range candidates {
		if target.IsEmpty() {
			continue
		}
		key := target.String()

		s.avatarMu.Lock()
		cached, hasCached := s.avatarCache[key]
		if hasCached && !now.Before(cached.expiresAt) {
			delete(s.avatarCache, key)
			hasCached = false
			cached = avatarEntry{}
		}
		s.avatarMu.Unlock()

		params := &whatsmeow.GetProfilePictureParams{
			Preview:     false,
			ExistingID:  cached.id,
			IsCommunity: isCommunity,
		}
		if !commonGID.IsEmpty() && !isCommunity {
			params.CommonGID = commonGID
		}

		pic, err := s.client.GetProfilePictureInfo(ctx, target, params)
		if err != nil && !isPermanentPicErr(err) {
			// Retry with preview image if full-resolution lookup failed transiently.
			previewParams := *params
			previewParams.Preview = true
			if p2, err2 := s.client.GetProfilePictureInfo(ctx, target, &previewParams); err2 == nil {
				pic, err = p2, nil
			}
		}

		if err != nil {
			s.logger.Debug("profile picture lookup failed", "target", key, "error", err)
			if isPermanentPicErr(err) {
				s.deleteAvatarCache(key)
				continue
			}
			if hasCached && cached.img != nil {
				return cached.img
			}
			continue
		}

		if pic == nil {
			// Unchanged since cached.id.
			if hasCached && cached.img != nil {
				return cached.img
			}
			continue
		}
		if pic.URL == "" {
			// Picture removed or empty.
			s.deleteAvatarCache(key)
			continue
		}

		data, err := s.downloadAvatar(ctx, pic.URL)
		if err != nil {
			s.logger.Warn("profile picture download failed", "target", key, "error", err)
			if hasCached && cached.img != nil {
				return cached.img
			}
			continue
		}
		decoded, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			s.logger.Warn("profile picture decode failed", "target", key, "error", err)
			continue
		}

		s.putAvatarCache(key, avatarEntry{
			id:        pic.ID,
			img:       decoded,
			expiresAt: now.Add(avatarCacheTTL),
		}, now)
		return decoded
	}
	return nil
}

func isPermanentPicErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "item-not-found") || strings.Contains(low, "not-authorized") || strings.Contains(low, "hidden")
}

func (s *Service) deleteAvatarCache(key string) {
	s.avatarMu.Lock()
	delete(s.avatarCache, key)
	s.avatarMu.Unlock()
}

func (s *Service) putAvatarCache(key string, entry avatarEntry, now time.Time) {
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	if s.avatarCache == nil {
		s.avatarCache = make(map[string]avatarEntry)
	}
	for k, v := range s.avatarCache {
		if !now.Before(v.expiresAt) {
			delete(s.avatarCache, k)
		}
	}
	if len(s.avatarCache) >= avatarCacheMaxEntries {
		clear(s.avatarCache)
	}
	s.avatarCache[key] = entry
}

func (s *Service) downloadAvatar(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("avatar fetch status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

func (s *Service) isSelf(jid types.JID) bool {
	if s.client == nil || s.client.Store == nil {
		return false
	}
	target := jid.ToNonAD()
	if target.IsEmpty() {
		return false
	}
	if s.client.Store.ID != nil && target == s.client.Store.ID.ToNonAD() {
		return true
	}
	if lid := s.client.Store.GetLID(); !lid.IsEmpty() && target == lid.ToNonAD() {
		return true
	}
	return false
}

func (s *Service) isDuplicateJoin(evt *events.GroupInfo) bool {
	if evt == nil {
		return false
	}
	return s.isDuplicateEvent("join", evt.JID, evt.Join, evt.Timestamp)
}

func (s *Service) isDuplicateEvent(kind string, groupJID types.JID, users []types.JID, ts time.Time) bool {
	key := eventKey(kind, groupJID, users, ts)
	now := time.Now()

	s.seenMu.Lock()
	defer s.seenMu.Unlock()

	if last, ok := s.seen[key]; ok && now.Sub(last) < joinDedupWindow {
		return true
	}
	s.seen[key] = now
	for k, t := range s.seen {
		if now.Sub(t) >= joinDedupWindow {
			delete(s.seen, k)
		}
	}
	return false
}

func eventKey(kind string, groupJID types.JID, users []types.JID, ts time.Time) string {
	ids := make([]string, 0, len(users))
	for _, j := range users {
		ids = append(ids, j.ToNonAD().String())
	}
	sort.Strings(ids)
	return kind + "|" + groupJID.String() + "|" + strings.Join(ids, ",") + "|" + ts.UTC().Format(time.RFC3339)
}

// joinNotifyHint extracts the joiner's live PushName from evt.Notify strictly
// for self/invite-link joins so an admin's Notify name is never attributed to
// an added member.
func joinNotifyHint(evt *events.GroupInfo, joinJID types.JID) string {
	if evt == nil || len(evt.Join) != 1 {
		return ""
	}
	notify := strings.TrimSpace(evt.Notify)
	if notify == "" || strings.EqualFold(notify, "invite") {
		return ""
	}
	hasLetter := false
	for _, r := range notify {
		if unicode.IsLetter(r) {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return ""
	}

	target := joinJID.ToNonAD()
	if target.IsEmpty() {
		return ""
	}
	noSender := (evt.Sender == nil || evt.Sender.IsEmpty()) && (evt.SenderPN == nil || evt.SenderPN.IsEmpty())
	selfSender := evt.Sender != nil && evt.Sender.ToNonAD() == target
	selfSenderPN := evt.SenderPN != nil && evt.SenderPN.ToNonAD() == target
	if noSender || selfSender || selfSenderPN {
		return notify
	}
	return ""
}
