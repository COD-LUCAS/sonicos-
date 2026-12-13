package whatsapp

import (
	"testing"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/privacy"
	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waCommon"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/proto/waWeb"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestPrivacyCodecDetectors(t *testing.T) {
	voMsg := &waE2E.Message{
		ViewOnceMessageV2: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg")},
			},
		},
	}
	if !hasViewOnceWrapper(voMsg) {
		t.Fatal("expected ViewOnceMessageV2 detected")
	}

	voFlagMsg := &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{ViewOnce: proto.Bool(true)},
	}
	if !hasViewOnceWrapper(voFlagMsg) {
		t.Fatal("expected ViewOnce=true image detected")
	}

	gsMsg := &waE2E.Message{
		GroupStatusMentionMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{Conversation: proto.String("hi")},
		},
	}
	if !hasGroupStatusWrapper(gsMsg) {
		t.Fatal("expected GroupStatusMentionMessage detected")
	}

	revEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: types.NewJID("1203630001", types.GroupServer)},
		},
		Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_REVOKE.Enum(),
				Key: &waCommon.MessageKey{
					RemoteJID: proto.String("1203630001@g.us"),
					ID:        proto.String("ABC123"),
				},
			},
		},
	}
	chat, id, ok := isRevokeProtocolMessage(revEvt)
	if !ok || chat != "1203630001@g.us" || id != "ABC123" {
		t.Fatalf("unexpected revoke parse: ok=%v chat=%q id=%q", ok, chat, id)
	}
}

func TestStatusBroadcastIgnoredByCodecAndFilteredByQueue(t *testing.T) {
	privacy.Default().ResetForTest()
	t.Cleanup(privacy.Default().ResetForTest)

	statusEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   types.StatusBroadcastJID,
				Sender: types.NewJID("15550001111", types.DefaultUserServer),
			},
			ID:        "st-1",
			Timestamp: time.Now(),
		},
		Message: &waE2E.Message{Conversation: proto.String("Status text")},
	}
	if !ShouldIgnoreMessage(statusEvt) {
		t.Fatal("ShouldIgnoreMessage must skip StatusBroadcastJID for command pipeline")
	}

	bot := &Bot{
		statusCh:    make(chan *events.Message, 8),
		acceptAfter: time.Now().Add(-time.Minute),
	}
	// Disabled by default -> must not enqueue.
	bot.enqueueStatusBroadcast(statusEvt)
	if len(bot.statusCh) != 0 {
		t.Fatalf("expected 0 queued statuses when autostatus is OFF, got %d", len(bot.statusCh))
	}

	// Enabled + live -> enqueues; stale offline timestamp -> dropped.
	_ = privacy.Default().SetAutoStatusView(t.Context(), nil, true)
	bot.enqueueStatusBroadcast(statusEvt)
	if len(bot.statusCh) != 1 {
		t.Fatalf("expected 1 queued live status, got %d", len(bot.statusCh))
	}

	staleEvt := *statusEvt
	staleEvt.Info.ID = "st-old"
	staleEvt.Info.Timestamp = time.Now().Add(-5 * time.Minute)
	bot.enqueueStatusBroadcast(&staleEvt)
	if len(bot.statusCh) != 1 {
		t.Fatalf("expected stale pre-connect status skipped, got len=%d", len(bot.statusCh))
	}
}

