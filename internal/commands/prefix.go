package command

import (
	"os"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var (
	prefixMu          sync.RWMutex
	currentPrefixVal  = "!"
	prefixInitialized bool
)

// CurrentPrefix returns the active bot command prefix.
// An empty string means prefixless mode is active.
func CurrentPrefix() string {
	prefixMu.RLock()
	initDone := prefixInitialized
	val := currentPrefixVal
	prefixMu.RUnlock()
	if initDone {
		return val
	}
	if raw, ok := os.LookupEnv("BOT_PREFIX"); ok {
		if norm, valid := NormalizePrefixInput(raw); valid {
			return norm
		}
	}
	return "!"
}

// SetCurrentPrefix sets the active runtime command prefix (empty = prefixless mode).
func SetCurrentPrefix(prefix string) {
	prefixMu.Lock()
	currentPrefixVal = prefix
	prefixInitialized = true
	prefixMu.Unlock()
}

// NormalizePrefixInput validates and normalizes a prefix setting.
// "off", "none", "disable", or "clear" (case-insensitive) disables the prefix ("").
// Otherwise, 1–3 non-whitespace characters are required.
func NormalizePrefixInput(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "off", "none", "disable", "clear":
		if trimmed == "" {
			return "", false
		}
		return "", true
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			return "", false
		}
	}
	if utf8.RuneCountInString(trimmed) > 3 {
		return "", false
	}
	return trimmed, true
}

// ResetPrefixForTest restores default uninitialized prefix state in unit tests.
func ResetPrefixForTest() {
	prefixMu.Lock()
	currentPrefixVal = "!"
	prefixInitialized = false
	prefixMu.Unlock()
}
