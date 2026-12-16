package whatsapp

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const maxIncomingMediaBytes = 50 << 20

type mediaSource struct {
	client   *whatsmeow.Client
	media    whatsmeow.DownloadableMessage
	kind     command.MediaKind
	mimeType string
}

func newMediaSource(client *whatsmeow.Client, evtMessage *waE2E.Message) command.MediaSource {
	if direct := newDirectMediaSource(client, evtMessage); direct != nil {
		return direct
	}
	return newQuotedMediaSource(client, evtMessage)
}

func newDirectMediaSource(client *whatsmeow.Client, evtMessage *waE2E.Message) command.MediaSource {
	media, kind, mimeType := findMedia(evtMessage)
	if media == nil {
		return nil
	}
	norm, _ := normalizeDownloadableMedia(media)
	return &mediaSource{client: client, media: norm, kind: kind, mimeType: mimeType}
}

func newDownloadableDirectMediaSource(client *whatsmeow.Client, evtMessage *waE2E.Message) command.MediaSource {
	media, kind, mimeType := findMedia(evtMessage)
	if media == nil {
		return nil
	}
	norm, downloadable := normalizeDownloadableMedia(media)
	if !downloadable {
		return nil
	}
	return &mediaSource{client: client, media: norm, kind: kind, mimeType: mimeType}
}

func newQuotedMediaSource(client *whatsmeow.Client, evtMessage *waE2E.Message) command.MediaSource {
	if evtMessage == nil {
		return nil
	}
	media, kind, mimeType := findMedia(quotedMessage(evtMessage))
	if media == nil {
		return nil
	}
	norm, downloadable := normalizeDownloadableMedia(media)
	if !downloadable {
		// WhatsApp Desktop strips URL/DirectPath/MediaKey from quoted view-once stubs.
		// Leave nil so hydrateQuotedViewOnce can supply the cached credentials cleanly.
		return nil
	}
	return &mediaSource{client: client, media: norm, kind: kind, mimeType: mimeType}
}

type staticAttachmentSource struct {
	att command.Attachment
}

func (s *staticAttachmentSource) Download(_ context.Context) (command.Attachment, error) {
	return s.att, nil
}

func fillDownloadFields(directPath **string, urlPtr *string, mediaKey *[]byte, ctxInfo *waE2E.ContextInfo) {
	dp := ""
	if directPath != nil && *directPath != nil {
		dp = strings.TrimSpace(**directPath)
	}
	if dp == "" && urlPtr != nil && *urlPtr != "" {
		if u, err := url.Parse(strings.TrimSpace(*urlPtr)); err == nil && u.RequestURI() != "" {
			p := u.RequestURI()
			*directPath = &p
		}
	}
	if mediaKey != nil && len(*mediaKey) == 0 && ctxInfo != nil {
		if key := ctxInfo.GetMediaDomainInfo().GetE2EeMediaKey(); len(key) > 0 {
			*mediaKey = append([]byte(nil), key...)
		}
	}
}

func normalizeDownloadableMedia(media whatsmeow.DownloadableMessage) (whatsmeow.DownloadableMessage, bool) {
	if media == nil {
		return nil, false
	}
	pm, ok := media.(proto.Message)
	if !ok {
		return media, hasDownloadableMedia(media)
	}
	cloned := proto.Clone(pm)
	dl, ok := cloned.(whatsmeow.DownloadableMessage)
	if !ok || dl == nil {
		return media, hasDownloadableMedia(media)
	}
	switch m := dl.(type) {
	case *waE2E.ImageMessage:
		fillDownloadFields(&m.DirectPath, m.URL, &m.MediaKey, m.GetContextInfo())
	case *waE2E.VideoMessage:
		fillDownloadFields(&m.DirectPath, m.URL, &m.MediaKey, m.GetContextInfo())
	case *waE2E.AudioMessage:
		fillDownloadFields(&m.DirectPath, m.URL, &m.MediaKey, m.GetContextInfo())
	case *waE2E.DocumentMessage:
		fillDownloadFields(&m.DirectPath, m.URL, &m.MediaKey, m.GetContextInfo())
	case *waE2E.StickerMessage:
		fillDownloadFields(&m.DirectPath, m.URL, &m.MediaKey, m.GetContextInfo())
	}
	return dl, hasDownloadableMedia(dl)
}

