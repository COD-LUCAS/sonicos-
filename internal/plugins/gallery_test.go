package plugins

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/media"
)

func TestNormalizeStoryTarget(t *testing.T) {
	cases := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"@nasa", "https://www.instagram.com/stories/nasa/", false},
		{"user.name_1", "https://www.instagram.com/stories/user.name_1/", false},
		{"https://www.instagram.com/stories/nasa/123456/", "https://www.instagram.com/stories/nasa/123456/", false},
		{"", "", true},
		{"../etc", "", true},
		{"bad user", "", true},
		{"https://youtube.com/watch?v=123", "", true},
	}

	for _, tc := range cases {
		got, err := normalizeStoryTarget(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("normalizeStoryTarget(%q): expected error, got %q", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("normalizeStoryTarget(%q): unexpected error: %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeStoryTarget(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestIsProfileFeedURL(t *testing.T) {
	blocked := []string{
		"https://www.instagram.com/nasa/",
		"https://instagram.com/nasa",
		"https://www.instagram.com/nasa/reels/",
		"https://www.tiktok.com/@nasa",
		"https://x.com/nasa",
		"https://twitter.com/nasa",
	}
	for _, u := range blocked {
		if !isProfileFeedURL(u) {
			t.Fatalf("expected isProfileFeedURL(%q) == true", u)
		}
	}

	allowed := []string{
		"https://www.instagram.com/p/C12345/",
		"https://www.instagram.com/reel/C12345/",
		"https://www.instagram.com/stories/nasa/",
		"https://www.tiktok.com/@nasa/video/12345",
		"https://x.com/nasa/status/12345",
	}
	for _, u := range allowed {
		if isProfileFeedURL(u) {
			t.Fatalf("expected isProfileFeedURL(%q) == false", u)
		}
	}
}

func TestResolveCookiesPath(t *testing.T) {
	t.Setenv("COOKIES_FILE", "")
	t.Setenv("COOKIES_B64", "")
	if got := resolveCookiesPath(); got != "" {
		t.Fatalf("expected empty cookies path when unset, got %q", got)
	}

	cookieFile := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(cookieFile, []byte("# Netscape HTTP Cookie File\n"), 0o600); err != nil {
		t.Fatalf("write cookie file: %v", err)
	}
	t.Setenv("COOKIES_FILE", cookieFile)
	if got := resolveCookiesPath(); got != cookieFile {
		t.Fatalf("expected COOKIES_FILE %q, got %q", cookieFile, got)
	}

	t.Setenv("COOKIES_FILE", "")
	sampleContent := "# Netscape HTTP Cookie File\n.instagram.com\tTRUE\t/\tTRUE\t0\tsessionid\tabc\n"
	t.Setenv("COOKIES_B64", base64.StdEncoding.EncodeToString([]byte(sampleContent)))
	b64Path := resolveCookiesPath()
	if b64Path == "" {
		t.Fatal("expected resolved path for COOKIES_B64")
	}
	t.Cleanup(func() { _ = os.Remove(b64Path) })

	st, err := os.Stat(b64Path)
	if err != nil {
		t.Fatalf("stat b64 cookie file: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", st.Mode().Perm())
	}
	raw, err := os.ReadFile(b64Path)
	if err != nil || string(raw) != sampleContent {
		t.Fatalf("unexpected decoded cookie content: %q (err=%v)", string(raw), err)
	}
}

func TestParseGalleryJSONAndBuildPollOptions(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString(`[2, {"title": "Sunset Carousel", "username": "arshad"}]` + "\n")
	for i := 1; i <= 12; i++ {
		ext := "jpg"
		if i%2 == 0 {
			ext = "mp4"
		}
		fmt.Fprintf(&buf, `[3, "https://cdn.example.com/item%d.%s", {"extension": "%s", "filename": "item%d"}]`+"\n", i, ext, ext, i)
	}

	meta, err := parseGalleryJSON(buf.Bytes(), "fallback")
	if err != nil {
		t.Fatalf("parseGalleryJSON: %v", err)
	}
	if meta.Title != "Sunset Carousel" {
		t.Fatalf("expected title 'Sunset Carousel', got %q", meta.Title)
	}
	if len(meta.Items) != maxGalleryItems {
		t.Fatalf("expected %d capped items, got %d", maxGalleryItems, len(meta.Items))
	}

	opts := buildGalleryPollOptions(meta)
	if len(opts) != maxGalleryItems+1 {
		t.Fatalf("expected %d poll options (Download All + 10 slides), got %d", maxGalleryItems+1, len(opts))
	}
	if opts[0].Kind != "gallery" || opts[0].GalleryRange != "1-10" {
		t.Fatalf("unexpected Download All option: %+v", opts[0])
	}
	if !strings.Contains(opts[1].Label, "Image") || !strings.Contains(opts[2].Label, "Video") {
		t.Fatalf("expected Image then Video slide labels, got %q and %q", opts[1].Label, opts[2].Label)
	}
	seen := make(map[[32]byte]bool)
	for _, opt := range opts {
		if seen[opt.LabelHash] {
			t.Fatalf("duplicate option hash for %q", opt.Label)
		}
		seen[opt.LabelHash] = true
	}
}

func TestSendGalleryFileImageSizeThreshold(t *testing.T) {
	var sent []command.Reply
	capture := func(_ context.Context, r command.Reply) error {
		sent = append(sent, r)
		return nil
	}

	smallImg := &mediaFile{
		Data:     []byte{1, 2, 3},
		Path:     "/tmp/photo.jpg",
		Size:     2 << 20,
		MimeType: "image/jpeg",
	}
	if err := sendGalleryFile(context.Background(), smallImg, "IG Post", "cap", capture); err != nil {
		t.Fatalf("sendGalleryFile small: %v", err)
	}
	if len(sent) != 1 || sent[0].Image == nil || sent[0].Image.FilePath != "/tmp/photo.jpg" {
		t.Fatalf("expected ImageReply for 2MB image, got %+v", sent)
	}

	largeImg := &mediaFile{
		Path:     "/tmp/raw.png",
		Size:     20 << 20,
		MimeType: "image/png",
	}
	if err := sendGalleryFile(context.Background(), largeImg, "IG Post: Raw", "cap", capture); err != nil {
		t.Fatalf("sendGalleryFile large: %v", err)
	}
	if len(sent) != 2 || sent[1].Document == nil || sent[1].Document.FileName != "IG Post- Raw.png" {
		t.Fatalf("expected DocumentReply for 20MB image, got %+v", sent[1])
	}
}

func TestDirectImageDownloadEndToEnd(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBuf.Bytes())
	}))
	defer srv.Close()

	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	mf, err := downloadDirectImage(context.Background(), srv.URL+"/photo.png")
	if err != nil {
		t.Fatalf("downloadDirectImage: %v", err)
	}
	defer mf.Close()

	if mf.MimeType != "image/png" || mf.Path == "" || len(mf.Data) == 0 {
		t.Fatalf("unexpected direct image result: mime=%q path=%q len=%d", mf.MimeType, mf.Path, len(mf.Data))
	}

	var sent []command.Reply
	err = sendGalleryFile(context.Background(), mf, "Test Photo", "cap", func(_ context.Context, r command.Reply) error {
		sent = append(sent, r)
		return nil
	})
	if err != nil || len(sent) != 1 || sent[0].Image == nil || sent[0].Image.FilePath != mf.Path {
		t.Fatalf("expected ImageReply, got err=%v sent=%+v", err, sent)
	}
}