func TestHydrateQuotedViewOnceRestoresStrippedDesktopStubAndURLFields(t *testing.T) {
	privacy.Default().ResetForTest()
	t.Cleanup(privacy.Default().ResetForTest)

	// 1. URL + E2EeMediaKey normalization on ImageMessage / VideoMessage
	img := &waE2E.ImageMessage{
		URL:           proto.String("https://mmg.whatsapp.net/v/t62.7118-24/12345_enc?ccb=11-4"),
		FileEncSHA256: []byte{1, 2, 3, 4},
		ContextInfo: &waE2E.ContextInfo{
			MediaDomainInfo: &waE2E.MediaDomainInfo{
				E2EeMediaKey: []byte{9, 8, 7, 6},
			},
		},
	}
	norm, ok := normalizeDownloadableMedia(img)
	if !ok || norm.GetDirectPath() != "/v/t62.7118-24/12345_enc?ccb=11-4" || len(norm.GetMediaKey()) != 4 {
		t.Fatalf("expected ImageMessage DirectPath and E2EeMediaKey normalized, ok=%v dp=%q key=%v", ok, norm.GetDirectPath(), norm.GetMediaKey())
	}

	// 2. Original View-Once arrives (even with antidelete and autovv OFF)
	bot := &Bot{
		voCache: newViewOnceCache(),
	}
	origEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   types.NewJID("1203630001", types.GroupServer),
				Sender: types.NewJID("15550002222", types.DefaultUserServer),
			},
			ID: "vo-stanza-1",
		},
		Message: &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{
					ImageMessage: &waE2E.ImageMessage{
						Mimetype:      proto.String("image/jpeg"),
						Caption:       proto.String("look quick"),
						DirectPath:    proto.String("/v/t62/vo-media"),
						MediaKey:      []byte{1, 2, 3, 4},
						FileEncSHA256: []byte{5, 6, 7, 8},
					},
				},
			},
		},
	}
	bot.rememberViewOnce(t.Context(), origEvt)

	// 3. Reply from WhatsApp Desktop quotes a stripped View-Once stub (no URL, no DirectPath, no MediaKey)
	replyEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   types.NewJID("1203630001", types.GroupServer),
				Sender: types.NewJID("15550001111", types.DefaultUserServer),
			},
			ID:        "vv-cmd-1",
			Timestamp: time.Now(),
		},
		Message: &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("/vv"),
				ContextInfo: &waE2E.ContextInfo{
					StanzaID: proto.String("vo-stanza-1"),
					QuotedMessage: &waE2E.Message{
						ViewOnceMessageV2: &waE2E.FutureProofMessage{
							Message: &waE2E.Message{
								ImageMessage: &waE2E.ImageMessage{ViewOnce: proto.Bool(true)},
							},
						},
					},
				},
			},
		},
	}

	decoded, ok := DecodeMessage(nil, replyEvt)
	if !ok {
		t.Fatal("DecodeMessage should accept /vv reply")
	}
	if !decoded.QuotedViewOnce {
		t.Fatal("expected QuotedViewOnce true on stripped VO stub")
	}
	if decoded.QuotedMedia != nil {
		t.Fatalf("stripped VO stub must not yield broken QuotedMedia before hydration, got %+v", decoded.QuotedMedia)
	}

	bot.hydrateQuotedViewOnce(t.Context(), &decoded)
	if decoded.QuotedMedia == nil || decoded.QuotedText != "look quick" {
		t.Fatalf("expected hydrateQuotedViewOnce to restore media source and caption, got media=%v text=%q", decoded.QuotedMedia, decoded.QuotedText)
	}

	// Verify normalized downloadable proto came back on the restored media source.
	ms, isMS := decoded.QuotedMedia.(*mediaSource)
	if !isMS || ms.kind != command.MediaImage || ms.media.GetDirectPath() != "/v/t62/vo-media" {
		t.Fatalf("unexpected restored mediaSource: %#v", decoded.QuotedMedia)
	}
}

