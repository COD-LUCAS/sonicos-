package whatsapp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/google/uuid"
	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waAICommon"
	"github.com/polymorfa/hypermeow/proto/waAICommonDeprecated"
	"github.com/polymorfa/hypermeow/proto/waCommon"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"
)

// MaxHTMLCardBytes caps inline HTML rich card payloads at 1 MiB.
const MaxHTMLCardBytes = 1024 * 1024

// DefaultHTMLCardBotJID is the fallback bot JID used on FOA rich HTML cards.
const DefaultHTMLCardBotJID = "0@bot"

type htmlCardOptions struct {
	BotJID     string
	Disclaimer string
}

type builtHTMLCard struct {
	Message      *waE2E.Message
	ResponseID   string
	HTMLBytes    int
	UnifiedBytes int
}

func makeDerPlaceholderCert(length int) []byte {
	if length < 4 {
		length = 4
	}
	cert := make([]byte, length)
	bodyLen := length - 4
	cert[0] = 0x30
	cert[1] = 0x82
	cert[2] = byte((bodyLen >> 8) & 0xff)
	cert[3] = byte(bodyLen & 0xff)
	_, _ = rand.Read(cert[4:])
	return cert
}

func randomCardBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func marshalUnifiedPayload(payload any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func buildHTMLRichMessage(html string, opts htmlCardOptions) (*builtHTMLCard, error) {
	if strings.TrimSpace(html) == "" {
		return nil, fmt.Errorf("HTML payload is empty")
	}
	byteLen := len(html)
	if byteLen > MaxHTMLCardBytes {
		return nil, fmt.Errorf("HTML payload is %d bytes, exceeding %d byte limit", byteLen, MaxHTMLCardBytes)
	}

	botJID := strings.TrimSpace(opts.BotJID)
	if botJID == "" {
		botJID = DefaultHTMLCardBotJID
	}

	responseID := uuid.NewString()
	unifiedPayload := map[string]any{
		"__typename":  "GenAIUnifiedResponse",
		"response_id": responseID,
		"sections": []map[string]any{
			{
				"__typename": "GenAIUnifiedResponseSection",
				"view_model": map[string]any{
					"__typename": "GenAISingleLayoutViewModel",
					"primitive": map[string]any{
						"__typename":      "FOAHtmlPrimitiveDemoDONOTUSE",
						"trusted_sources": []any{},
						"payload":         html,
					},
				},
			},
		},
	}

	unifiedBytes, err := marshalUnifiedPayload(unifiedPayload)
	if err != nil {
		return nil, fmt.Errorf("marshal unified response: %w", err)
	}

	botMeta := &waAICommon.BotMetadata{
		BotResponseID: proto.String(responseID),
		VerificationMetadata: &waAICommon.BotSignatureVerificationMetadata{
			Proofs: []*waAICommon.BotSignatureVerificationUseCaseProof{
				{
					Version:   proto.Int32(1),
					UseCase:   waAICommon.BotSignatureVerificationUseCaseProof_WA_BOT_MSG.Enum(),
					Signature: randomCardBytes(64),
					CertificateChain: [][]byte{
						makeDerPlaceholderCert(685),
						makeDerPlaceholderCert(892),
					},
				},
			},
		},
	}
	if d := strings.TrimSpace(opts.Disclaimer); d != "" {
		botMeta.MessageDisclaimerText = proto.String(d)
	}

	msg := &waE2E.Message{
		MessageContextInfo: &waE2E.MessageContextInfo{
			DeviceListMetadata:        &waE2E.DeviceListMetadata{},
			DeviceListMetadataVersion: proto.Int32(2),
			BotMetadata:               botMeta,
		},
		BotForwardedMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				RichResponseMessage: &waE2E.AIRichResponseMessage{
					MessageType: waAICommonDeprecated.AIRichResponseMessageType_AI_RICH_RESPONSE_TYPE_STANDARD.Enum(),
					Submessages: []*waAICommonDeprecated.AIRichResponseSubMessage{},
					UnifiedResponse: &waAICommon.AIRichResponseUnifiedResponse{
						Data: unifiedBytes,
					},
					ContextInfo: &waE2E.ContextInfo{
						IsForwarded:     proto.Bool(true),
						ForwardingScore: proto.Uint32(1),
						ForwardOrigin:   waE2E.ContextInfo_META_AI.Enum(),
						ForwardedAiBotMessageInfo: &waAICommon.ForwardedAIBotMessageInfo{
							BotJID: proto.String(botJID),
						},
					},
				},
			},
		},
	}

	return &builtHTMLCard{
		Message:      msg,
		ResponseID:   responseID,
		HTMLBytes:    byteLen,
		UnifiedBytes: len(unifiedBytes),
	}, nil
}

