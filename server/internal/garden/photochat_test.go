package garden

import (
	"testing"

	"canopy/server/internal/insights"
)

func TestEarlierAnswersReachNoNewProvider(t *testing.T) {
	local := insights.ChatStatus{Available: true, Local: true, Model: "qwen4", Origin: "http://10.0.0.2"}
	a := insights.ChatStatus{Available: true, Model: "qwen4", Origin: "https://a.example"}
	b := insights.ChatStatus{Available: true, Model: "qwen4", Origin: "https://b.example"}
	for name, c := range map[string]struct {
		text, vision insights.ChatStatus
		want         bool
	}{
		"photo model at home":              {a, local, true},
		"one hosted model for both":        {a, a, true},
		"home answers, hosted photo model": {local, a, false},
		"same model, another provider":     {a, b, false},
		"no text model":                    {insights.ChatStatus{}, a, false},
	} {
		if got := keepsHistory(c.text, c.vision); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