func TestViewOnceUnwrappedByHypermeowAndPlaceholderResend(t *testing.T) {
	privacy.Default().ResetForTest()
	t.Cleanup(privacy.Default().ResetForTest)

	chatJID := types.NewJID("1203630001", types.GroupServer)
	senderJID := types.NewJID("15550002222", types.HiddenUserServer)

	// 1. Simulate hypermeow UnwrapRaw(): outer ViewOnceMessageV2 stripped from evt.Message,
	// inner VideoMessage has NO ViewOnce field, only evt.IsViewOnce + evt.RawMessage retain it.
	unwrappedEvt := (&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: senderJID, IsGroup: true},
			ID:            "vo-unwrapped-1",
			Timestamp:     time.Now(),
		},
		RawMessage: &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{
					VideoMessage: &waE2E.VideoMessage{
						Mimetype:      proto.String("video/mp4"),
						Caption:       proto.String("/vv"),
						DirectPath:    proto.String("/v/t62/vo-video"),
						MediaKey:      []byte{1, 2, 3, 4},
						FileEncSHA256: []byte{5, 6, 7, 8},
					},
				},
			},
		},
	}).UnwrapRaw()

	if !unwrappedEvt.IsViewOnce || hasViewOnceWrapper(unwrappedEvt.Message) {
		t.Fatalf("expected hypermeow UnwrapRaw to strip wrapper and set IsViewOnce=true")
	}

	directDecoded, ok := DecodeMessage(nil, unwrappedEvt)
	if !ok || !directDecoded.IsViewOnce || directDecoded.MediaSource == nil {
		t.Fatalf("expected DecodeMessage to preserve IsViewOnce and MediaSource after UnwrapRaw, got ok=%v msg=%+v", ok, directDecoded)
	}

	bot := &Bot{
		voCache: newViewOnceCache(),
	}
	bot.rememberViewOnce(t.Context(), unwrappedEvt)

	replyEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: senderJID, IsGroup: true},
			ID:            "vv-cmd-unwrapped",
			Timestamp:     time.Now(),
		},
		Message: &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("/vv"),
				ContextInfo: &waE2E.ContextInfo{
					StanzaID: proto.String("vo-unwrapped-1"),
					QuotedMessage: &waE2E.Message{
						VideoMessage: &waE2E.VideoMessage{
							Mimetype:   proto.String("video/mp4"),
							FileSHA256: make([]byte, 32),
							ViewOnce:   proto.Bool(true),
						},
					},
				},
			},
		},
	}
	decodedReply, ok := DecodeMessage(nil, replyEvt)
	if !ok {
		t.Fatal("DecodeMessage should accept /vv reply")
	}
	bot.hydrateQuotedViewOnce(t.Context(), &decodedReply)
	if decodedReply.QuotedMedia == nil || decodedReply.QuotedText != "/vv" {
		t.Fatalf("expected hydrateQuotedViewOnce to restore unwrapped VO video, got media=%v text=%q", decodedReply.QuotedMedia, decodedReply.QuotedText)
	}

	// 2. UnavailableTypeViewOnce marks message unavailable, and PDO resend clears it if media arrives.
	bot.handleUndecryptableMessage(t.Context(), &events.UndecryptableMessage{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: senderJID, IsGroup: true},
			ID:            "vo-unavail-1",
		},
		IsUnavailable:   true,
		UnavailableType: events.UnavailableTypeViewOnce,
	})

	unavailReplyEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: senderJID, IsGroup: true},
			ID:            "vv-cmd-unavail",
			Timestamp:     time.Now(),
		},
		Message: &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("/vv"),
				ContextInfo: &waE2E.ContextInfo{
					StanzaID: proto.String("vo-unavail-1"),
					QuotedMessage: &waE2E.Message{
						ImageMessage: &waE2E.ImageMessage{ViewOnce: proto.Bool(true)},
					},
				},
			},
		},
	}
	unavailDecoded, ok := DecodeMessage(nil, unavailReplyEvt)
	if !ok {
		t.Fatal("DecodeMessage should accept /vv reply for unavailable VO")
	}
	bot.hydrateQuotedViewOnce(t.Context(), &unavailDecoded)
	if !unavailDecoded.QuotedViewOnceUnavailable || unavailDecoded.QuotedMedia != nil {
		t.Fatalf("expected QuotedViewOnceUnavailable=true and nil QuotedMedia, got unavail=%v media=%v", unavailDecoded.QuotedViewOnceUnavailable, unavailDecoded.QuotedMedia)
	}

	// Empty stub in PLACEHOLDER_MESSAGE_RESEND must NOT clear unavailable or cache broken media.
	pdoStub := (&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: senderJID, IsGroup: true},
			ID:            "vo-unavail-1",
		},
		SourceWebMsg:         &waWeb.WebMessageInfo{},
		UnavailableRequestID: "req-1",
		RawMessage: &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{
					ImageMessage: &waE2E.ImageMessage{ViewOnce: proto.Bool(true)},
				},
			},
		},
	}).UnwrapRaw()
	bot.handlePlaceholderResend(t.Context(), pdoStub)

	unavailCheck, _ := DecodeMessage(nil, unavailReplyEvt)
	bot.hydrateQuotedViewOnce(t.Context(), &unavailCheck)
	if !unavailCheck.QuotedViewOnceUnavailable || unavailCheck.QuotedMedia != nil {
		t.Fatalf("stripped PDO stub must not clear unavailable or inject broken media")
	}

	// Valid media in PLACEHOLDER_MESSAGE_RESEND caches credentials and overrides unavailable marker.
	pdoRecovered := (&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: senderJID, IsGroup: true},
			ID:            "vo-unavail-1",
		},
		SourceWebMsg:         &waWeb.WebMessageInfo{},
		UnavailableRequestID: "req-2",
		RawMessage: &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{
					ImageMessage: &waE2E.ImageMessage{
						Mimetype:      proto.String("image/jpeg"),
						DirectPath:    proto.String("/v/t62/pdo-restored"),
						MediaKey:      []byte{9, 8, 7, 6},
						FileEncSHA256: []byte{5, 4, 3, 2},
					},
				},
			},
		},
	}).UnwrapRaw()
	bot.handlePlaceholderResend(t.Context(), pdoRecovered)

	recoveredDecoded, _ := DecodeMessage(nil, unavailReplyEvt)
	bot.hydrateQuotedViewOnce(t.Context(), &recoveredDecoded)
	if recoveredDecoded.QuotedMedia == nil || recoveredDecoded.QuotedViewOnceUnavailable {
		t.Fatalf("expected PDO resend to restore QuotedMedia and clear QuotedViewOnceUnavailable, got media=%v unavail=%v", recoveredDecoded.QuotedMedia, recoveredDecoded.QuotedViewOnceUnavailable)
	}
}

