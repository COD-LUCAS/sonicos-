package plugins

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func TestHelpOverviewReturnsBannerAndCleanDirectory(t *testing.T) {
	msg := command.Message{
		Sender:     "15551234567@s.whatsapp.net",
		SenderName: "Alchemist",
	}

	var got command.Reply
	if err := help(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		got = r
		return nil
	}); err != nil {
		t.Fatalf("help returned error: %v", err)
	}

	if got.Image == nil || got.Image.Width != 1600 || got.Image.Height != 560 || len(got.Image.Thumb) == 0 {
		t.Fatalf("expected 1600x560 ImageReply banner, got %+v", got.Image)
	}
	if _, err := jpeg.Decode(bytes.NewReader(got.Image.Data)); err != nil {
		t.Fatalf("decoded invalid JPEG from !help: %v", err)
	}

	caption := got.Image.Caption
	for _, want := range []string{
		"*SONICOS // COMMAND INDEX*\n━━━━━━━━━━━━━━━━━━━━━",
		"── *Session Info* ──",
		"> *User:* Alchemist",
		"── *Core* ──",
		"`!help` — Menu & command guides",
		"`!git` — Website, main repo & QR banner",
		"── *Moderation & Shields* ──",
		"`!antiraid`",
		"`■ SONICOS ·",
	} {
		if !strings.Contains(caption, want) {
			t.Fatalf("expected !help caption to contain %q, got:\n%s", want, caption)
		}
	}

	// Main overview should stay compact without listing alias clutter inline.
	if strings.Contains(caption, "!blsticker") {
		t.Fatalf("did not expect noisy alias !blsticker in main overview, got:\n%s", caption)
	}
}

func TestHelpCategoryAndCommandLookup(t *testing.T) {
	var catReply command.Reply
	if err := help(context.Background(), command.Message{}, []string{"mod"}, func(_ context.Context, r command.Reply) error {
		catReply = r
		return nil
	}); err != nil {
		t.Fatalf("help(mod) error: %v", err)
	}
	if catReply.Image != nil {
		t.Fatal("expected category filter reply to be crisp fast text without banner")
	}
	if !strings.Contains(catReply.Text, "Moderation & Shields") || !strings.Contains(catReply.Text, "`!blsticker`") {
		t.Fatalf("expected aliases in category view, got:\n%s", catReply.Text)
	}

	var cmdReply command.Reply
	if err := help(context.Background(), command.Message{}, []string{"!remind"}, func(_ context.Context, r command.Reply) error {
		cmdReply = r
		return nil
	}); err != nil {
		t.Fatalf("help(!remind) error: %v", err)
	}
	if !strings.Contains(cmdReply.Text, "*!remind*") || !strings.Contains(cmdReply.Text, "`!reminder`") {
		t.Fatalf("expected command detail view with aliases for remind, got:\n%s", cmdReply.Text)
	}
}

type failOnResolveProfileLookup struct {
	t *testing.T
}

func (f failOnResolveProfileLookup) ResolvePublicName(_ context.Context, _, _, _ string) string {
	f.t.Helper()
	f.t.Fatalf("unexpected ResolvePublicName call when SenderName is already present")
	return ""
}

func (failOnResolveProfileLookup) FetchAvatar(_ context.Context, _, _ string) image.Image {
	return nil
}

func (failOnResolveProfileLookup) FetchGroupIcon(_ context.Context, _ string) image.Image {
	return nil
}

func TestHelpSkipsProfileLookupWhenSenderNamePresent(t *testing.T) {
	msg := command.Message{
		Chat:          "12345@g.us",
		Group:         true,
		Sender:        "15551234567@s.whatsapp.net",
		SenderName:    "Alchemist",
		ProfileLookup: failOnResolveProfileLookup{t: t},
	}

	var first command.Reply
	if err := help(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		first = r
		return nil
	}); err != nil {
		t.Fatalf("first help returned error: %v", err)
	}
	if first.Image == nil || !strings.Contains(first.Image.Caption, "> *User:* Alchemist") {
		t.Fatalf("unexpected first !help reply: %+v", first)
	}

	start := time.Now()
	var second command.Reply
	if err := help(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		second = r
		return nil
	}); err != nil {
		t.Fatalf("second help returned error: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed >= 50*time.Millisecond {
		t.Fatalf("expected cached !help to finish in < 50ms, took %v", elapsed)
	}
	if second.Image == nil || second.Image.Width != 1600 || second.Image.Height != 560 {
		t.Fatalf("unexpected second !help reply: %+v", second)
	}
}
