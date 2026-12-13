package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/owner"
)

func TestSetPrefixCommandAndPersistence(t *testing.T) {
	t.Cleanup(command.ResetPrefixForTest)
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	ctx := context.Background()

	reg, err := command.Default()
	if err != nil {
		t.Fatalf("command.Default: %v", err)
	}
	cmd, ok := reg.Lookup("setprefix")
	if !ok {
		t.Fatal("expected setprefix command registered")
	}
	if !cmd.Hidden {
		t.Fatal("expected setprefix to have Hidden: true")
	}
	if cmd.Permission != string(command.PermOwner) {
		t.Fatalf("expected setprefix permission PermOwner, got %q", cmd.Permission)
	}

	msg := command.Message{
		Chat:            "15550001111@s.whatsapp.net",
		Sender:          "15550001111@s.whatsapp.net",
		FromMe:          true,
		ModerationStore: store,
	}

	var lastReply string
	collect := func(_ context.Context, r command.Reply) error {
		if r.Text != "" {
			lastReply = r.Text
		}
		return nil
	}

	// Switch prefix to "."
	if err := setPrefixCmd(ctx, msg, []string{"."}, collect); err != nil {
		t.Fatalf("setPrefixCmd '.': %v", err)
	}
	if got := command.CurrentPrefix(); got != "." {
		t.Fatalf("expected CurrentPrefix '.', got %q", got)
	}
	if raw, ok, err := store.GetBotSetting(ctx, "bot_prefix"); err != nil || !ok || raw != "." {
		t.Fatalf("expected persisted bot_prefix '.', got raw=%q ok=%v err=%v", raw, ok, err)
	}

	// Turn prefix OFF
	if err := setPrefixCmd(ctx, msg, []string{"off"}, collect); err != nil {
		t.Fatalf("setPrefixCmd 'off': %v", err)
	}
	if got := command.CurrentPrefix(); got != "" {
		t.Fatalf("expected empty CurrentPrefix in off mode, got %q", got)
	}
	if raw, ok, err := store.GetBotSetting(ctx, "bot_prefix"); err != nil || !ok || raw != "" {
		t.Fatalf("expected persisted empty bot_prefix, got raw=%q ok=%v err=%v", raw, ok, err)
	}

	// Invalid prefix (too long or contains space) must not change active prefix.
	if err := setPrefixCmd(ctx, msg, []string{"toolong"}, collect); err != nil {
		t.Fatalf("setPrefixCmd invalid: %v", err)
	}
	if command.CurrentPrefix() != "" || !strings.Contains(lastReply, "Invalid prefix") {
		t.Fatalf("expected invalid prefix rejection, current=%q reply=%q", command.CurrentPrefix(), lastReply)
	}
}

func TestHiddenPrefixCommandExcludedFromHelp(t *testing.T) {
	t.Cleanup(command.ResetPrefixForTest)
	command.SetCurrentPrefix("!")

	msg := command.Message{
		Sender:     "15551234567@s.whatsapp.net",
		SenderName: "Alchemist",
	}

	var overview command.Reply
	if err := help(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		overview = r
		return nil
	}); err != nil {
		t.Fatalf("help overview: %v", err)
	}
	if overview.Image == nil || strings.Contains(overview.Image.Caption, "setprefix") {
		t.Fatalf("did not expect hidden setprefix in !help overview, got:\n%v", overview.Image)
	}

	var ctrlCat command.Reply
	if err := help(context.Background(), msg, []string{"control"}, func(_ context.Context, r command.Reply) error {
		ctrlCat = r
		return nil
	}); err != nil {
		t.Fatalf("help control: %v", err)
	}
	if strings.Contains(ctrlCat.Text, "setprefix") {
		t.Fatalf("did not expect hidden setprefix in !help control, got:\n%s", ctrlCat.Text)
	}

	var lookup command.Reply
	if err := help(context.Background(), msg, []string{"setprefix"}, func(_ context.Context, r command.Reply) error {
		lookup = r
		return nil
	}); err != nil {
		t.Fatalf("help setprefix: %v", err)
	}
	if !strings.Contains(lookup.Text, "No category or command matching") {
		t.Fatalf("expected hidden setprefix lookup to behave as hidden/not found, got:\n%s", lookup.Text)
	}
}
