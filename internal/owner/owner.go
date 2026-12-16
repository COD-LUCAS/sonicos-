package owner

import (
	"strings"
	"sync"
)

const (
	ModePublic  = "public"
	ModePrivate = "private"
)

var (
	mu       sync.RWMutex
	owners   []string
	envSudos []string
	dbSudos  []string
	mode     = ModePublic
)

// Normalize extracts a canonical identifier from a JID or phone number.
// Phone-like inputs (+, -, spaces, parentheses) normalize to bare digits.
func Normalize(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, "@"); idx >= 0 {
		raw = raw[:idx]
	}
	if idx := strings.Index(raw, ":"); idx >= 0 {
		raw = raw[:idx]
	}
	digits := stripPhonePunct(raw)
	if digits != "" {
		return digits
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func stripPhonePunct(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c >= '0' && c <= '9':
			b.WriteByte(c)
		case c == '+' || c == '-' || c == ' ' || c == '(' || c == ')' || c == '.':
			continue
		default:
			return ""
		}
	}
	return b.String()
}

// ParseList splits and normalizes a comma-separated list of numbers/JIDs.
func ParseList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	return normalizeSlice(strings.Split(raw, ","))
}

func normalizeSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		norm := Normalize(item)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func Set(jids []string) {
	norm := normalizeSlice(jids)
	mu.Lock()
	owners = norm
	mu.Unlock()
}

func List() []string {
	mu.RLock()
	defer mu.RUnlock()
	return append([]string(nil), owners...)
}

func Configured() bool {
	return len(List()) > 0
}

// NormalizeMode validates and normalizes a bot access mode ("public" or "private").
func NormalizeMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ModePublic:
		return ModePublic, true
	case ModePrivate:
		return ModePrivate, true
	default:
		return "", false
	}
}

func Mode() string {
	mu.RLock()
	defer mu.RUnlock()
	if mode == ModePrivate {
		return ModePrivate
	}
	return ModePublic
}

func IsPrivate() bool {
	return Mode() == ModePrivate
}

func SetMode(m string) bool {
	norm, ok := NormalizeMode(m)
	if !ok {
		return false
	}
	mu.Lock()
	mode = norm
	mu.Unlock()
	return true
}

func SetEnvSudo(jids []string) {
	norm := normalizeSlice(jids)
	mu.Lock()
	envSudos = norm
	mu.Unlock()
}

func EnvSudoList() []string {
	mu.RLock()
	defer mu.RUnlock()
	return append([]string(nil), envSudos...)
}

func SetDynamicSudo(jids []string) {
	norm := normalizeSlice(jids)
	mu.Lock()
	dbSudos = norm
	mu.Unlock()
}

func DynamicSudoList() []string {
	mu.RLock()
	defer mu.RUnlock()
	return append([]string(nil), dbSudos...)
}

func SudoList() []string {
	mu.RLock()
	merged := make([]string, 0, len(envSudos)+len(dbSudos))
	merged = append(merged, envSudos...)
	merged = append(merged, dbSudos...)
	mu.RUnlock()
	return normalizeSlice(merged)
}

// AddDynamicSudo adds a normalized sudo entry if not already in the dynamic list.
func AddDynamicSudo(jid string) (bool, []string) {
	target := Normalize(jid)
	if target == "" {
		return false, DynamicSudoList()
	}
	mu.Lock()
	defer mu.Unlock()
	for _, existing := range dbSudos {
		if existing == target {
			return false, append([]string(nil), dbSudos...)
		}
	}
	dbSudos = append(append([]string(nil), dbSudos...), target)
	return true, append([]string(nil), dbSudos...)
}

// RemoveDynamicSudo removes a normalized sudo entry from the dynamic list.
// If the target is not in dbSudos but exists in envSudos, isEnvOnly is true.
func RemoveDynamicSudo(jid string) (removed bool, isEnvOnly bool, list []string) {
	target := Normalize(jid)
	if target == "" {
		return false, false, DynamicSudoList()
	}
	mu.Lock()
	defer mu.Unlock()
	idx := -1
	for i, existing := range dbSudos {
		if existing == target {
			idx = i
			break
		}
	}
	if idx >= 0 {
		next := make([]string, 0, len(dbSudos)-1)
		next = append(next, dbSudos[:idx]...)
		next = append(next, dbSudos[idx+1:]...)
		dbSudos = next
		return true, false, append([]string(nil), dbSudos...)
	}
	for _, envItem := range envSudos {
		if envItem == target {
			return false, true, append([]string(nil), dbSudos...)
		}
	}
	return false, false, append([]string(nil), dbSudos...)
}

func matchesList(list []string, candidates ...string) bool {
	for _, candidate := range candidates {
		target := Normalize(candidate)
		if target == "" {
			continue
		}
		for _, item := range list {
			if Normalize(item) == target {
				return true
			}
		}
	}
	return false
}

func IsOwner(senders ...string) bool {
	mu.RLock()
	defer mu.RUnlock()
	return matchesList(owners, senders...)
}

func IsSudo(senders ...string) bool {
	mu.RLock()
	defer mu.RUnlock()
	return matchesList(envSudos, senders...) || matchesList(dbSudos, senders...)
}

func IsController(fromMe bool, senders ...string) bool {
	return fromMe || IsOwner(senders...)
}

func IsAuthorized(fromMe bool, senders ...string) bool {
	return fromMe || IsOwner(senders...) || IsSudo(senders...)
}

func ResetForTest() {
	mu.Lock()
	owners = nil
	envSudos = nil
	dbSudos = nil
	mode = ModePublic
	mu.Unlock()
}
