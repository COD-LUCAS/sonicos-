package ai

import (
	"context"
	"fmt"
	"strings"
)

const (
	defaultElevenLabsModel   = "eleven_flash_v2_5"
	defaultElevenLabsVoiceID = "21m00Tcm4TlvDq8ikWAM" // Rachel
)

// ElevenLabsVoices maps friendly aliases to premade ElevenLabs voice IDs.
var ElevenLabsVoices = map[string]string{
	"rachel": "21m00Tcm4TlvDq8ikWAM",
	"bella":  "EXAVITQu4vr4xnSDxMaL",
	"antoni": "ErXwobaYiN019PkySvjV",
	"josh":   "TxGEqnHWrfWFTfGW9XjX",
	"adam":   "pNInz6obpgDQGcFmaJgB",
}

// ResolveElevenLabsVoice resolves a friendly alias or raw 20-char ElevenLabs voice ID.
func ResolveElevenLabsVoice(raw string) (voiceID string, label string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultElevenLabsVoiceID, "rachel"
	}
	low := strings.ToLower(trimmed)
	if id, ok := ElevenLabsVoices[low]; ok {
		return id, low
	}
	// Accept direct ElevenLabs alphanumeric voice IDs.
	if len(trimmed) >= 16 && !strings.ContainsAny(trimmed, " /?&") {
		return trimmed, trimmed
	}
	return defaultElevenLabsVoiceID, "rachel"
}

func (m *Manager) synthesizeElevenLabsTTS(ctx context.Context, apiKey, text, voice string) ([]byte, string, string, error) {
	voiceID, label := ResolveElevenLabsVoice(voice)
	payload := map[string]any{
		"text":     text,
		"model_id": defaultElevenLabsModel,
	}
	endpoint := fmt.Sprintf("%s/text-to-speech/%s", strings.TrimRight(m.elevenBase, "/"), voiceID)
	audio, err := m.doPost(ctx, ProviderElevenLabs, endpoint, map[string]string{
		"xi-api-key": apiKey,
		"Accept":     "audio/mpeg",
	}, payload)
	if err != nil {
		return nil, "", "", err
	}
	if len(audio) == 0 {
		return nil, "", "", fmt.Errorf("elevenlabs returned empty audio")
	}
	return audio, "mp3", label, nil
}
