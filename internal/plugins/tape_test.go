package plugins

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

type fakeMediaSource struct {
	att command.Attachment
}

func (f fakeMediaSource) Download(_ context.Context) (command.Attachment, error) {
	return f.att, nil
}

func makeTestWAV(seconds int) []byte {
	const sampleRate = 22050
	numSamples := seconds * sampleRate
	dataSize := numSamples * 2
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	for i := 0; i < numSamples; i++ {
		v := int16(14000 * math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)))
		_ = binary.Write(buf, binary.LittleEndian, v)
	}
	return buf.Bytes()
}

func TestParseTapeArgsPreservesSongNumbersAndExtractsFlags(t *testing.T) {
	p1 := parseTapeArgs([]string{"1989", "Taylor", "Swift"}, false)
	if p1.Query != "1989 Taylor Swift" || p1.StartSec != nil || p1.HasTheme {
		t.Fatalf("unexpected parse for numeric song title: %+v", p1)
	}

	p2 := parseTapeArgs([]string{"crimson", "horizon"}, false)
	if p2.Query != "crimson horizon" || p2.HasTheme {
		t.Fatalf("unexpected parse stealing theme word in song query: %+v", p2)
	}

	p3 := parseTapeArgs([]string{"1:15", "--theme=crimson", "Blinding", "Lights"}, false)
	if p3.Query != "Blinding Lights" || p3.Theme.ID != "crimson" || p3.StartSec == nil || *p3.StartSec != 75 {
		t.Fatalf("unexpected parse with flags & timestamp: %+v", p3)
	}

	p4 := parseTapeArgs([]string{"amber", "45s"}, true)
	if p4.Theme.ID != "amber" || p4.StartSec == nil || *p4.StartSec != 45 || p4.Query != "" {
		t.Fatalf("unexpected !tape arg parse: %+v", p4)
	}

	p5 := parseTapeArgs([]string{"--no-edit", "VOGUE"}, false)
	if p5.EditBypass == nil || *p5.EditBypass || p5.Query != "VOGUE" {
		t.Fatalf("expected --no-edit flag parsed cleanly: %+v", p5)
	}

	p6 := parseTapeArgs([]string{"crimson"}, true)
	if !p6.HasTheme || p6.Theme.ID != "crimson" || p6.Query != "" {
		t.Fatalf("expected bare theme word resolved on quoted mode: %+v", p6)
	}
}

func TestTapeHandlerQuotedAudioAndUsage(t *testing.T) {
	ctx := context.Background()

	// Usage when invoked empty
	var emptyReply command.Reply
	err := tapeHandler(ctx, command.Message{}, nil, func(_ context.Context, r command.Reply) error {
		emptyReply = r
		return nil
	})
	if err != nil || !strings.Contains(emptyReply.Text, "<song name or URL>") || strings.Contains(emptyReply.Text, "play tape") {
		t.Fatalf("unexpected empty !tape reply: err=%v reply=%+v", err, emptyReply)
	}

	// Play empty usage stays MP3-only (no play tape hijack)
	var playEmpty command.Reply
	err = playHandler(ctx, command.Message{}, nil, func(_ context.Context, r command.Reply) error {
		playEmpty = r
		return nil
	})
	if err != nil || !strings.Contains(playEmpty.Text, "<song name or lyrics>") || strings.Contains(playEmpty.Text, "play tape") {
		t.Fatalf("unexpected empty !play reply: err=%v reply=%+v", err, playEmpty)
	}

	// Non-audio sticker rejection
	var stickerReply command.Reply
	err = tapeHandler(ctx, command.Message{
		QuotedSticker: &command.StickerInfo{FileSHA256: "abc", IsAudioSticker: false},
	}, nil, func(_ context.Context, r command.Reply) error {
		stickerReply = r
		return nil
	})
	if err != nil || !strings.Contains(stickerReply.Text, "no embedded sound") {
		t.Fatalf("expected non-audio sticker hint, got err=%v reply=%+v", err, stickerReply)
	}

	// Quoted WAV audio -> renders SonicOS Tape Deck RichHTML
	wav := makeTestWAV(3)
	var deckReply command.Reply
	err = tapeHandler(ctx, command.Message{
		QuotedText: "Voice Note",
		MediaSource: fakeMediaSource{att: command.Attachment{
			Kind:     command.MediaAudio,
			MIMEType: "audio/wav",
			Data:     wav,
		}},
	}, []string{"lime"}, func(_ context.Context, r command.Reply) error {
		deckReply = r
		return nil
	})
	if err != nil {
		t.Fatalf("tapeHandler audio failed: %v", err)
	}
	if deckReply.RichHTML == nil || !strings.Contains(deckReply.RichHTML.HTML, "Voice Note") || !strings.Contains(deckReply.RichHTML.HTML, "#A3E635") {
		t.Fatalf("expected lime RichHTML deck for quoted audio, got: %+v", deckReply)
	}
}
