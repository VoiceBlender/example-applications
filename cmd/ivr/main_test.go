package main

import "testing"

func TestAgentConfigValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     agentConfig
		wantErr bool
	}{
		{"deepgram", agentConfig{provider: "deepgram"}, false},
		{"elevenlabs with agent", agentConfig{provider: "elevenlabs", elevenLabsAgentID: "agent_1"}, false},
		{"elevenlabs without agent", agentConfig{provider: "elevenlabs"}, true},
		{"unknown provider", agentConfig{provider: "vapi"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.validate(); (err != nil) != tc.wantErr {
				t.Fatalf("validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestTTSAPIKey(t *testing.T) {
	cases := []struct {
		name                  string
		ttsKey, elKey, ttsPrv string
		want                  string
	}{
		{"explicit TTS key wins", "tts", "el", "", "tts"},
		{"elevenlabs falls back", "", "el", "", "el"},
		{"other provider no fallback", "", "el", "azure", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TTS_API_KEY", tc.ttsKey)
			t.Setenv("ELEVENLABS_API_KEY", tc.elKey)
			t.Setenv("TTS_PROVIDER", tc.ttsPrv)
			if got := ttsAPIKey(); got != tc.want {
				t.Fatalf("ttsAPIKey() = %q, want %q", got, tc.want)
			}
		})
	}
}
