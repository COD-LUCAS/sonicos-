package command

import "strings"

// Permission is the execution permission required for a command.
type Permission string

const (
	PermEveryone   Permission = "everyone"
	PermGroupAdmin Permission = "groupadmin"
	PermSudo       Permission = "sudo"
	PermOwner      Permission = "owner"
)

// ParsePermission parses a permission string (case-insensitive). Empty defaults
// to everyone.
func ParsePermission(raw string) (Permission, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(PermEveryone):
		return PermEveryone, true
	case string(PermGroupAdmin):
		return PermGroupAdmin, true
	case string(PermSudo):
		return PermSudo, true
	case string(PermOwner):
		return PermOwner, true
	default:
		return "", false
	}
}

// Valid reports whether p is a known permission (empty is treated as everyone).
func (p Permission) Valid() bool {
	switch p {
	case "", PermEveryone, PermGroupAdmin, PermSudo, PermOwner:
		return true
	default:
		return false
	}
}