func TestHandleDownloadPollVoteGallerySelection(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}

	tmpDir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	samplePNG := filepath.Join(tmpDir, "fixture.png")
	if err := os.WriteFile(samplePNG, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write fixture png: %v", err)
	}

	sampleMP4 := filepath.Join(tmpDir, "fixture.mp4")
	genCmd := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=160x120:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		"-movflags", "+faststart",
		sampleMP4,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v\n%s", err, string(out))
	}

	mockBin := filepath.Join(tmpDir, "mock-gallery-dl")
	script := fmt.Sprintf(`#!/bin/sh
dest=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -D) dest="$2"; shift 2 ;;
    *) shift ;;
  esac
done
cp %q "$dest/01.png"
cp %q "$dest/02.mp4"
`, samplePNG, sampleMP4)
	if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write mock gallery-dl: %v", err)
	}

	origBin := galleryBin
	galleryBin = mockBin
	t.Cleanup(func() { galleryBin = origBin })

	opts := buildGalleryPollOptions(&galleryMeta{
		Title: "IG Story",
		Items: []galleryItem{
			{Index: 1, Extension: "png", Kind: "image"},
			{Index: 2, Extension: "mp4", Kind: "video"},
		},
	})
	pollID := "poll-gallery-1"
	dlPollStore.Put(pollID, &dlPollSession{
		Chat:      "123@s.whatsapp.net",
		Requester: "123@s.whatsapp.net",
		URL:       "https://www.instagram.com/stories/test/",
		Title:     "IG Story",
		Options:   opts,
	})

	voteMsg := command.Message{
		Chat:   "123@s.whatsapp.net",
		Sender: "123@s.whatsapp.net",
		PollVote: &command.PollVote{
			PollMessageID:  pollID,
			SelectedHashes: [][]byte{opts[0].LabelHash[:]},
		},
	}

	var mu sync.Mutex
	var replies []command.Reply
	err := handleDownloadPollVote(context.Background(), voteMsg, func(_ context.Context, r command.Reply) error {
		mu.Lock()
		replies = append(replies, r)
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("handleDownloadPollVote gallery failed: %v", err)
	}
	if len(replies) != 3 {
		t.Fatalf("expected 3 replies (revoke, status, album), got %d: %+v", len(replies), replies)
	}
	if replies[0].RevokeMessageID != pollID {
		t.Fatalf("expected revoke of %q, got %q", pollID, replies[0].RevokeMessageID)
	}
	if !strings.Contains(replies[1].Text, "Downloading") {
		t.Fatalf("expected downloading status, got %q", replies[1].Text)
	}
	if replies[2].Album == nil || len(replies[2].Album.Items) != 2 {
		t.Fatalf("expected 2-item Album reply, got %+v", replies[2].Album)
	}
	if replies[2].Album.Items[0].Kind != command.MediaImage || replies[2].Album.Items[1].Kind != command.MediaVideo {
		t.Fatalf("expected Image then Video album items, got %+v", replies[2].Album.Items)
	}

	var second []command.Reply
	if err := handleDownloadPollVote(context.Background(), voteMsg, func(_ context.Context, r command.Reply) error {
		second = append(second, r)
		return nil
	}); err != nil {
		t.Fatalf("second vote err: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("expected one-shot poll to ignore second vote, got %d replies", len(second))
	}

	// Ensure media.Info is referenced cleanly.
	_ = media.Info{}
}

func TestResolveProxyURL(t *testing.T) {
	t.Setenv("MEDIA_PROXY", "")
	t.Setenv("TIKTOK_PROXY", "")
	if got := resolveProxyURL("https://www.tiktok.com/@user/video/123"); got != "" {
		t.Fatalf("expected empty proxy when unset, got %q", got)
	}

	t.Setenv("MEDIA_PROXY", "http://127.0.0.1:8080")
	t.Setenv("TIKTOK_PROXY", "socks5://127.0.0.1:1080")

	if got := resolveProxyURL("https://www.tiktok.com/@user/video/123"); got != "socks5h://127.0.0.1:1080" {
		t.Fatalf("expected TIKTOK_PROXY (upgraded to socks5h) for tiktok.com, got %q", got)
	}
	if got := resolveProxyURL("https://vm.tiktok.com/ZM12345/"); got != "socks5h://127.0.0.1:1080" {
		t.Fatalf("expected TIKTOK_PROXY (upgraded to socks5h) for vm.tiktok.com, got %q", got)
	}
	if got := resolveProxyURL("https://www.youtube.com/watch?v=123"); got != "http://127.0.0.1:8080" {
		t.Fatalf("expected MEDIA_PROXY fallback for youtube.com, got %q", got)
	}

	t.Setenv("MEDIA_PROXY", "not-a-valid-proxy")
	t.Setenv("TIKTOK_PROXY", "ftp://127.0.0.1:21")
	if got := resolveProxyURL("https://www.tiktok.com/@user/video/123"); got != "" {
		t.Fatalf("expected invalid proxy URLs to be ignored, got %q", got)
	}
}

func TestParseGalleryJSONTreatsYTDLAndM3U8AsVideo(t *testing.T) {
	raw := `[2, {"title": "Pinterest Pin"}]
[3, "ytdl:https://v1.pinimg.com/videos/iht/hls/clip.m3u8", {"extension": "m3u8"}]`
	meta, err := parseGalleryJSON([]byte(raw), "fallback")
	if err != nil {
		t.Fatalf("parseGalleryJSON: %v", err)
	}
	if len(meta.Items) != 1 || meta.Items[0].Kind != "video" {
		t.Fatalf("expected 1 video item for ytdl/m3u8, got %+v", meta.Items)
	}
}
