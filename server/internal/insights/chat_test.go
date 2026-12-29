package insights

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"canopy/server/internal/aiconnection"
)

type wire func(*http.Request) (*http.Response, error)

func (f wire) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func localRouter(t *testing.T, handle func(body string) (int, string)) *ConnectionRouter {
	t.Helper()
	m := &aiconnection.Manager{Transport: wire(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		code, reply := handle(string(raw))
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	return &ConnectionRouter{Manager: m}
}
func completion(content, finish string, promptTokens int) string {
	raw, _ := json.Marshal(map[string]any{"model": "qwen4", "choices": []any{map[string]any{"message": map[string]string{"content": content}, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": promptTokens}})
	return string(raw)
}

var home = aiconnection.Config{Protocol: aiconnection.OpenAI, Endpoint: "http://127.0.0.1:1", Model: "qwen4", DeploymentLocal: true}

func TestChatFallsBackFromJSONModeOnce(t *testing.T) {
	refused, sent := 0, 0
	r := localRouter(t, func(body string) (int, string) {
		sent++
		if strings.Contains(body, `"response_format"`) {
			refused++
			return 400, `{}`
		}
		return 200, completion("<think>hm {</think>{\"answer\":\"ok\"}", "stop", 10)
	})
	for range 2 {
		out, err := r.chat(context.Background(), home, ChatRequest{Workspace: pgtype.UUID{}, System: "s", Prompt: "p"})
		if err != nil || string(out.Raw) != `{"answer":"ok"}` {
			t.Fatal(string(out.Raw), err)
		}
	}
	if refused != 1 || sent != 3 {
		t.Fatalf("a refusing server should be asked once: refused %d of %d", refused, sent)
	}
}

func TestChatNoticesACutPrompt(t *testing.T) {
	tokens := 2048
	r := localRouter(t, func(string) (int, string) { return 200, completion(`{}`, "stop", tokens) })
	ask := ChatRequest{System: "s", Prompt: strings.Repeat("evidence ", 5000)}
	if out, err := r.chat(context.Background(), home, ask); err != nil || !out.ShortContext {
		t.Fatal("45 kB read as 2,048 tokens went unnoticed", err)
	}
	tokens = 11_000
	if out, err := r.chat(context.Background(), home, ask); err != nil || out.ShortContext {
		t.Fatal("a whole prompt was called short", err)
	}
	r = localRouter(t, func(string) (int, string) { return 200, completion("", "length", 0) })
	_, err := r.chat(context.Background(), home, ask)
	if pe, ok := err.(*ProviderError); !ok || !pe.CutOff {
		t.Fatalf("a reply spent on thinking needs its own reason: %v", err)
	}
}