func hasDownloadableMedia(media whatsmeow.DownloadableMessage) bool {
	return media != nil &&
		strings.TrimSpace(media.GetDirectPath()) != "" &&
		len(media.GetMediaKey()) > 0 &&
		len(media.GetFileEncSHA256()) > 0
}

func normalizeAudioForDownload(audio *waE2E.AudioMessage) *waE2E.AudioMessage {
	if audio == nil {
		return nil
	}
	clone, ok := proto.Clone(audio).(*waE2E.AudioMessage)
	if !ok || clone == nil {
		return nil
	}
	fillDownloadFields(&clone.DirectPath, clone.URL, &clone.MediaKey, clone.GetContextInfo())
	return clone
}

func isDownloadableAudio(audio *waE2E.AudioMessage) bool {
	return audio != nil &&
		strings.TrimSpace(audio.GetDirectPath()) != "" &&
		len(audio.GetMediaKey()) > 0 &&
		len(audio.GetFileEncSHA256()) > 0
}

func newAudioMediaSource(client *whatsmeow.Client, audio *waE2E.AudioMessage) command.MediaSource {
	normalized := normalizeAudioForDownload(audio)
	if !isDownloadableAudio(normalized) {
		return nil
	}
	mime := normalized.GetMimetype()
	if strings.TrimSpace(mime) == "" {
		mime = "audio/ogg; codecs=opus"
	}
	return &mediaSource{client: client, media: normalized, kind: command.MediaAudio, mimeType: mime}
}

func newStickerAudioSource(client *whatsmeow.Client, evtMessage *waE2E.Message) command.MediaSource {
	if src := newAudioMediaSource(client, findStickerAudio(evtMessage)); src != nil {
		return src
	}
	if evtMessage != nil {
		return newAudioMediaSource(client, findStickerAudio(quotedMessage(evtMessage)))
	}
	return nil
}

func (s *mediaSource) Download(ctx context.Context) (command.Attachment, error) {
	if sized, ok := s.media.(interface{ GetFileLength() uint64 }); ok && sized.GetFileLength() > maxIncomingMediaBytes {
		return command.Attachment{}, fmt.Errorf("media exceeds %d MiB limit", maxIncomingMediaBytes>>20)
	}
	data, err := s.client.Download(ctx, s.media)
	if err != nil {
		return command.Attachment{}, fmt.Errorf("download WhatsApp media: %w", err)
	}
	if len(data) == 0 {
		return command.Attachment{}, fmt.Errorf("downloaded media is empty")
	}
	if len(data) > maxIncomingMediaBytes {
		return command.Attachment{}, fmt.Errorf("media exceeds %d MiB limit", maxIncomingMediaBytes>>20)
	}
	return command.Attachment{Kind: s.kind, MIMEType: s.mimeType, Data: data}, nil
}

func unwrapMessage(message *waE2E.Message, depth int) *waE2E.Message {
	if message == nil || depth > 6 {
		return message
	}
	for _, inner := range []*waE2E.Message{
		message.GetAudioStickerMessage().GetMessage(),
		message.GetEphemeralMessage().GetMessage(),
		message.GetViewOnceMessage().GetMessage(),
		message.GetViewOnceMessageV2().GetMessage(),
		message.GetViewOnceMessageV2Extension().GetMessage(),
		message.GetDocumentWithCaptionMessage().GetMessage(),
		message.GetLottieStickerMessage().GetMessage(),
		message.GetDeviceSentMessage().GetMessage(),
		message.GetBotInvokeMessage().GetMessage(),
		message.GetGroupStatusMessage().GetMessage(),
		message.GetGroupStatusMessageV2().GetMessage(),
		message.GetAssociatedChildMessage().GetMessage(),
		message.GetEditedMessage().GetMessage(),
	} {
		if inner != nil {
			return unwrapMessage(inner, depth+1)
		}
	}
	return message
}

