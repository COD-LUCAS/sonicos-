package ai

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSynthesizeTTSGeminiWrapsPCMToWAVAndAppliesMood(t *testing.T) {
	var gotKey string
	var gotPrompt string
	var gotVoice string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-goog-api-key")
		var body struct {
			Contents []struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"contents"`
			GenerationConfig struct {
				SpeechConfig struct {
					VoiceConfig struct {
						PrebuiltVoiceConfig struct {
							VoiceName string `json:"voiceName"`
						} `json:"prebuiltVoiceConfig"`
					} `json:"voiceConfig"`
				} `json:"speechConfig"`
			} `json:"generationConfig"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotPrompt = body.Contents[0].Parts[0].Text
		gotVoice = body.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName

		pcm := []byte{1, 2, 3, 4, 5, 6, 7, 8}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]any{{
						"inlineData": map[string]string{
							"mimeType": "audio/L16;codec=pcm;rate=24000",
							"data":     base64.StdEncoding.EncodeToString(pcm),
						},
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	mgr := NewManager()
	mgr.geminiBase = srv.URL
	mgr.ApplyConfig(Settings{GeminiAPIKey: "gem-secret"})

	res, err := mgr.SynthesizeTTS(context.Background(), TTSRequest{
		Text:  "Hello world!",
		Voice: "puck",
		Mood:  "excited",
	})
	if err != nil {
		t.Fatalf("SynthesizeTTS: %v", err)
	}
	if gotKey != "gem-secret" {
		t.Fatalf("expected x-goog-api-key header, got %q", gotKey)
	}
	if gotVoice != "Puck" {
		t.Fatalf("expected canonical voice Puck, got %q", gotVoice)
	}
	if !strings.Contains(gotPrompt, "excited") || !strings.Contains(gotPrompt, "Hello world!") {
		t.Fatalf("expected mood in prompt, got %q", gotPrompt)
	}
	if res.Format != "wav" || res.Provider != ProviderGemini {
		t.Fatalf("unexpected result metadata: %+v", res)
	}
	if len(res.Audio) != 44+8 || string(res.Audio[:4]) != "RIFF" || string(res.Audio[8:12]) != "WAVE" {
		t.Fatalf("expected valid 44-byte WAV header + 8 bytes PCM, got len=%d", len(res.Audio))
	}
	if rate := binary.LittleEndian.Uint32(res.Audio[24:28]); rate != 24000 {
		t.Fatalf("expected 24000 Hz sample rate in WAV header, got %d", rate)
	}
}

func TestSynthesizeTTSFallbackFromRateLimitedGeminiToGroqAndEdge(t *testing.T) {
	gemCalls := 0
	gemSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gemCalls++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("quota exceeded"))
	}))
	defer gemSrv.Close()

	groqCalls := 0
	var groqAuths []string
	var groqInputs []string
	groqSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		groqCalls++
		groqAuths = append(groqAuths, r.Header.Get("Authorization"))
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		groqInputs = append(groqInputs, body["input"])
		_, _ = w.Write([]byte("RIFFmockwav"))
	}))
	defer groqSrv.Close()

	mgr := NewManager()
	mgr.geminiBase = gemSrv.URL
	mgr.groqBase = groqSrv.URL
	mgr.ApplyConfig(Settings{GeminiAPIKey: "gem-secret", GroqAPIKey: "groq-secret"})

	res, err := mgr.SynthesizeTTS(context.Background(), TTSRequest{
		Text: "Testing fallback",
		Mood: "cheerful",
		EdgeFallback: func(context.Context, string, string) ([]byte, error) {
			return []byte("edge-mp3"), nil
		},
	})
	if err != nil {
		t.Fatalf("SynthesizeTTS fallback: %v", err)
	}
	if res.Provider != ProviderGroq || string(res.Audio) != "RIFFmockwav" {
		t.Fatalf("expected Groq fallback result, got %+v", res)
	}

	// Subsequent call while Gemini is cooling down should skip Gemini immediately.
	_, err = mgr.SynthesizeTTS(context.Background(), TTSRequest{Text: "Second call"})
	if err != nil {
		t.Fatalf("second SynthesizeTTS: %v", err)
	}
	if gemCalls != 1 || groqCalls != 2 {
		t.Fatalf("expected Gemini skipped during cooldown (gem=%d groq=%d)", gemCalls, groqCalls)
	}
	if groqAuths[0] != "Bearer groq-secret" || !strings.HasPrefix(groqInputs[0], "[cheerful] ") {
		t.Fatalf("unexpected first groq request: auth=%q input=%q", groqAuths[0], groqInputs[0])
	}
	if groqInputs[1] != "Second call" {
		t.Fatalf("unexpected second groq input: %q", groqInputs[1])
	}

	// Explicit edge fallback when all cloud providers fail.
	mgr2 := NewManager()
	res2, err := mgr2.SynthesizeTTS(context.Background(), TTSRequest{
		Text: "Edge only",
		EdgeFallback: func(context.Context, string, string) ([]byte, error) {
			return []byte("edge-audio"), nil
		},
	})
	if err != nil || res2.Provider != ProviderEdge || string(res2.Audio) != "edge-audio" {
		t.Fatalf("expected edge fallback, got res=%+v err=%v", res2, err)
	}
}

func TestAskMemoryVisionAndPublicStatusMasksKeys(t *testing.T) {
	var turnsSeen int
	var hasImage bool
	gemSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Contents []struct {
				Parts []struct {
					Text       string `json:"text"`
					InlineData *struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"contents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		turnsSeen = len(body.Contents)
		last := body.Contents[len(body.Contents)-1]
		for _, p := range last.Parts {
			if p.InlineData != nil && p.InlineData.Data != "" {
				hasImage = true
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]any{
						{"text": "internal reasoning", "thought": true},
						{"text": "Final answer"},
					},
				},
			}},
		})
	}))
	defer gemSrv.Close()

	mgr := NewManager()
	mgr.geminiBase = gemSrv.URL
	mgr.ApplyConfig(Settings{GeminiAPIKey: "secret-key-123"})

	st := mgr.Status()
	if !st.GeminiConfigured || st.GroqConfigured || st.ElevenLabsConfigured {
		t.Fatalf("unexpected public status: %+v", st)
	}

	res1, err := mgr.Ask(context.Background(), ChatRequest{
		ChatID:    "chat1",
		Prompt:    "What is in this pic?",
		ImageData: []byte("jpegbytes"),
		ImageMIME: "image/jpeg",
	})
	if err != nil || res1.Text != "Final answer" || !hasImage || turnsSeen != 1 {
		t.Fatalf("unexpected first Ask: res=%+v err=%v hasImage=%v turns=%d", res1, err, hasImage, turnsSeen)
	}

	res2, err := mgr.Ask(context.Background(), ChatRequest{
		ChatID: "chat1",
		Prompt: "Follow up",
	})
	if err != nil || res2.Text != "Final answer" || turnsSeen != 3 {
		t.Fatalf("expected 3 turns with memory, got turns=%d res=%+v err=%v", turnsSeen, res2, err)
	}

	resReset, err := mgr.Ask(context.Background(), ChatRequest{ChatID: "chat1", Reset: true})
	if err != nil || resReset.Text == "" {
		t.Fatalf("expected reset confirmation, got %+v err=%v", resReset, err)
	}
	if hist := mgr.snapshotHistory("chat1"); len(hist) != 0 {
		t.Fatalf("expected cleared history, got %+v", hist)
	}
}
