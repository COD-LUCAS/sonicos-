package ai

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	defaultGeminiTTSModel  = "gemini-2.5-flash-preview-tts"
	defaultGeminiTTSVoice  = "Kore"
	defaultGeminiChatModel = "gemini-2.5-flash"
)

// GeminiVoices lists the 30 prebuilt Gemini TTS voices grouped by gender.
var GeminiVoices = []struct {
	Name   string
	Gender string
	Style  string
}{
	{"Achernar", "Female", "Soft, Higher"},
	{"Aoede", "Female", "Breezy, Middle"},
	{"Autonoe", "Female", "Bright, Middle"},
	{"Callirrhoe", "Female", "Easy-going, Middle"},
	{"Despina", "Female", "Smooth, Middle"},
	{"Erinome", "Female", "Clear, Middle"},
	{"Gacrux", "Female", "Mature, Middle"},
	{"Kore", "Female", "Firm, Middle"},
	{"Laomedeia", "Female", "Upbeat, Higher"},
	{"Leda", "Female", "Youthful, Higher"},
	{"Pulcherrima", "Female", "Forward, Middle"},
	{"Sulafat", "Female", "Warm, Middle"},
	{"Vindemiatrix", "Female", "Gentle, Middle"},
	{"Zephyr", "Female", "Bright, Higher"},
	{"Achird", "Male", "Friendly, Lower-middle"},
	{"Algenib", "Male", "Gravelly, Lower"},
	{"Algieba", "Male", "Smooth, Lower"},
	{"Alnilam", "Male", "Firm, Lower-middle"},
	{"Charon", "Male", "Informative, Lower"},
	{"Enceladus", "Male", "Breathy, Lower"},
	{"Fenrir", "Male", "Excitable, Lower-middle"},
	{"Iapetus", "Male", "Clear, Lower-middle"},
	{"Orus", "Male", "Firm, Lower-middle"},
	{"Puck", "Male", "Upbeat, Middle"},
	{"Rasalgethi", "Male", "Informative, Middle"},
	{"Sadachbia", "Male", "Lively, Lower"},
	{"Sadaltager", "Male", "Knowledgeable, Middle"},
	{"Schedar", "Male", "Even, Lower-middle"},
	{"Umbriel", "Male", "Easy-going, Lower-middle"},
	{"Zubenelgenubi", "Male", "Casual, Lower-middle"},
}

// ResolveGeminiVoice returns a canonical Gemini prebuilt voice name or empty string if unknown.
func ResolveGeminiVoice(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultGeminiTTSVoice, true
	}
	for _, v := range GeminiVoices {
		if strings.EqualFold(v.Name, trimmed) {
			return v.Name, true
		}
	}
	return "", false
}

func formatGeminiPrompt(text, mood string) string {
	mood = strings.TrimSpace(mood)
	if mood == "" {
		return text
	}
	return fmt.Sprintf("Say in a %s tone: %s", mood, text)
}

func (m *Manager) synthesizeGeminiTTS(ctx context.Context, apiKey, text, voice, mood string) ([]byte, string, string, error) {
	resolvedVoice, ok := ResolveGeminiVoice(voice)
	if !ok {
		resolvedVoice = defaultGeminiTTSVoice
	}
	payload := map[string]any{
		"contents": []map[string]any{{
			"parts": []map[string]string{{
				"text": formatGeminiPrompt(text, mood),
			}},
		}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{
				"voiceConfig": map[string]any{
					"prebuiltVoiceConfig": map[string]string{
						"voiceName": resolvedVoice,
					},
				},
			},
		},
	}

	endpoint := fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(m.geminiBase, "/"), defaultGeminiTTSModel)
	respBytes, err := m.doPost(ctx, ProviderGemini, endpoint, map[string]string{
		"x-goog-api-key": apiKey,
	}, payload)
	if err != nil {
		return nil, "", "", err
	}

	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &decoded); err != nil {
		return nil, "", "", fmt.Errorf("gemini decode tts response: %w", err)
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return nil, "", "", fmt.Errorf("gemini returned empty audio response")
	}

	part := decoded.Candidates[0].Content.Parts[0].InlineData
	rawAudio, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil || len(rawAudio) == 0 {
		return nil, "", "", fmt.Errorf("gemini invalid audio base64")
	}

	if len(rawAudio) >= 4 && string(rawAudio[:4]) == "RIFF" {
		return rawAudio, "wav", resolvedVoice, nil
	}
	if strings.Contains(strings.ToLower(part.MIMEType), "mp3") || strings.Contains(strings.ToLower(part.MIMEType), "mpeg") {
		return rawAudio, "mp3", resolvedVoice, nil
	}
	// Gemini TTS returns raw headerless s16le 24 kHz mono PCM by default.
	return pcmToWAV(rawAudio, 24000, 1, 16), "wav", resolvedVoice, nil
}

// pcmToWAV prepends a standard 44-byte RIFF/WAV header to raw linear PCM bytes.
func pcmToWAV(pcm []byte, sampleRate uint32, channels, bitsPerSample uint16) []byte {
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample/8)
	blockAlign := channels * (bitsPerSample / 8)
	dataLen := uint32(len(pcm))

	out := make([]byte, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataLen)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], channels)
	binary.LittleEndian.PutUint32(out[24:28], sampleRate)
	binary.LittleEndian.PutUint32(out[28:32], byteRate)
	binary.LittleEndian.PutUint16(out[32:34], blockAlign)
	binary.LittleEndian.PutUint16(out[34:36], bitsPerSample)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataLen)
	copy(out[44:], pcm)
	return out
}

func (m *Manager) askGemini(ctx context.Context, apiKey, model, systemPrompt string, history []ChatTurn, prompt string, img []byte, imgMIME string) (string, string, error) {
	model = strings.TrimSpace(model)
	if model == "" || strings.HasPrefix(strings.ToLower(model), "llama") {
		model = defaultGeminiChatModel
	}

	contents := make([]map[string]any, 0, len(history)+1)
	for _, turn := range history {
		role := "user"
		if turn.Role == "model" {
			role = "model"
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": []map[string]string{{"text": turn.Text}},
		})
	}

	userParts := []map[string]any{{"text": prompt}}
	if len(img) > 0 {
		mime := strings.TrimSpace(imgMIME)
		if mime == "" {
			mime = "image/jpeg"
		}
		userParts = append(userParts, map[string]any{
			"inlineData": map[string]string{
				"mimeType": mime,
				"data":     base64.StdEncoding.EncodeToString(img),
			},
		})
	}
	contents = append(contents, map[string]any{
		"role":  "user",
		"parts": userParts,
	})

	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": contents,
		"generationConfig": map[string]any{
			"temperature":     0.7,
			"maxOutputTokens": 1200,
		},
	}

	endpoint := fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(m.geminiBase, "/"), model)
	respBytes, err := m.doPost(ctx, ProviderGemini, endpoint, map[string]string{
		"x-goog-api-key": apiKey,
	}, payload)
	if err != nil {
		return "", "", err
	}

	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &decoded); err != nil {
		return "", "", fmt.Errorf("gemini decode chat response: %w", err)
	}
	if len(decoded.Candidates) == 0 {
		return "", "", fmt.Errorf("gemini returned no reply candidates")
	}

	var b strings.Builder
	for _, p := range decoded.Candidates[0].Content.Parts {
		if p.Thought || strings.TrimSpace(p.Text) == "" {
			continue
		}
		b.WriteString(p.Text)
	}
	reply := strings.TrimSpace(b.String())
	if reply == "" {
		return "", "", fmt.Errorf("gemini returned empty reply text")
	}
	return reply, model, nil
}
