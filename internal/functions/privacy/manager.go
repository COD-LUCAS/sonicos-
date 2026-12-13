package privacy

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

const (
	SettingAntiDeleteTarget = "privacy_antidelete_target"
	SettingAntiDeleteChats  = "privacy_antidelete_chats"
	SettingAntiEditTarget   = "privacy_antiedit_target"
	SettingAntiEditChats    = "privacy_antiedit_chats"
	SettingAntiCallEnabled  = "privacy_anticall_enabled"
	SettingAntiCallMessage  = "privacy_anticall_message"
	SettingAutoVVTarget     = "privacy_autovv_target"
	SettingAutoVVChats      = "privacy_autovv_chats"
	SettingAutoStatusView   = "privacy_autostatus_view"
	SettingAutoStatusLike   = "privacy_autostatus_like"
	SettingAutoStatusEmojis = "privacy_autostatus_emojis"

	maxCacheEntries      = 1500
	maxCacheMediaBytes   = 64 << 20 // 64 MiB global cap across cached media payloads
	maxSingleMediaBytes  = 12 << 20 // 12 MiB cap per individual cached attachment
	cacheEntryTTL        = 24 * time.Hour
	botRevokeSuppressTTL = 3 * time.Minute
	revokeDedupeTTL      = 5 * time.Minute
)

var defaultStatusEmojis = []string{"❤️", "🔥", "👏", "😍"}

// Config stores runtime privacy & status automation flags. Every toggle defaults OFF.
type Config struct {
	AntiDeleteTarget string   `json:"antidelete_target"`
	AntiDeleteChats  []string `json:"antidelete_chats,omitempty"`
	AntiEditTarget   string   `json:"antiedit_target"`
	AntiEditChats    []string `json:"antiedit_chats,omitempty"`
	AntiCallEnabled  bool     `json:"anticall_enabled"`
	AntiCallMessage  string   `json:"anticall_message,omitempty"`
	AutoVVTarget     string   `json:"autovv_target"`
	AutoVVChats      []string `json:"autovv_chats,omitempty"`
	AutoStatusView   bool     `json:"autostatus_view"`
	AutoStatusLike   bool     `json:"autostatus_like"`
	AutoStatusEmojis []string `json:"autostatus_emojis"`
}

// CachedMessage retains minimal content and media bytes needed to recover a deleted message.
type CachedMessage struct {
	ChatJID         string
	MessageID       string
	SenderJID       string
	SenderName      string
	Group           bool
	FromMe          bool
	Text            string
	MediaKind       command.MediaKind
	MediaMIMEType   string
	MediaData       []byte
	StickerAnimated bool
	Timestamp       time.Time
	CachedAt        time.Time
}

// MessageCache is a bounded, TTL-evicted ring cache for anti-delete recovery.
type MessageCache struct {
	mu              sync.Mutex
	ll              *list.List
	items           map[string]*list.Element
	totalMediaBytes int
	botRevoked      map[string]time.Time
	revokesSeen     map[string]time.Time
	now             func() time.Time
}

// NewMessageCache constructs a bounded in-memory message cache.
func NewMessageCache() *MessageCache {
	return &MessageCache{
		ll:          list.New(),
		items:       make(map[string]*list.Element),
		botRevoked:  make(map[string]time.Time),
		revokesSeen: make(map[string]time.Time),
		now:         time.Now,
	}
}

func msgKey(chatJID, messageID string) string {
	return strings.TrimSpace(chatJID) + "|" + strings.TrimSpace(messageID)
}

func (c *MessageCache) pruneExpiredLocked(now time.Time) {
	cutoff := now.Add(-cacheEntryTTL)
	for {
		back := c.ll.Back()
		if back == nil {
			break
		}
		entry := back.Value.(*CachedMessage)
		if entry.CachedAt.After(cutoff) {
			break
		}
		c.removeElementLocked(back)
	}
	for k, exp := range c.botRevoked {
		if now.After(exp) {
			delete(c.botRevoked, k)
		}
	}
	for k, exp := range c.revokesSeen {
		if now.After(exp) {
			delete(c.revokesSeen, k)
		}
	}
}

func (c *MessageCache) removeElementLocked(elem *list.Element) {
	entry := elem.Value.(*CachedMessage)
	c.ll.Remove(elem)
	delete(c.items, msgKey(entry.ChatJID, entry.MessageID))
	c.totalMediaBytes -= len(entry.MediaData)
	if c.totalMediaBytes < 0 {
		c.totalMediaBytes = 0
	}
}