func buildEditBypassMessage(targetJID, originalMsgID string, edited *waE2E.Message) *waE2E.Message {
	return &waE2E.Message{
		BotForwardedMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				ProtocolMessage: &waE2E.ProtocolMessage{
					Key: &waCommon.MessageKey{
						RemoteJID: proto.String(targetJID),
						FromMe:    proto.Bool(true),
						ID:        proto.String(originalMsgID),
					},
					Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
					EditedMessage: edited,
				},
			},
		},
	}
}

func tapeEditBypassEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("TAPE_EDIT_BYPASS")))
	switch val {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func (b *Bot) sendRichHTMLReply(ctx context.Context, chatJID types.JID, reply command.RichHTMLReply) error {
	if b == nil || b.client == nil || b.client.Store == nil || b.client.Store.ID == nil {
		return fmt.Errorf("WhatsApp client is not logged in")
	}
	if !b.client.IsConnected() {
		return fmt.Errorf("not connected to WhatsApp")
	}

	built, err := buildHTMLRichMessage(reply.HTML, htmlCardOptions{
		BotJID:     reply.BotJID,
		Disclaimer: reply.Disclaimer,
	})
	if err != nil {
		return err
	}

	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	msgID := b.client.GenerateMessageID()
	resp, err := b.client.SendMessage(sendCtx, chatJID, built.Message, whatsmeow.SendRequestExtra{
		ID: msgID,
	})
	if err != nil {
		return fmt.Errorf("send HTML card failed: %w", err)
	}

	editBypass := tapeEditBypassEnabled()
	if reply.EditBypass != nil {
		editBypass = *reply.EditBypass
	}
	var editID types.MessageID
	if editBypass {
		// Brief pause ensures recipients persist the initial message before the
		// MESSAGE_EDIT bypass stanza replaces its body.
		timer := time.NewTimer(350 * time.Millisecond)
		select {
		case <-timer.C:
		case <-sendCtx.Done():
			timer.Stop()
			return fmt.Errorf("sent primary HTML card (%s) before context cancelled: %w", msgID, sendCtx.Err())
		}
		targetJID := resp.Chat.ToNonAD()
		if targetJID.IsEmpty() {
			targetJID = chatJID.ToNonAD()
		}
		editID = b.client.GenerateMessageID()
		editMsg := buildEditBypassMessage(targetJID.String(), string(msgID), built.Message)
		if _, err := b.client.SendMessage(sendCtx, chatJID, editMsg, whatsmeow.SendRequestExtra{
			ID: editID,
		}); err != nil {
			return fmt.Errorf("sent primary HTML card (%s) but edit bypass failed: %w", msgID, err)
		}
	}
	if b.logger != nil {
		b.logger.Info("sent rich HTML card",
			"chat", chatJID.String(),
			"msg_id", string(msgID),
			"edit_id", string(editID),
			"edit_bypass", editBypass,
			"html_bytes", built.HTMLBytes,
			"unified_bytes", built.UnifiedBytes,
		)
	}
	return nil
}
