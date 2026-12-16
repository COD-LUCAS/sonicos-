package command

import "strings"

// ParseArgs splits a raw message into a command name and its arguments given the
// configured prefix. ok is false when the text is not a command.
func ParseArgs(text, prefix string) (name string, args []string, ok bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil, false
	}
	if prefix != "" {
		if !strings.HasPrefix(text, prefix) {
			return "", nil, false
		}
		text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
	}
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return "", nil, false
	}
	return parts[0], parts[1:], true
}

// SplitCSV splits a comma-separated list, trimming and dropping blanks.
func SplitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