// Put stores or updates an inbound message entry while enforcing count and memory bounds.
func (c *MessageCache) Put(entry CachedMessage) {
	key := msgKey(entry.ChatJID, entry.MessageID)
	if entry.ChatJID == "" || entry.MessageID == "" {
		return
	}
	if len(entry.MediaData) > maxSingleMediaBytes {
		entry.MediaData = nil
	} else if len(entry.MediaData) > 0 {
		copied := make([]byte, len(entry.MediaData))
		copy(copied, entry.MediaData)
		entry.MediaData = copied
	}
	now := c.now()
	if entry.CachedAt.IsZero() {
		entry.CachedAt = now
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)

	if existing, ok := c.items[key]; ok {
		c.removeElementLocked(existing)
	}

	for c.ll.Len() >= maxCacheEntries || (len(entry.MediaData) > 0 && c.totalMediaBytes+len(entry.MediaData) > maxCacheMediaBytes && c.ll.Len() > 0) {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeElementLocked(back)
	}

	elem := c.ll.PushFront(&entry)
	c.items[key] = elem
	c.totalMediaBytes += len(entry.MediaData)
}

// Pop removes and returns a cached entry if present and still within TTL.
func (c *MessageCache) Pop(chatJID, messageID string) (CachedMessage, bool) {
	key := msgKey(chatJID, messageID)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)

	elem, ok := c.items[key]
	if !ok {
		return CachedMessage{}, false
	}
	entry := *elem.Value.(*CachedMessage)
	c.removeElementLocked(elem)
	if now.Sub(entry.CachedAt) > cacheEntryTTL {
		return CachedMessage{}, false
	}
	return entry, true
}

// Peek returns a cached entry without removing it from the ring cache.
func (c *MessageCache) Peek(chatJID, messageID string) (CachedMessage, bool) {
	key := msgKey(chatJID, messageID)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)

	elem, ok := c.items[key]
	if !ok {
		return CachedMessage{}, false
	}
	entry := *elem.Value.(*CachedMessage)
	if now.Sub(entry.CachedAt) > cacheEntryTTL {
		c.removeElementLocked(elem)
		return CachedMessage{}, false
	}
	return entry, true
}

// UpdateText replaces the cached text for an existing message while returning
// its prior snapshot so consecutive edits display the true before/after diff.
func (c *MessageCache) UpdateText(chatJID, messageID, newText string) (CachedMessage, bool) {
	key := msgKey(chatJID, messageID)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)

	elem, ok := c.items[key]
	if !ok {
		return CachedMessage{}, false
	}
	ptr := elem.Value.(*CachedMessage)
	if now.Sub(ptr.CachedAt) > cacheEntryTTL {
		c.removeElementLocked(elem)
		return CachedMessage{}, false
	}
	prev := *ptr
	ptr.Text = newText
	c.ll.MoveToFront(elem)
	return prev, true
}

// MarkBotRevoked records a message deleted intentionally by Sonicos so anti-delete ignores it.
func (c *MessageCache) MarkBotRevoked(chatJID, messageID string) {
	key := msgKey(chatJID, messageID)
	if chatJID == "" || messageID == "" {
		return
	}
	now := c.now()
	c.mu.Lock()
	c.botRevoked[key] = now.Add(botRevokeSuppressTTL)
	if elem, ok := c.items[key]; ok {
		c.removeElementLocked(elem)
	}
	c.mu.Unlock()
}

// IsBotRevoked reports whether Sonicos itself deleted that message recently.
func (c *MessageCache) IsBotRevoked(chatJID, messageID string) bool {
	key := msgKey(chatJID, messageID)
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.botRevoked[key]
	if !ok {
		return false
	}
	if now.After(exp) {
		delete(c.botRevoked, key)
		return false
	}
	return true
}

// TryMarkRevokeHandled returns true the first time a revoke event for (chat, messageID) is seen.
func (c *MessageCache) TryMarkRevokeHandled(chatJID, messageID string) bool {
	key := msgKey(chatJID, messageID)
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneExpiredLocked(now)
	if exp, ok := c.revokesSeen[key]; ok && now.Before(exp) {
		return false
	}
	c.revokesSeen[key] = now.Add(revokeDedupeTTL)
	return true
}

