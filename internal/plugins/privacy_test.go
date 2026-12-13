package plugins

import (
	"context"
	"strings"
	"testing"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/privacy"
)

func TestPrivacyCommandsPersistenceAndRevealVV(t *testing.T) {
	privacy.Default().ResetForTest()
	t.Cleanup(privacy.Default().ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()

	var replies []command.Reply
	replyFn := func(_ context.Context, r command.Reply) error {
		replies = append(replies, r)
		return nil
	}

	msg := command.Message{
		Chat:            "1203630001@g.us",
		Sender:          "15550001111@s.whatsapp.net",
		Group:           true,
		ModerationStore: store,
		QuotedText:      "Secret caption",
		QuotedMedia: staticMediaSource{
			att: command.Attachment{Kind: command.MediaImage, MIMEType: "image/png", Data: tinyTestPNGBytes()},
		},
	}

	if err := antiDeleteCmd(ctx, msg, []string{"here"}, replyFn); err != nil {
		t.Fatalf("antiDeleteCmd here: %v", err)
	}
	if got := privacy.Default().Config().AntiDeleteTarget; got != msg.Chat {
		t.Fatalf("expected antidelete target %q, got %q", msg.Chat, got)
	}

	if err := autoVVCmd(ctx, msg, []string{"owner"}, replyFn); err != nil {
		t.Fatalf("autoVVCmd owner: %v", err)
	}
	if got := privacy.Default().Config().AutoVVTarget; got != "owner" {
		t.Fatalf("expected autovv target owner, got %q", got)
	}

	if err := autoStatusCmd(ctx, msg, []string{"view", "on"}, replyFn); err != nil {
		t.Fatalf("autoStatusCmd view on: %v", err)
	}
	if err := autoStatusCmd(ctx, msg, []string{"like", "on"}, replyFn); err != nil {
		t.Fatalf("autoStatusCmd like on: %v", err)
	}
	if err := autoStatusCmd(ctx, msg, []string{"emojis", "🔥", "💯"}, replyFn); err != nil {
		t.Fatalf("autoStatusCmd emojis: %v", err)
	}
	cfg := privacy.Default().Config()
	if !cfg.AutoStatusView || !cfg.AutoStatusLike || len(cfg.AutoStatusEmojis) != 2 {
		t.Fatalf("unexpected autostatus config: %+v", cfg)
	}

	// Verify persistence survives reload into a fresh manager.
	fresh := privacy.NewManager()
	fresh.LoadFromStore(ctx, store)
	fcfg := fresh.Config()
	if fcfg.AntiDeleteTarget != msg.Chat || fcfg.AutoVVTarget != "owner" || !fcfg.AutoStatusView || !fcfg.AutoStatusLike {
		t.Fatalf("reloaded privacy config mismatch: %+v", fcfg)
	}

	// Verify !vv reveals quoted media with caption.
	replies = nil
	if err := revealViewOnceCmd(ctx, msg, nil, replyFn); err != nil {
		t.Fatalf("revealViewOnceCmd: %v", err)
	}
	if len(replies) != 1 || replies[0].Image == nil || !strings.Contains(replies[0].Image.Caption, "Secret caption") {
		t.Fatalf("expected revealed image reply with caption, got %+v", replies)
	}

	// Verify stripped Desktop VO stub returns actionable guidance instead of cryptic CDN error.
	stubMsg := command.Message{
		Chat:            msg.Chat,
		Sender:          msg.Sender,
		QuotedMessageID: "vo-old",
		QuotedViewOnce:  true,
	}
	replies = nil
	if err := revealViewOnceCmd(ctx, stubMsg, nil, replyFn); err != nil {
		t.Fatalf("revealViewOnceCmd stripped stub: %v", err)
	}
	if len(replies) != 1 || !strings.Contains(replies[0].Text, "stripped") {
		t.Fatalf("expected stripped stub explanation, got %+v", replies)
	}

	// Verify WhatsApp companion-withheld VO reports unavailable: view_once accurately.
	unavailMsg := command.Message{
		Chat:                      msg.Chat,
		Sender:                    msg.Sender,
		QuotedMessageID:           "vo-withheld",
		QuotedViewOnce:            true,
		QuotedViewOnceUnavailable: true,
	}
	replies = nil
	if err := revealViewOnceCmd(ctx, unavailMsg, nil, replyFn); err != nil {
		t.Fatalf("revealViewOnceCmd unavailable stub: %v", err)
	}
	if len(replies) != 1 || !strings.Contains(replies[0].Text, "unavailable: view_once") {
		t.Fatalf("expected unavailable: view_once explanation, got %+v", replies)
	}
}