func findStickerAudio(message *waE2E.Message) *waE2E.AudioMessage {
	unwrapped := unwrapMessage(message, 0)
	if unwrapped == nil {
		return nil
	}
	if st := unwrapped.GetStickerMessage(); st != nil {
		return st.GetAudioMessage()
	}
	return nil
}

func findMedia(message *waE2E.Message) (whatsmeow.DownloadableMessage, command.MediaKind, string) {
	message = unwrapMessage(message, 0)
	if message == nil {
		return nil, "", ""
	}
	if media := message.GetImageMessage(); media != nil {
		return media, command.MediaImage, media.GetMimetype()
	}
	if media := message.GetVideoMessage(); media != nil {
		return media, command.MediaVideo, media.GetMimetype()
	}
	if media := message.GetPtvMessage(); media != nil {
		return media, command.MediaVideo, media.GetMimetype()
	}
	if media := message.GetAudioMessage(); media != nil {
		return media, command.MediaAudio, media.GetMimetype()
	}
	if media := message.GetStickerMessage(); media != nil {
		mime := media.GetMimetype()
		if strings.TrimSpace(mime) == "" {
			mime = "image/webp"
		}
		return media, command.MediaSticker, mime
	}
	if media := message.GetDocumentMessage(); media != nil {
		mimeType := strings.ToLower(strings.TrimSpace(media.GetMimetype()))
		kind := command.MediaKind("")
		switch {
		case strings.HasPrefix(mimeType, "image/"):
			kind = command.MediaImage
		case strings.HasPrefix(mimeType, "video/"):
			kind = command.MediaVideo
		case strings.HasPrefix(mimeType, "audio/"), strings.HasPrefix(mimeType, "application/ogg"), strings.HasPrefix(mimeType, "application/x-ogg"):
			kind = command.MediaAudio
		}
		if kind == "" {
			ext := strings.ToLower(filepath.Ext(strings.TrimSpace(media.GetFileName())))
			var inferredMIME string
			switch ext {
			case ".mp4", ".m4v":
				kind, inferredMIME = command.MediaVideo, "video/mp4"
			case ".mov":
				kind, inferredMIME = command.MediaVideo, "video/quicktime"
			case ".mkv":
				kind, inferredMIME = command.MediaVideo, "video/x-matroska"
			case ".webm":
				kind, inferredMIME = command.MediaVideo, "video/webm"
			case ".3gp", ".avi":
				kind, inferredMIME = command.MediaVideo, "video/"+ext[1:]
			case ".mp3":
				kind, inferredMIME = command.MediaAudio, "audio/mpeg"
			case ".m4a", ".aac":
				kind, inferredMIME = command.MediaAudio, "audio/mp4"
			case ".ogg", ".opus":
				kind, inferredMIME = command.MediaAudio, "audio/ogg"
			case ".wav":
				kind, inferredMIME = command.MediaAudio, "audio/wav"
			case ".flac":
				kind, inferredMIME = command.MediaAudio, "audio/flac"
			case ".jpg", ".jpeg":
				kind, inferredMIME = command.MediaImage, "image/jpeg"
			case ".png":
				kind, inferredMIME = command.MediaImage, "image/png"
			case ".webp":
				kind, inferredMIME = command.MediaImage, "image/webp"
			case ".gif":
				kind, inferredMIME = command.MediaImage, "image/gif"
			}
			if kind != "" && (mimeType == "" || mimeType == "application/octet-stream") {
				mimeType = inferredMIME
			}
		}
		if kind != "" {
			return media, kind, mimeType
		}
	}
	return nil, "", ""
}