// Len reports the number of currently cached messages.
func (c *MessageCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// MediaBytes reports the current RAM used by cached media bytes.
func (c *MessageCache) MediaBytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.totalMediaBytes
}

// Manager owns persisted privacy/status settings and the shared anti-delete cache.
type Manager struct {
	mu    sync.RWMutex
	cfg   Config
	cache *MessageCache
}

var defaultManager = NewManager()

// NewManager creates an isolated Manager with all features defaulting to OFF.
func NewManager() *Manager {
	return &Manager{
		cfg: Config{
			AntiDeleteTarget: "off",
			AntiEditTarget:   "off",
			AutoVVTarget:     "off",
			AutoStatusEmojis: append([]string(nil), defaultStatusEmojis...),
		},
		cache: NewMessageCache(),
	}
}

// Default returns the process-wide privacy manager.
func Default() *Manager { return defaultManager }

// LoadFromStore loads persisted privacy & auto-status configuration onto the default manager.
func LoadFromStore(ctx context.Context, store command.ModerationStore) {
	defaultManager.LoadFromStore(ctx, store)
}

// Cache returns the bounded anti-delete ring cache.
func (m *Manager) Cache() *MessageCache { return m.cache }

// Config returns a safe copy of current settings.
func (m *Manager) Config() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.cfg
	out.AntiDeleteChats = append([]string(nil), m.cfg.AntiDeleteChats...)
	out.AntiEditChats = append([]string(nil), m.cfg.AntiEditChats...)
	out.AutoVVChats = append([]string(nil), m.cfg.AutoVVChats...)
	out.AutoStatusEmojis = append([]string(nil), m.cfg.AutoStatusEmojis...)
	return out
}

// ResetForTest resets runtime config to defaults (for tests).
func (m *Manager) ResetForTest() {
	m.mu.Lock()
	m.cfg = Config{
		AntiDeleteTarget: "off",
		AntiEditTarget:   "off",
		AutoVVTarget:     "off",
		AutoStatusEmojis: append([]string(nil), defaultStatusEmojis...),
	}
	m.mu.Unlock()
	m.cache = NewMessageCache()
}

// NormalizeTarget validates and normalizes an anti-delete or auto-vv target string.
func NormalizeTarget(raw string, allowChat bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	low := strings.ToLower(trimmed)
	switch low {
	case "", "off", "disable", "disabled", "false", "0":
		return "off", nil
	case "owner", "pm", "dm", "on", "enable", "true":
		return "owner", nil
	case "chat", "group", "same":
		if !allowChat {
			return "", fmt.Errorf("target %q is not supported here (use off, owner, or a JID)", raw)
		}
		return "chat", nil
	default:
		if strings.Contains(trimmed, "@") {
			return trimmed, nil
		}
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, trimmed)
		if len(digits) >= 7 {
			return digits + "@s.whatsapp.net", nil
		}
		return "", fmt.Errorf("invalid target %q (use off, owner, chat, or a JID)", raw)
	}
}

// LoadFromStore reads persisted settings from SQLStore.
func (m *Manager) LoadFromStore(ctx context.Context, store command.ModerationStore) {
	if store == nil {
		return
	}
	readSetting := func(key string) string {
		val, ok, err := store.GetBotSetting(ctx, key)
		if err != nil || !ok {
			return ""
		}
		return strings.TrimSpace(val)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if v := readSetting(SettingAntiDeleteTarget); v != "" {
		if norm, err := NormalizeTarget(v, true); err == nil {
			m.cfg.AntiDeleteTarget = norm
		}
	}
	if v := readSetting(SettingAntiDeleteChats); v != "" {
		m.cfg.AntiDeleteChats = parseChatList(v)
	}
	if v := readSetting(SettingAntiEditTarget); v != "" {
		if norm, err := NormalizeTarget(v, true); err == nil {
			m.cfg.AntiEditTarget = norm
		}
	}
	if v := readSetting(SettingAntiEditChats); v != "" {
		m.cfg.AntiEditChats = parseChatList(v)
	}
	if v := readSetting(SettingAntiCallEnabled); v != "" {
		m.cfg.AntiCallEnabled = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "on")
	}
	if v := readSetting(SettingAntiCallMessage); v != "" {
		m.cfg.AntiCallMessage = v
	}
	if v := readSetting(SettingAutoVVTarget); v != "" {
		if norm, err := NormalizeTarget(v, false); err == nil {
			m.cfg.AutoVVTarget = norm
		}
	}
	if v := readSetting(SettingAutoVVChats); v != "" {
		m.cfg.AutoVVChats = parseChatList(v)
	}
	if v := readSetting(SettingAutoStatusView); v != "" {
		m.cfg.AutoStatusView = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "on")
	}
	if v := readSetting(SettingAutoStatusLike); v != "" {
		m.cfg.AutoStatusLike = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "on")
	}
	if v := readSetting(SettingAutoStatusEmojis); v != "" {
		if emojis := ParseEmojiList(v); len(emojis) > 0 {
			m.cfg.AutoStatusEmojis = emojis
		}
	}
}

