package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/ai"
	"github.com/SafwanGanz/Sonicos/internal/owner"
)

func TestParseTTSInputFlagsMoodAndQuotedFallback(t *testing.T) {
	got := parseTTSInput([]string{"excited:", "Welcome", "home!"}, "")
	if got.Mood != "excited" || got.Text != "Welcome home!" {
		t.Fatalf("unexpected colon mood parse: %+v", got)
	}

	gotFlags := parseTTSInput([]string{"--mood", "whisper", "--voice=Puck", "--provider", "gemini", "Keep", "quiet"}, "")
	if gotFlags.Mood != "whisper" || gotFlags.Voice != "Puck" || gotFlags.Provider != "gemini" || gotFlags.Text != "Keep quiet" {
		t.Fatalf("unexpected flag parse: %+v", gotFlags)
	}

	gotQuoted := parseTTSInput([]string{"--mood=sad"}, "Quoted fallback line")
	if gotQuoted.Mood != "sad" || gotQuoted.Text != "Quoted fallback line" {
		t.Fatalf("unexpected quoted fallback: %+v", gotQuoted)
	}
}

func TestTTSAndAskProviderPersistenceAndOwnerGuard(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	prev := ai.Default().Status()
	t.Cleanup(func() {
		_, _ = ai.Default().SetTTSProvider(context.Background(), nil, prev.TTSProvider)
		_, _ = ai.Default().SetAIProvider(context.Background(), nil, prev.AIProvider)
	})

	owner.Set([]string{"919999000001"})
	owner.SetMode("public")

	var replies []string
	replyFn := func(_ context.Context, r command.Reply) error {
		replies = append(replies, r.Text)
		return nil
	}

	nonOwnerMsg := command.Message{
		Chat:            "1203630001@g.us",
		Sender:          "919999000002@s.whatsapp.net",
		Group:           true,
		ModerationStore: store,
	}
	if err := ttsCmd(context.Background(), nonOwnerMsg, []string{"provider", "groq"}, replyFn); err != nil {
		t.Fatalf("tts provider non-owner: %v", err)
	}
	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "Only bot owner") {
		t.Fatalf("expected owner rejection, got %v", replies)
	}

	ownerMsg := nonOwnerMsg
	ownerMsg.Sender = "919999000001@s.whatsapp.net"
	if err := ttsCmd(context.Background(), ownerMsg, []string{"provider", "groq"}, replyFn); err != nil {
		t.Fatalf("tts provider owner: %v", err)
	}
	if val, ok, err := store.GetBotSetting(context.Background(), "ai_tts_provider"); err != nil || !ok || val != "groq" {
		t.Fatalf("expected persisted ai_tts_provider=groq, got val=%q ok=%v err=%v", val, ok, err)
	}

	if err := askCmd(context.Background(), ownerMsg, []string{"provider", "gemini"}, replyFn); err != nil {
		t.Fatalf("ask provider owner: %v", err)
	}
	if val, ok, err := store.GetBotSetting(context.Background(), "ai_chat_provider"); err != nil || !ok || val != "gemini" {
		t.Fatalf("expected persisted ai_chat_provider=gemini, got val=%q ok=%v err=%v", val, ok, err)
	}
}

func TestAskChatModeOptInAndWatcherGating(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	owner.Set([]string{"919999000001"})

	var replies []string
	replyFn := func(_ context.Context, r command.Reply) error {
		replies = append(replies, r.Text)
		return nil
	}

	dmMsg := command.Message{
		Chat:            "919999000002@s.whatsapp.net",
		Sender:          "919999000002@s.whatsapp.net",
		Group:           false,
		ModerationStore: store,
	}

	// Default must be OFF.
	shields, err := store.GetShields(context.Background(), dmMsg.Chat)
	if err != nil || shields.AIChatEnabled {
		t.Fatalf("expected AIChatEnabled default false, got %+v err=%v", shields, err)
	}

	// Enable in DM without needing group admin.
	if err := askCmd(context.Background(), dmMsg, []string{"chat", "on"}, replyFn); err != nil {
		t.Fatalf("ask chat on in DM: %v", err)
	}
	shields, err = store.GetShields(context.Background(), dmMsg.Chat)
	if err != nil || !shields.AIChatEnabled {
		t.Fatalf("expected AIChatEnabled=true after !ask chat on, got %+v err=%v", shields, err)
	}

	// Prefixed command lines and unmentioned group messages must be skipped cleanly by watchAIChat.
	unmentionedGroup := command.Message{
		Chat:            "1203630001@g.us",
		Sender:          "919999000002@s.whatsapp.net",
		Group:           true,
		Text:            "hello everyone",
		ModerationStore: store,
	}
	replies = nil
	if err := watchAIChat(context.Background(), unmentionedGroup, replyFn); err != nil {
		t.Fatalf("watchAIChat unmentioned group: %v", err)
	}
	if len(replies) != 0 {
		t.Fatalf("expected no reply when unmentioned, got %v", replies)
	}
}
