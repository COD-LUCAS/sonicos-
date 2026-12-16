package database

import "strings"

// IsSupabaseURL reports whether the given database URL points at Supabase.
func IsSupabaseURL(url string) bool {
	u := strings.ToLower(url)
	return strings.Contains(u, "supabase.com") || strings.Contains(u, "supabase.co")
}

// IsPostgresURL reports whether the URL uses the PostgreSQL protocol.
func IsPostgresURL(url string) bool {
	u := strings.ToLower(url)
	return strings.HasPrefix(u, "postgres://") || strings.HasPrefix(u, "postgresql://")
}

// PoolerKind classifies a Supabase pooler URL by port for diagnostics.
// Returns "transaction" (6543), "session" (5432), or "" when unknown.
func PoolerKind(url string) string {
	switch {
	case strings.Contains(url, ":6543"):
		return "transaction"
	case strings.Contains(url, ":5432"):
		return "session"
	default:
		return ""
	}
}