// SetAntiDeleteTarget sets and persists the anti-delete target ("off", "owner", "chat", or explicit JID).
func (m *Manager) SetAntiDeleteTarget(ctx context.Context, store command.ModerationStore, target string) (string, error) {
	norm, err := NormalizeTarget(target, true)
	if err != nil {
		return "", err
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAntiDeleteTarget, norm); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	m.cfg.AntiDeleteTarget = norm
	m.mu.Unlock()
	return norm, nil
}

// SetAutoVVTarget sets and persists auto-view-once target ("off", "owner", or explicit JID).
func (m *Manager) SetAutoVVTarget(ctx context.Context, store command.ModerationStore, target string) (string, error) {
	norm, err := NormalizeTarget(target, false)
	if err != nil {
		return "", err
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAutoVVTarget, norm); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	m.cfg.AutoVVTarget = norm
	m.mu.Unlock()
	return norm, nil
}

// IsAntiDeleteChatEnabled reports whether any of chatIDs is explicitly scoped for anti-delete.
func (m *Manager) IsAntiDeleteChatEnabled(chatIDs ...string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return hasAnyChatID(m.cfg.AntiDeleteChats, chatIDs...)
}

// IsAutoVVChatEnabled reports whether any of chatIDs is explicitly scoped for auto-vv.
func (m *Manager) IsAutoVVChatEnabled(chatIDs ...string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return hasAnyChatID(m.cfg.AutoVVChats, chatIDs...)
}

// ResolveAntiDeleteTarget returns the anti-delete destination for the given chat identifiers.
// Per-chat "here" entries take precedence and forward only within that chat; otherwise the
// global target ("owner", "chat", explicit JID, or "off") applies.
func (m *Manager) ResolveAntiDeleteTarget(chatIDs ...string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return resolveScopedOrGlobal(m.cfg.AntiDeleteTarget, m.cfg.AntiDeleteChats, chatIDs...)
}

// ResolveAutoVVTarget returns the auto-view-once destination for the given chat identifiers.
// Per-chat "here" entries take precedence and forward only within that chat; otherwise the
// global target ("owner", explicit JID, or "off") applies.
func (m *Manager) ResolveAutoVVTarget(chatIDs ...string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return resolveScopedOrGlobal(m.cfg.AutoVVTarget, m.cfg.AutoVVChats, chatIDs...)
}

// EnableAntiDeleteChat scopes anti-delete to the given chat identifiers.
func (m *Manager) EnableAntiDeleteChat(ctx context.Context, store command.ModerationStore, chatIDs ...string) error {
	return m.updateScopedChats(ctx, store, SettingAntiDeleteChats, &m.cfg.AntiDeleteChats, true, chatIDs...)
}

// DisableAntiDeleteChat removes the given chat identifiers from scoped anti-delete.
func (m *Manager) DisableAntiDeleteChat(ctx context.Context, store command.ModerationStore, chatIDs ...string) (bool, error) {
	return m.removeScopedChats(ctx, store, SettingAntiDeleteChats, &m.cfg.AntiDeleteChats, chatIDs...)
}

// ClearAntiDeleteChats removes all per-chat anti-delete entries.
func (m *Manager) ClearAntiDeleteChats(ctx context.Context, store command.ModerationStore) error {
	return m.clearScopedChats(ctx, store, SettingAntiDeleteChats, &m.cfg.AntiDeleteChats)
}

// SetAntiEditTarget sets and persists the anti-edit target ("off", "owner", "chat", or explicit JID).
func (m *Manager) SetAntiEditTarget(ctx context.Context, store command.ModerationStore, target string) (string, error) {
	norm, err := NormalizeTarget(target, true)
	if err != nil {
		return "", err
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAntiEditTarget, norm); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	m.cfg.AntiEditTarget = norm
	m.mu.Unlock()
	return norm, nil
}

