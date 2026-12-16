package whatsapp

import (
	"context"
	"strings"
	"sync"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const (
	viewOnceCacheLimit = 1000
	viewOnceCacheTTL   = 86400
)

type viewOnceCache struct {
	mu           sync.RWMutex
	entries      map[string][]byte
	order        []string
	unavail      map[string]struct{}
	unavailOrder []string
}

func newViewOnceCache() *viewOnceCache {
	return &viewOnceCache{
		entries: make(map[string][]byte),
		unavail: make(map[string]struct{}),
	}
}

func viewOnceCacheKeys(chatJID, chatAlt, messageID string) []string {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return nil
	}
	var keys []string
	seen := make(map[string]struct{}, 3)
	add := func(k string) {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	if c := strings.TrimSpace(chatJID); c != "" {
		add("msg:" + c + ":" + messageID)
	}
	if alt := strings.TrimSpace(chatAlt); alt != "" {
		add("msg:" + alt + ":" + messageID)
	}
	add("id:" + messageID)
	return keys
}

func (c *viewOnceCache) Remember(ctx context.Context, store command.ModerationStore, chatJID, chatAlt, messageID string, msg *waE2E.Message, isViewOnce bool) {
	if c == nil || msg == nil || (!isViewOnce && !hasViewOnceWrapper(msg)) {
		return
	}
	unwrapped := unwrapMessage(msg, 0)
	if unwrapped == nil {
		return
	}
	cloned, ok := proto.Clone(unwrapped).(*waE2E.Message)
	if !ok || cloned == nil {
		return
	}
	// Strip outer quoted chains to keep cached view-once credentials under 1 KiB.
	cloned = StripQuotedContext(cloned)
	if !hasRememberableViewOnceContent(cloned) {
		return
	}
	raw, err := proto.Marshal(cloned)
	if err != nil || len(raw) == 0 {
		return
	}

	keys := viewOnceCacheKeys(chatJID, chatAlt, messageID)
	if len(keys) == 0 {
		return
	}
	for _, key := range keys {
		c.putMemory(key, raw)
	}
	if store != nil {
		cp := append([]byte(nil), raw...)
		keysCopy := append([]string(nil), keys...)
		go func() {
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			for _, key := range keysCopy {
				_ = store.SaveStage(saveCtx, "vocache:"+key, command.StagedMedia{
					Kind:     command.MediaImage,
					MIMEType: "application/x-protobuf",
					Data:     cp,
				}, viewOnceCacheTTL)
				_ = store.ClearStage(saveCtx, "vounavail:"+key)
			}
		}()
	}
}

func (c *viewOnceCache) MarkUnavailable(ctx context.Context, store command.ModerationStore, chatJID, chatAlt, messageID string) {
	if c == nil {
		return
	}
	keys := viewOnceCacheKeys(chatJID, chatAlt, messageID)
	if len(keys) == 0 {
		return
	}
	for _, key := range keys {
		c.putUnavailableMemory(key)
	}
	if store != nil {
		keysCopy := append([]string(nil), keys...)
		go func() {
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			for _, key := range keysCopy {
				_ = store.SaveStage(saveCtx, "vounavail:"+key, command.StagedMedia{
					Kind:     command.MediaImage,
					MIMEType: "application/octet-stream",
					Data:     []byte{1},
				}, viewOnceCacheTTL)
			}
		}()
	}
}

func (c *viewOnceCache) WasUnavailable(ctx context.Context, store command.ModerationStore, chatJID, chatAlt, messageID string) bool {
	if c == nil {
		return false
	}
	for _, key := range viewOnceCacheKeys(chatJID, chatAlt, messageID) {
		if c.hasUnavailableMemory(key) {
			return true
		}
		if store != nil {
			if staged, ok, err := store.LoadStage(ctx, "vounavail:"+key); err == nil && ok && len(staged.Data) > 0 {
				c.putUnavailableMemory(key)
				return true
			}
		}
	}
	return false
}

func (c *viewOnceCache) Lookup(ctx context.Context, store command.ModerationStore, chatJID, chatAlt, messageID string) (*waE2E.Message, bool) {
	if c == nil {
		return nil, false
	}
	for _, key := range viewOnceCacheKeys(chatJID, chatAlt, messageID) {
		if raw := c.getMemory(key); len(raw) > 0 {
			if msg := decodeCachedViewOnce(raw); msg != nil {
				return msg, true
			}
		}
		if store != nil {
			if staged, ok, err := store.LoadStage(ctx, "vocache:"+key); err == nil && ok && len(staged.Data) > 0 {
				if msg := decodeCachedViewOnce(staged.Data); msg != nil {
					c.putMemory(key, staged.Data)
					return msg, true
				}
			}
		}
	}
	return nil, false
}

func (c *viewOnceCache) putMemory(key string, raw []byte) {
	cp := append([]byte(nil), raw...)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
		for len(c.order) > viewOnceCacheLimit {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.entries, oldest)
		}
	}
	c.entries[key] = cp
	delete(c.unavail, key)
}

func (c *viewOnceCache) putUnavailableMemory(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, hasCached := c.entries[key]; hasCached {
		return
	}
	if c.unavail == nil {
		c.unavail = make(map[string]struct{})
	}
	if _, exists := c.unavail[key]; !exists {
		c.unavailOrder = append(c.unavailOrder, key)
		for len(c.unavailOrder) > viewOnceCacheLimit {
			oldest := c.unavailOrder[0]
			c.unavailOrder = c.unavailOrder[1:]
			delete(c.unavail, oldest)
		}
	}
	c.unavail[key] = struct{}{}
}

func (c *viewOnceCache) hasUnavailableMemory(key string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.unavail[key]
	return ok
}

func (c *viewOnceCache) getMemory(key string) []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	raw := c.entries[key]
	if len(raw) == 0 {
		return nil
	}
	return append([]byte(nil), raw...)
}

func hasRememberableViewOnceContent(msg *waE2E.Message) bool {
	if msg == nil {
		return false
	}
	if media, _, _ := findMedia(msg); media != nil {
		if _, downloadable := normalizeDownloadableMedia(media); downloadable {
			return true
		}
	}
	return strings.TrimSpace(extractText(msg)) != ""
}

func decodeCachedViewOnce(raw []byte) *waE2E.Message {
	var msg waE2E.Message
	if err := proto.Unmarshal(raw, &msg); err != nil {
		return nil
	}
	if !hasRememberableViewOnceContent(&msg) {
		return nil
	}
	return &msg
}
