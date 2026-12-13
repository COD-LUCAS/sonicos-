package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/moderation"
	"github.com/SafwanGanz/Sonicos/internal/observability/audit"
	"github.com/SafwanGanz/Sonicos/internal/owner"
	"github.com/SafwanGanz/Sonicos/internal/whatsapp"
	_ "github.com/mattn/go-sqlite3"
	"github.com/polymorfa/hypermeow/types"
)

type stubBotClient struct {
	groups []whatsapp.GroupInfo
}

func (s *stubBotClient) ClientState() string             { return "connected" }
func (s *stubBotClient) DeviceID() *types.JID          { return nil }
func (s *stubBotClient) ConnectedSince() time.Time     { return time.Now() }
func (s *stubBotClient) QRCode() (whatsapp.QRSnapshot, error) {
	return whatsapp.QRSnapshot{State: "connected"}, nil
}
func (s *stubBotClient) RefreshQR() error { return nil }
func (s *stubBotClient) RequestPairing(context.Context, string, string) (string, time.Time, error) {
	return "", time.Time{}, nil
}
func (s *stubBotClient) Reconnect() error  { return nil }
func (s *stubBotClient) Disconnect() error { return nil }
func (s *stubBotClient) Unlink() error     { return nil }
func (s *stubBotClient) ListGroups() []whatsapp.GroupInfo {
	return s.groups
}
func (s *stubBotClient) GetGroup(jid string) *whatsapp.GroupInfo {
	for i := range s.groups {
		if s.groups[i].JID == jid {
			return &s.groups[i]
		}
	}
	return nil
}
func (s *stubBotClient) ListUsers() []whatsapp.GroupParticipantInfo { return nil }