// IsAntiEditChatEnabled reports whether any of chatIDs is explicitly scoped for anti-edit.
func (m *Manager) IsAntiEditChatEnabled(chatIDs ...string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return hasAnyChatID(m.cfg.AntiEditChats, chatIDs...)
}

// ResolveAntiEditTarget returns the anti-edit destination for the given chat identifiers.
func (m *Manager) ResolveAntiEditTarget(chatIDs ...string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return resolveScopedOrGlobal(m.cfg.AntiEditTarget, m.cfg.AntiEditChats, chatIDs...)
}

// EnableAntiEditChat scopes anti-edit to the given chat identifiers.
func (m *Manager) EnableAntiEditChat(ctx context.Context, store command.ModerationStore, chatIDs ...string) error {
	return m.updateScopedChats(ctx, store, SettingAntiEditChats, &m.cfg.AntiEditChats, true, chatIDs...)
}

// DisableAntiEditChat removes the given chat identifiers from scoped anti-edit.
func (m *Manager) DisableAntiEditChat(ctx context.Context, store command.ModerationStore, chatIDs ...string) (bool, error) {
	return m.removeScopedChats(ctx, store, SettingAntiEditChats, &m.cfg.AntiEditChats, chatIDs...)
}

// ClearAntiEditChats removes all per-chat anti-edit entries.
func (m *Manager) ClearAntiEditChats(ctx context.Context, store command.ModerationStore) error {
	return m.clearScopedChats(ctx, store, SettingAntiEditChats, &m.cfg.AntiEditChats)
}

// SetAntiCallEnabled toggles and persists call auto-rejection.
func (m *Manager) SetAntiCallEnabled(ctx context.Context, store command.ModerationStore, enabled bool) error {
	val := "0"
	if enabled {
		val = "1"
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAntiCallEnabled, val); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.cfg.AntiCallEnabled = enabled
	m.mu.Unlock()
	return nil
}

// SetAntiCallMessage sets and persists the optional auto-reply sent when rejecting a call.
func (m *Manager) SetAntiCallMessage(ctx context.Context, store command.ModerationStore, msg string) error {
	msg = strings.TrimSpace(msg)
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAntiCallMessage, msg); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.cfg.AntiCallMessage = msg
	m.mu.Unlock()
	return nil
}

// EnableAutoVVChat scopes auto-view-once to the given chat identifiers.
func (m *Manager) EnableAutoVVChat(ctx context.Context, store command.ModerationStore, chatIDs ...string) error {
	return m.updateScopedChats(ctx, store, SettingAutoVVChats, &m.cfg.AutoVVChats, true, chatIDs...)
}

// DisableAutoVVChat removes the given chat identifiers from scoped auto-view-once.
func (m *Manager) DisableAutoVVChat(ctx context.Context, store command.ModerationStore, chatIDs ...string) (bool, error) {
	return m.removeScopedChats(ctx, store, SettingAutoVVChats, &m.cfg.AutoVVChats, chatIDs...)
}

// ClearAutoVVChats removes all per-chat auto-view-once entries.
func (m *Manager) ClearAutoVVChats(ctx context.Context, store command.ModerationStore) error {
	return m.clearScopedChats(ctx, store, SettingAutoVVChats, &m.cfg.AutoVVChats)
}

func (m *Manager) updateScopedChats(ctx context.Context, store command.ModerationStore, settingKey string, target *[]string, add bool, chatIDs ...string) error {
	cleaned := cleanChatIDs(chatIDs)
	if len(cleaned) == 0 {
		return fmt.Errorf("missing chat JID")
	}
	m.mu.Lock()
	var updated []string
	if add {
		updated = addChatIDs(*target, cleaned...)
	} else {
		updated = removeChatIDs(*target, cleaned...)
	}
	m.mu.Unlock()

	if err := persistChatList(ctx, store, settingKey, updated); err != nil {
		return err
	}
	m.mu.Lock()
	*target = updated
	m.mu.Unlock()
	return nil
}

