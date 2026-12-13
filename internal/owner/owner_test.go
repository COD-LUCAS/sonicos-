package owner

import (
	"reflect"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"+91 98765-43210", "919876543210"},
		{"15551234567:12@s.whatsapp.net", "15551234567"},
		{"9988776655@lid", "9988776655"},
		{"  (555) 123-4567  ", "5551234567"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestModeAndSudoRoles(t *testing.T) {
	t.Cleanup(ResetForTest)

	if Mode() != ModePublic || IsPrivate() {
		t.Fatalf("expected default mode public, got %s", Mode())
	}
	if SetMode("invalid") {
		t.Fatal("expected SetMode(invalid) to fail")
	}
	if !SetMode("PRIVATE") || Mode() != ModePrivate || !IsPrivate() {
		t.Fatalf("expected mode private, got %s", Mode())
	}

	Set([]string{"+1 555-000-1111"})
	SetEnvSudo([]string{"15550002222@s.whatsapp.net"})
	added, list := AddDynamicSudo("+1 (555) 000-3333")
	if !added || !reflect.DeepEqual(list, []string{"15550003333"}) {
		t.Fatalf("unexpected AddDynamicSudo result: added=%v list=%v", added, list)
	}
	if dup, _ := AddDynamicSudo("15550003333@s.whatsapp.net"); dup {
		t.Fatal("expected duplicate dynamic sudo add to return false")
	}

	if !reflect.DeepEqual(SudoList(), []string{"15550002222", "15550003333"}) {
		t.Fatalf("unexpected SudoList: %v", SudoList())
	}

	if !IsOwner("999@lid", "15550001111@s.whatsapp.net") {
		t.Fatal("expected IsOwner to match SenderAlt PN")
	}
	if !IsController(false, "15550001111@s.whatsapp.net") || !IsController(true, "random@s.whatsapp.net") {
		t.Fatal("expected IsController for owner and FromMe")
	}
	if IsController(false, "15550002222@s.whatsapp.net") {
		t.Fatal("sudo user must not be treated as controller")
	}
	if !IsAuthorized(false, "999@lid", "15550003333@s.whatsapp.net") {
		t.Fatal("expected IsAuthorized for dynamic sudo via SenderAlt")
	}
	if IsAuthorized(false, "15559999999@s.whatsapp.net") {
		t.Fatal("stranger must not be authorized")
	}

	removed, envOnly, _ := RemoveDynamicSudo("15550002222")
	if removed || !envOnly {
		t.Fatalf("expected env-only sudo removal flag, got removed=%v envOnly=%v", removed, envOnly)
	}
	removed, envOnly, list = RemoveDynamicSudo("15550003333")
	if !removed || envOnly || len(list) != 0 {
		t.Fatalf("expected dynamic sudo removal, got removed=%v envOnly=%v list=%v", removed, envOnly, list)
	}
}