func newTestAPIServer(t *testing.T) (*Server, *moderation.SQLStore, string) {
	t.Helper()
	t.Cleanup(owner.ResetForTest)

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	modStore, err := moderation.NewSQLStore(context.Background(), db, "sqlite3")
	if err != nil {
		t.Fatalf("NewSQLStore: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bot := &stubBotClient{
		groups: []whatsapp.GroupInfo{{JID: "1203630001@g.us", Name: "Alpha Group"}},
	}
	srv := NewServer(bot, command.NewRegistry(), modStore, audit.New(logger, 100), "secret123", nil, logger)
	tok, err := srv.newSessionToken()
	if err != nil {
		t.Fatalf("newSessionToken: %v", err)
	}
	return srv, modStore, tok
}

func doAuthRequest(t *testing.T, h http.Handler, tok, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestSettingsModeAndSudoRoundTrip(t *testing.T) {
	srv, modStore, tok := newTestAPIServer(t)
	h := srv.Handler()

	owner.Set([]string{"15550001111"})
	owner.SetEnvSudo([]string{"15550002222"})

	putRes := doAuthRequest(t, h, tok, http.MethodPut, "/settings", map[string]any{
		"bot_name":     "Sonicos",
		"bot_mode":     "private",
		"sudo_numbers": []string{"+1 555-000-3333", "15550004444@s.whatsapp.net", "15550003333"},
	})
	if putRes.Code != http.StatusOK {
		t.Fatalf("PUT /settings status=%d body=%s", putRes.Code, putRes.Body.String())
	}

	if owner.Mode() != owner.ModePrivate {
		t.Fatalf("expected owner.Mode() private, got %s", owner.Mode())
	}
	if !owner.IsSudo("15550003333") || !owner.IsSudo("15550004444") {
		t.Fatal("expected updated sudo numbers in memory")
	}
	if raw, ok, _ := modStore.GetBotSetting(context.Background(), "bot_mode"); !ok || raw != "private" {
		t.Fatalf("expected persisted bot_mode=private, got %q (ok=%v)", raw, ok)
	}

	getRes := doAuthRequest(t, h, tok, http.MethodGet, "/settings", nil)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET /settings status=%d", getRes.Code)
	}
	var got settingsResponse
	if err := json.NewDecoder(getRes.Body).Decode(&got); err != nil {
		t.Fatalf("decode GET /settings: %v", err)
	}
	if got.BotMode != "private" || len(got.SudoNumbers) != 2 || len(got.EnvSudoNumbers) != 1 || len(got.OwnerNumbers) != 1 {
		t.Fatalf("unexpected settingsResponse: %+v", got)
	}
}

func TestDisabledChatsEndpoints(t *testing.T) {
	srv, _, tok := newTestAPIServer(t)
	h := srv.Handler()

	// Disable a group and a DM phone number.
	r1 := doAuthRequest(t, h, tok, http.MethodPost, "/chats/disabled", map[string]string{"chat": "1203630001@g.us"})
	if r1.Code != http.StatusOK {
		t.Fatalf("POST group disable status=%d body=%s", r1.Code, r1.Body.String())
	}
	r2 := doAuthRequest(t, h, tok, http.MethodPost, "/chats/disabled", map[string]string{"chat": "+91 98765-43210"})
	if r2.Code != http.StatusOK {
		t.Fatalf("POST DM disable status=%d body=%s", r2.Code, r2.Body.String())
	}

	listRes := doAuthRequest(t, h, tok, http.MethodGet, "/chats/disabled", nil)
	if listRes.Code != http.StatusOK {
		t.Fatalf("GET /chats/disabled status=%d", listRes.Code)
	}
	var listed struct {
		Items []disabledChatItem `json:"items"`
	}
	if err := json.NewDecoder(listRes.Body).Decode(&listed); err != nil {
		t.Fatalf("decode disabled chats: %v", err)
	}
	if len(listed.Items) != 2 {
		t.Fatalf("expected 2 disabled chats, got %+v", listed.Items)
	}
	if listed.Items[0].JID != "1203630001@g.us" || listed.Items[0].Type != "group" || listed.Items[0].Name != "Alpha Group" {
		t.Fatalf("unexpected group item: %+v", listed.Items[0])
	}
	if listed.Items[1].JID != "919876543210@s.whatsapp.net" || listed.Items[1].Type != "dm" {
		t.Fatalf("unexpected dm item: %+v", listed.Items[1])
	}

	delRes := doAuthRequest(t, h, tok, http.MethodDelete, "/chats/disabled/919876543210@s.whatsapp.net", nil)
	if delRes.Code != http.StatusOK {
		t.Fatalf("DELETE /chats/disabled status=%d body=%s", delRes.Code, delRes.Body.String())
	}

	listAfter := doAuthRequest(t, h, tok, http.MethodGet, "/chats/disabled", nil)
	listed.Items = nil
	_ = json.NewDecoder(listAfter.Body).Decode(&listed)
	if len(listed.Items) != 1 || listed.Items[0].JID != "1203630001@g.us" {
		t.Fatalf("expected only group remaining after DELETE, got %+v", listed.Items)
	}
}

func TestPrefixEndpointAndHiddenCommandsExclusion(t *testing.T) {
	t.Cleanup(command.ResetPrefixForTest)
	srv, modStore, tok := newTestAPIServer(t)
	_ = srv.registry.Register(command.Command{
		Name:    "ping",
		Handler: func(context.Context, command.Message, []string, command.ReplyFunc) error { return nil },
	})
	_ = srv.registry.Register(command.Command{
		Name:    "setprefix",
		Hidden:  true,
		Handler: func(context.Context, command.Message, []string, command.ReplyFunc) error { return nil },
	})
	h := srv.Handler()

	// Change prefix to "."
	res1 := doAuthRequest(t, h, tok, http.MethodPost, "/commands/prefix", map[string]string{"prefix": "."})
	if res1.Code != http.StatusOK || command.CurrentPrefix() != "." {
		t.Fatalf("expected prefix '.', code=%d current=%q body=%s", res1.Code, command.CurrentPrefix(), res1.Body.String())
	}
	if raw, ok, _ := modStore.GetBotSetting(context.Background(), "bot_prefix"); !ok || raw != "." {
		t.Fatalf("expected persisted bot_prefix '.', got %q (ok=%v)", raw, ok)
	}

	// Disable prefix ("")
	res2 := doAuthRequest(t, h, tok, http.MethodPost, "/commands/prefix", map[string]string{"prefix": ""})
	if res2.Code != http.StatusOK || command.CurrentPrefix() != "" {
		t.Fatalf("expected empty prefix, code=%d current=%q body=%s", res2.Code, command.CurrentPrefix(), res2.Body.String())
	}

	// GET /settings reflects empty prefix
	stRes := doAuthRequest(t, h, tok, http.MethodGet, "/settings", nil)
	var st settingsResponse
	_ = json.NewDecoder(stRes.Body).Decode(&st)
	if st.Prefix != "" {
		t.Fatalf("expected GET /settings Prefix '', got %q", st.Prefix)
	}

	// GET /commands must exclude Hidden commands
	cmdRes := doAuthRequest(t, h, tok, http.MethodGet, "/commands", nil)
	var cmds []commandItem
	_ = json.NewDecoder(cmdRes.Body).Decode(&cmds)
	if len(cmds) != 1 || cmds[0].Name != "ping" {
		t.Fatalf("expected only non-hidden 'ping' command, got %+v", cmds)
	}
}

func TestSettingsMasksAPIKeysAndPersistsAIPrivacyAndGroupShields(t *testing.T) {
	srv, modStore, tok := newTestAPIServer(t)
	h := srv.Handler()

	secretGem := "gem-live-secret-999"
	res := doAuthRequest(t, h, tok, http.MethodPut, "/settings", map[string]any{
		"bot_name":          "Sonicos",
		"tts_provider":      "gemini",
		"ai_provider":       "groq",
		"gemini_api_key":    secretGem,
		"antidelete_target": "owner",
		"autostatus_view":   true,
	})
	if res.Code != http.StatusOK {
		t.Fatalf("PUT /settings status=%d body=%s", res.Code, res.Body.String())
	}

	getRes := doAuthRequest(t, h, tok, http.MethodGet, "/settings", nil)
	if strings.Contains(getRes.Body.String(), secretGem) {
		t.Fatal("GET /settings must never leak raw API keys in JSON response")
	}
	var st settingsResponse
	_ = json.NewDecoder(getRes.Body).Decode(&st)
	if !st.GeminiConfigured || st.TTSProvider != "gemini" || st.AIProvider != "groq" || st.AntiDeleteTarget != "owner" || !st.AutoStatusView {
		t.Fatalf("unexpected settings response: %+v", st)
	}

	// Verify PATCH /groups/{id} persists extended shield & automation flags.
	gid := "1203630001@g.us"
	pRes := doAuthRequest(t, h, tok, http.MethodPatch, "/groups/"+gid, map[string]any{
		"anti_link":       true,
		"anti_link_mode":  "delete",
		"anti_word":       true,
		"anti_status":     true,
		"warn_limit":      5,
		"auto_dl":         true,
		"ai_chat_enabled": true,
	})
	if pRes.Code != http.StatusOK {
		t.Fatalf("PATCH /groups status=%d body=%s", pRes.Code, pRes.Body.String())
	}
	sh, err := modStore.GetShields(context.Background(), gid)
	if err != nil || !sh.AntiLink || sh.AntiLinkMode != "delete" || !sh.AntiWord || !sh.AntiStatus || sh.WarnLimit != 5 || !sh.AutoDL || !sh.AIChatEnabled {
		t.Fatalf("unexpected persisted group shields: %+v err=%v", sh, err)
	}
}