func (m *Manager) removeScopedChats(ctx context.Context, store command.ModerationStore, settingKey string, target *[]string, chatIDs ...string) (bool, error) {
	cleaned := cleanChatIDs(chatIDs)
	if len(cleaned) == 0 {
		return false, nil
	}
	m.mu.Lock()
	if !hasAnyChatID(*target, cleaned...) {
		m.mu.Unlock()
		return false, nil
	}
	updated := removeChatIDs(*target, cleaned...)
	m.mu.Unlock()

	if err := persistChatList(ctx, store, settingKey, updated); err != nil {
		return false, err
	}
	m.mu.Lock()
	*target = updated
	m.mu.Unlock()
	return true, nil
}

func (m *Manager) clearScopedChats(ctx context.Context, store command.ModerationStore, settingKey string, target *[]string) error {
	if err := persistChatList(ctx, store, settingKey, nil); err != nil {
		return err
	}
	m.mu.Lock()
	*target = nil
	m.mu.Unlock()
	return nil
}

func persistChatList(ctx context.Context, store command.ModerationStore, settingKey string, chats []string) error {
	if store == nil {
		return nil
	}
	if len(chats) == 0 {
		return store.SetBotSetting(ctx, settingKey, "[]")
	}
	encoded, err := json.Marshal(chats)
	if err != nil {
		return err
	}
	return store.SetBotSetting(ctx, settingKey, string(encoded))
}

func parseChatList(raw string) []string {
	var parsed []string
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		replaced := strings.ReplaceAll(raw, ",", " ")
		parsed = strings.Fields(replaced)
	}
	return cleanChatIDs(parsed)
}

func cleanChatIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	var out []string
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || !strings.Contains(id, "@") {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func addChatIDs(existing []string, ids ...string) []string {
	out := append([]string(nil), existing...)
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func removeChatIDs(existing []string, ids ...string) []string {
	var out []string
	for _, id := range existing {
		if !slices.Contains(ids, id) {
			out = append(out, id)
		}
	}
	return out
}

func hasAnyChatID(scoped []string, chatIDs ...string) bool {
	for _, id := range chatIDs {
		id = strings.TrimSpace(id)
		if id != "" && slices.Contains(scoped, id) {
			return true
		}
	}
	return false
}

func resolveScopedOrGlobal(global string, scoped []string, chatIDs ...string) string {
	var firstNonEmpty string
	matched := ""
	for _, raw := range chatIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if firstNonEmpty == "" {
			firstNonEmpty = id
		}
		if matched == "" && slices.Contains(scoped, id) {
			matched = id
		}
	}
	if matched != "" {
		if firstNonEmpty != "" {
			return firstNonEmpty
		}
		return matched
	}
	if global != "" {
		return global
	}
	return "off"
}

// SetAutoStatusView sets and persists status auto-viewing.
func (m *Manager) SetAutoStatusView(ctx context.Context, store command.ModerationStore, enabled bool) error {
	val := "0"
	if enabled {
		val = "1"
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAutoStatusView, val); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.cfg.AutoStatusView = enabled
	m.mu.Unlock()
	return nil
}

// SetAutoStatusLike sets and persists status auto-reaction.
func (m *Manager) SetAutoStatusLike(ctx context.Context, store command.ModerationStore, enabled bool) error {
	val := "0"
	if enabled {
		val = "1"
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAutoStatusLike, val); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.cfg.AutoStatusLike = enabled
	m.mu.Unlock()
	return nil
}

// SetAutoStatusEmojis updates and persists the pool of emojis for status likes.
func (m *Manager) SetAutoStatusEmojis(ctx context.Context, store command.ModerationStore, emojis []string) ([]string, error) {
	cleaned := cleanEmojiSlice(emojis)
	if len(cleaned) == 0 {
		cleaned = append([]string(nil), defaultStatusEmojis...)
	}
	if store != nil {
		if err := store.SetBotSetting(ctx, SettingAutoStatusEmojis, strings.Join(cleaned, ",")); err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	m.cfg.AutoStatusEmojis = cleaned
	m.mu.Unlock()
	return cleaned, nil
}

// ParseEmojiList splits comma- or space-separated emoji tokens into a deduplicated slice.
func ParseEmojiList(raw string) []string {
	replaced := strings.ReplaceAll(raw, ",", " ")
	return cleanEmojiSlice(strings.Fields(replaced))
}

func cleanEmojiSlice(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	var out []string
	for _, tok := range in {
		t := strings.TrimSpace(tok)
		if t == "" {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= 12 {
			break
		}
	}
	return out
}