func TestVideoMentionAndResolvePrivacyMention(t *testing.T) {
	// 1. buildVideoMessage sets ContextInfo.MentionedJID when VideoReply.Mentions is provided.
	videoMsg := buildVideoMessage(command.VideoReply{
		Caption:  "👁️ *Auto-View-Once Captured*\nFrom: @917736889417",
		Mentions: []string{"917736889417@s.whatsapp.net"},
	}, whatsmeow.UploadResponse{
		URL:           "https://mmg.whatsapp.net/v/t62/test-video",
		DirectPath:    "/v/t62/test-video",
		MediaKey:      []byte{1, 2, 3},
		FileEncSHA256: []byte{4, 5, 6},
		FileSHA256:    []byte{7, 8, 9},
		FileLength:    100,
	}, nil)
	gotMentions := videoMsg.GetVideoMessage().GetContextInfo().GetMentionedJID()
	if len(gotMentions) != 1 || gotMentions[0] != "917736889417@s.whatsapp.net" {
		t.Fatalf("expected VideoMessage MentionedJID [917736889417@s.whatsapp.net], got %v", gotMentions)
	}

	// 2. resolvePrivacyMention resolves canonical participant JID in destination group and PN in DM.
	groupJID := types.NewJID("120363432211893096", types.GroupServer)
	gs := &groupService{cache: make(map[string]cachedGroupInfo)}
	gs.Prime(&types.GroupInfo{
		JID: groupJID,
		Participants: []types.GroupParticipant{
			{
				JID:         types.NewJID("917736889417", types.DefaultUserServer),
				LID:         types.NewJID("181729092481146", types.HiddenUserServer),
				PhoneNumber: types.NewJID("917736889417", types.DefaultUserServer),
			},
			{
				JID: types.NewJID("225078163808277", types.HiddenUserServer),
				LID: types.NewJID("225078163808277", types.HiddenUserServer),
			},
		},
	})
	bot := &Bot{groups: gs}

	// Group destination: matches LID participant and returns canonical PN participant JID/user.
	j1, u1 := bot.resolvePrivacyMention(t.Context(), groupJID, "181729092481146@lid", "")
	if j1 != "917736889417@s.whatsapp.net" || u1 != "917736889417" {
		t.Fatalf("expected group mention 917736889417@s.whatsapp.net / 917736889417, got %q / %q", j1, u1)
	}

	// Group destination where participant's canonical JID is LID: keeps that LID JID so WhatsApp highlights it.
	j2, u2 := bot.resolvePrivacyMention(t.Context(), groupJID, "225078163808277@lid", "")
	if j2 != "225078163808277@lid" || u2 != "225078163808277" {
		t.Fatalf("expected LID-addressed group mention 225078163808277@lid / 225078163808277, got %q / %q", j2, u2)
	}

	// DM destination: resolves @lid to @s.whatsapp.net via senderAlt.
	dmJID := types.NewJID("918606470200", types.DefaultUserServer)
	j3, u3 := bot.resolvePrivacyMention(t.Context(), dmJID, "181729092481146@lid", "917736889417@s.whatsapp.net")
	if j3 != "917736889417@s.whatsapp.net" || u3 != "917736889417" {
		t.Fatalf("expected DM mention resolved via senderAlt to 917736889417@s.whatsapp.net / 917736889417, got %q / %q", j3, u3)
	}
}
