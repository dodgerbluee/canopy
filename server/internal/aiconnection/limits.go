package aiconnection

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	hostedTimeout  = 150 * time.Second
	hostedContext  = 128_000
	defaultLocal   = 5 * time.Minute
	defaultContext = 32_768
	replyTokens    = 8_000 // reasoning models spend output tokens before answering
)

// Timeout is how long one model call may take. Home hardware gets longer.
func (m *Manager) Timeout(c Config) time.Duration {
	if !c.DeploymentLocal {
		return hostedTimeout
	}
	if m.LocalTimeout > 0 {
		return m.LocalTimeout
	}
	return defaultLocal
}

// Room splits a model's context between the reply and the prompt. The prompt
// share is in bytes, at a cautious 2.6 bytes per token because evidence is
// JSON full of identifiers. Each image is charged 1,500 tokens.
func (m *Manager) Room(c Config, images int) (reply, promptBytes int) {
	total := hostedContext
	if c.DeploymentLocal {
		total = defaultContext
		if m.LocalContext > 0 {
			total = m.LocalContext
		}
	}
	reply = min(replyTokens, total/3)
	return reply, max(4_000, int(float64(total-reply-images*1500-300)*2.6))
}

// ReplyJSON finds the JSON object in a chat reply. It tolerates the wrappers
// models add: inline <think> blocks that Qwen-family servers leave in the
// content when no reasoning parser is configured, code fences and prose. When
// no object can be delimited it returns the text unchanged for the caller to
// reject. It never invents content.
func ReplyJSON(s string) json.RawMessage {
	// Braces inside the reasoning would be mistaken for the answer.
	if i := strings.LastIndex(s, "</think>"); i >= 0 {
		s = s[i+len("</think>"):]
	}
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "```") {
		if i := strings.IndexByte(t, '\n'); i >= 0 {
			t = strings.TrimSpace(t[i+1:])
		}
		t = strings.TrimSpace(strings.TrimSuffix(t, "```"))
	}
	start, end := strings.IndexByte(t, '{'), strings.LastIndexByte(t, '}')
	if start >= 0 && end > start {
		if found := t[start : end+1]; json.Valid([]byte(found)) {
			return json.RawMessage(found)
		}
	}
	return json.RawMessage(t)
}
