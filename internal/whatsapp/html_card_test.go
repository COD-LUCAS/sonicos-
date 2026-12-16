package whatsapp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/polymorfa/hypermeow/proto/waAICommon"
	"github.com/polymorfa/hypermeow/proto/waAICommonDeprecated"
	"github.com/polymorfa/hypermeow/proto/waE2E"
)

func TestBuildHTMLRichMessage(t *testing.T) {
	html := `<!doctype html><html><body><script>const x="<ok>";</script></body></html>`
	card, err := buildHTMLRichMessage(html, htmlCardOptions{
		Disclaimer: "SonicOS Hi-Res Deck",
	})
	if err != nil {
		t.Fatalf("buildHTMLRichMessage failed: %v", err)
	}
	if card.ResponseID == "" {
		t.Fatal("expected non-empty ResponseID")
	}
	if card.HTMLBytes != len(html) {
		t.Fatalf("HTMLBytes=%d, want %d", card.HTMLBytes, len(html))
	}

	botMeta := card.Message.GetMessageContextInfo().GetBotMetadata()
	if botMeta == nil {
		t.Fatal("missing BotMetadata")
	}
	if botMeta.GetMessageDisclaimerText() != "SonicOS Hi-Res Deck" {
		t.Fatalf("unexpected disclaimer: %q", botMeta.GetMessageDisclaimerText())
	}
	proofs := botMeta.GetVerificationMetadata().GetProofs()
	if len(proofs) != 1 || proofs[0].GetUseCase() != waAICommon.BotSignatureVerificationUseCaseProof_WA_BOT_MSG {
		t.Fatalf("unexpected verification proofs: %+v", proofs)
	}
	if len(proofs[0].GetCertificateChain()) != 2 || len(proofs[0].GetCertificateChain()[0]) != 685 {
		t.Fatalf("unexpected placeholder cert chain lengths")
	}

	rich := card.Message.GetBotForwardedMessage().GetMessage().GetRichResponseMessage()
	if rich == nil {
		t.Fatal("missing BotForwardedMessage -> RichResponseMessage")
	}
	if rich.GetMessageType() != waAICommonDeprecated.AIRichResponseMessageType_AI_RICH_RESPONSE_TYPE_STANDARD {
		t.Fatalf("unexpected MessageType: %v", rich.GetMessageType())
	}
	ctxInfo := rich.GetContextInfo()
	if ctxInfo.GetForwardOrigin() != waE2E.ContextInfo_META_AI {
		t.Fatalf("unexpected ForwardOrigin: %v", ctxInfo.GetForwardOrigin())
	}
	if ctxInfo.GetForwardedAiBotMessageInfo().GetBotJID() != DefaultHTMLCardBotJID {
		t.Fatalf("unexpected BotJID: %q", ctxInfo.GetForwardedAiBotMessageInfo().GetBotJID())
	}

	rawUnified := string(rich.GetUnifiedResponse().GetData())
	if strings.Contains(rawUnified, `\u003c`) {
		t.Fatalf("expected unescaped HTML in unified JSON, got: %s", rawUnified)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rich.GetUnifiedResponse().GetData(), &parsed); err != nil {
		t.Fatalf("unified JSON unmarshal failed: %v", err)
	}
	if parsed["__typename"] != "GenAIUnifiedResponse" {
		t.Fatalf("unexpected __typename: %v", parsed["__typename"])
	}
}

func TestBuildHTMLRichMessageRejectsEmptyAndOversized(t *testing.T) {
	if _, err := buildHTMLRichMessage("   ", htmlCardOptions{}); err == nil {
		t.Fatal("expected error for empty HTML")
	}
	oversized := strings.Repeat("a", MaxHTMLCardBytes+1)
	if _, err := buildHTMLRichMessage(oversized, htmlCardOptions{}); err == nil {
		t.Fatal("expected error for oversized HTML")
	}
}

func TestBuildEditBypassMessage(t *testing.T) {
	card, err := buildHTMLRichMessage("<html><body>ok</body></html>", htmlCardOptions{})
	if err != nil {
		t.Fatalf("buildHTMLRichMessage failed: %v", err)
	}
	edit := buildEditBypassMessage("12345@lid", "MSG123", card.Message)
	pm := edit.GetBotForwardedMessage().GetMessage().GetProtocolMessage()
	if pm == nil {
		t.Fatal("missing BotForwardedMessage -> ProtocolMessage")
	}
	if pm.GetType() != waE2E.ProtocolMessage_MESSAGE_EDIT {
		t.Fatalf("unexpected ProtocolMessage type: %v", pm.GetType())
	}
	if pm.GetKey().GetRemoteJID() != "12345@lid" || pm.GetKey().GetID() != "MSG123" || !pm.GetKey().GetFromMe() {
		t.Fatalf("unexpected edit key: %+v", pm.GetKey())
	}
	if pm.GetEditedMessage() != card.Message {
		t.Fatal("expected EditedMessage to match card payload")
	}
}

func TestMaybeNeedsQuotedStickerAudioIncludesTape(t *testing.T) {
	for _, cmd := range []string{"!tape", ".deck", "/tapedeck", "!cassette"} {
		if !maybeNeedsQuotedStickerAudio(cmd) {
			t.Fatalf("expected maybeNeedsQuotedStickerAudio(%q) == true", cmd)
		}
	}
}
