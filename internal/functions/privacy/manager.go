package privacy

import (
	"container/list"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

const (
	SettingAntiDeleteTarget = "privacy_antidelete_target"
	SettingAutoVVTarget     = "privacy_autovv_target"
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
	AutoVVTarget     string   `json:"autovv_target"`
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
	out.AutoStatusEmojis = append([]string(nil), m.cfg.AutoStatusEmojis...)
	return out
}

// ResetForTest resets runtime config to defaults (for tests).
func (m *Manager) ResetForTest() {
	m.mu.Lock()
	m.cfg = Config{
		AntiDeleteTarget: "off",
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
	if v := readSetting(SettingAutoVVTarget); v != "" {
		if norm, err := NormalizeTarget(v, false); err == nil {
			m.cfg.AutoVVTarget = norm
		}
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
