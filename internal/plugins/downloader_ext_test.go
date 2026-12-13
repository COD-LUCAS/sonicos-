package plugins

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/owner"
)

func TestParseDownloadQueryOrURL(t *testing.T) {
	u, q, p := parseDownloadQueryOrURL([]string{"https://youtu.be/dQw4w9WgXcQ", "720p"})
	if u != "https://youtu.be/dQw4w9WgXcQ" || q != "" || p != "720p" {
		t.Fatalf("unexpected URL parse: u=%q q=%q p=%q", u, q, p)
	}

	u2, q2, p2 := parseDownloadQueryOrURL([]string{"lofi", "hip", "hop", "audio"})
	if u2 != "" || q2 != "lofi hip hop" || p2 != "audio" {
		t.Fatalf("unexpected search parse: u=%q q=%q p=%q", u2, q2, p2)
	}

	u3, q3, _ := parseDownloadQueryOrURL([]string{"numb"})
	if u3 != "" || q3 != "numb" {
		t.Fatalf("single non-domain word should be query, got u=%q q=%q", u3, q3)
	}
}

func TestSearchPollAndPlayWithMockYTDLP(t *testing.T) {
	withMockLookup(t, func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	})

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	tmpDir := t.TempDir()
	mockMP3 := filepath.Join(tmpDir, "track.mp3")
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", mockMP3).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg mock mp3: %v\n%s", err, string(out))
	}

	mockBin := filepath.Join(tmpDir, "mock-yt-dlp")
	script := fmt.Sprintf(`#!/bin/sh
out=""
flat=0
target=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --flat-playlist) flat=1; shift ;;
    -o) out="$2"; shift 2 ;;
    *) target="$1"; shift ;;
  esac
done
if [ "$flat" -eq 1 ]; then
  printf '{"entries":[{"id":"abc123","title":"First Track","duration":185,"channel":"Chill"},{"id":"def456","title":"Second Track","duration":240,"channel":"Beats"}]}\n'
  exit 0
fi
if [ -n "$out" ]; then
  dest="${out%%.%%(ext)s}.mp3"
  cp %q "$dest"
  exit 0
fi
printf '{"title":"First Track","duration":185,"formats":[{"format_id":"18","ext":"mp4","vcodec":"avc1","acodec":"mp4a","height":360,"width":640,"filesize":1048576}]}\n'
`, mockMP3)
	if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write mock yt-dlp: %v", err)
	}

	origBin := ytdlpBin
	ytdlpBin = mockBin
	t.Cleanup(func() { ytdlpBin = origBin })

	var polls []*command.PollReply
	replyFn := func(_ context.Context, r command.Reply) error {
		if r.Poll != nil {
			polls = append(polls, r.Poll)
			if r.Poll.OnSent != nil {
				r.Poll.OnSent(fmt.Sprintf("search-poll-%d", len(polls)))
			}
		}
		return nil
	}

	msg := command.Message{
		Chat:   "1203630001@g.us",
		Sender: "15550001111@s.whatsapp.net",
		Group:  true,
	}
	if err := downloadHandler(context.Background(), msg, []string{"chill", "lofi"}, replyFn); err != nil {
		t.Fatalf("downloadHandler query: %v", err)
	}
	if len(polls) != 1 || len(polls[0].Options) != 2 {
		t.Fatalf("expected 1 search poll with 2 options, got %+v", polls)
	}
	if !strings.Contains(polls[0].Options[0], "First Track") {
		t.Fatalf("unexpected search option label: %q", polls[0].Options[0])
	}

	sess, ok := dlPollStore.sessions["search-poll-1"]
	if !ok || len(sess.Options) != 2 {
		t.Fatalf("missing stored search session")
	}

	// Vote on search result 1 -> should open quality Poll!
	voteMsg := msg
	voteMsg.PollVote = &command.PollVote{
		PollMessageID:  "search-poll-1",
		SelectedHashes: [][]byte{sess.Options[0].LabelHash[:]},
	}
	if err := handleDownloadPollVote(context.Background(), voteMsg, replyFn); err != nil {
		t.Fatalf("handleDownloadPollVote search choice: %v", err)
	}
	if len(polls) != 2 {
		t.Fatalf("expected second poll for format selection, got %d", len(polls))
	}

	// !play grabs top audio directly.
	var audioReplies []*command.AudioReply
	audioReplyFn := func(_ context.Context, r command.Reply) error {
		if r.Audio != nil {
			audioReplies = append(audioReplies, r.Audio)
		}
		return nil
	}
	if err := playHandler(context.Background(), msg, []string{"chill", "lofi"}, audioReplyFn); err != nil {
		t.Fatalf("playHandler: %v", err)
	}
	if len(audioReplies) != 1 || len(audioReplies[0].Data) == 0 {
		t.Fatalf("expected audio download from !play, got %+v", audioReplies)
	}
}

func TestAutoDLOptInAndHostMatching(t *testing.T) {
	t.Cleanup(owner.ResetForTest)
	store := openAccessTestStore(t)
	owner.SetMode("public")

	if got := extractAutoDLURL("See docs at https://github.com/org/repo please"); got != "" {
		t.Fatalf("expected github.com ignored by AutoDL, got %q", got)
	}
	if got := extractAutoDLURL("Watch this https://www.instagram.com/reel/ABC123/?igsh=xyz!"); got != "https://www.instagram.com/reel/ABC123/?igsh=xyz" {
		t.Fatalf("expected clean IG reel URL, got %q", got)
	}
	if got := extractAutoDLURL("Check https://youtu.be/dQw4w9WgXcQ."); got != "https://youtu.be/dQw4w9WgXcQ" {
		t.Fatalf("expected youtu.be URL, got %q", got)
	}

	dmMsg := command.Message{
		Chat:            "15550001111@s.whatsapp.net",
		Sender:          "15550001111@s.whatsapp.net",
		ModerationStore: store,
	}
	shields, _ := store.GetShields(context.Background(), dmMsg.Chat)
	if shields.AutoDL {
		t.Fatal("AutoDL must default to false")
	}

	var replies []string
	replyFn := func(_ context.Context, r command.Reply) error {
		replies = append(replies, r.Text)
		return nil
	}
	if err := autoDLCmd(context.Background(), dmMsg, []string{"on"}, replyFn); err != nil {
		t.Fatalf("autoDLCmd on: %v", err)
	}
	shields, _ = store.GetShields(context.Background(), dmMsg.Chat)
	if !shields.AutoDL {
		t.Fatal("expected AutoDL enabled after !autodl on")
	}
}
