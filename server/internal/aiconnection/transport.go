package aiconnection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type wireMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}
type wirePart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url"`
}
type wireRequest struct {
	Model               string          `json:"model"`
	Messages            []wireMessage   `json:"messages"`
	MaxTokens           int             `json:"max_tokens"`
	MaxCompletionTokens int             `json:"max_completion_tokens"`
	ResponseFormat      json.RawMessage `json:"response_format"`
}
type gateway struct {
	config Config
	base   http.RoundTripper
}

func restrictedTransport(c Config) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("AI endpoint address is invalid")
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, errors.New("AI endpoint could not be resolved")
		}
		return dialChecked(ctx, network, port, ips, c.DeploymentLocal, (&net.Dialer{}).DialContext)
	}
	return t
}
func (m *Manager) Client(c Config) *http.Client {
	base := m.Transport
	if base == nil {
		base = restrictedTransport(c)
	}
	return &http.Client{Transport: &gateway{config: c, base: base}, Timeout: m.Timeout(c), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func apiPath(endpoint, standard, suffix string) string {
	u, _ := url.Parse(endpoint)
	if u.Path == "" || u.Path == "/" {
		return strings.TrimRight(endpoint, "/") + standard
	}
	return strings.TrimRight(endpoint, "/") + suffix
}
func parts(content json.RawMessage) ([]wirePart, error) {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return []wirePart{{Type: "text", Text: text}}, nil
	}
	var list []wirePart
	if json.Unmarshal(content, &list) != nil {
		return nil, errors.New("AI message content is invalid")
	}
	return list, nil
}
func embeddedImage(part wirePart) (string, string, error) {
	if part.ImageURL == nil {
		return "", "", errors.New("AI image is missing")
	}
	prefix, data, ok := strings.Cut(part.ImageURL.URL, ",")
	if !ok || !strings.HasPrefix(prefix, "data:image/") || !strings.HasSuffix(prefix, ";base64") {
		return "", "", errors.New("AI images must use embedded image bytes")
	}
	mime := strings.TrimSuffix(strings.TrimPrefix(prefix, "data:"), ";base64")
	switch mime {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
	default:
		return "", "", errors.New("AI image type is unsupported")
	}
	return mime, data, nil
}
func (g *gateway) RoundTrip(original *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(io.LimitReader(original.Body, (32<<20)+1))
	original.Body.Close()
	if err != nil || len(raw) > 32<<20 {
		return nil, errors.New("AI request exceeds its byte limit")
	}
	var input wireRequest
	if json.Unmarshal(raw, &input) != nil {
		return nil, errors.New("AI request is invalid")
	}
	c := g.config
	target := ""
	var payload any
	if c.Protocol == OpenAI {
		var body map[string]any
		if json.Unmarshal(raw, &body) != nil {
			return nil, errors.New("AI request is invalid")
		}
		body["model"] = c.Model
		if c.TokenLimitField == "MAX_COMPLETION_TOKENS" {
			if limit, ok := body["max_tokens"]; ok {
				body["max_completion_tokens"] = limit
				delete(body, "max_tokens")
			}
			delete(body, "temperature")
		}
		if c.ReasoningEffort != "" {
			body["reasoning_effort"] = c.ReasoningEffort
		} else {
			delete(body, "reasoning_effort")
		}
		target = apiPath(c.Endpoint, "/v1/chat/completions", "/chat/completions")
		payload = body
	} else {
		messages := []map[string]any{}
		system := []string{}
		for _, message := range input.Messages {
			content, err := parts(message.Content)
			if err != nil {
				return nil, err
			}
			blocks := []map[string]any{}
			for _, part := range content {
				if part.Type == "text" {
					if message.Role == "system" {
						system = append(system, part.Text)
						continue
					}
					if c.Protocol == Anthropic {
						blocks = append(blocks, map[string]any{"type": "text", "text": part.Text})
					} else {
						blocks = append(blocks, map[string]any{"text": part.Text})
					}
				} else if part.Type == "image_url" {
					mime, data, err := embeddedImage(part)
					if err != nil {
						return nil, err
					}
					if c.Protocol == Anthropic {
						blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": mime, "data": data}})
					} else {
						blocks = append(blocks, map[string]any{"inlineData": map[string]any{"mimeType": mime, "data": data}})
					}
				} else {
					return nil, errors.New("AI message content type is unsupported")
				}
			}
			if message.Role == "system" {
				continue
			}
			role := message.Role
			if role != "user" && role != "assistant" {
				return nil, errors.New("AI message role is unsupported")
			}
			if c.Protocol == Anthropic {
				messages = append(messages, map[string]any{"role": role, "content": blocks})
			} else {
				if role == "assistant" {
					role = "model"
				}
				messages = append(messages, map[string]any{"role": role, "parts": blocks})
			}
		}
		limit := input.MaxTokens
		if limit == 0 {
			limit = input.MaxCompletionTokens
		}
		if limit <= 0 {
			limit = 1024
		}
		if c.Protocol == Anthropic {
			target = apiPath(c.Endpoint, "/v1/messages", "/messages")
			payload = map[string]any{"model": c.Model, "max_tokens": limit, "system": strings.Join(system, "\n"), "messages": messages}
		} else if c.Protocol == Gemini {
			model := url.PathEscape(strings.TrimPrefix(c.Model, "models/"))
			target = apiPath(c.Endpoint, "/v1beta/models/"+model+":generateContent", "/models/"+model+":generateContent")
			options := map[string]any{"maxOutputTokens": limit}
			if len(input.ResponseFormat) > 0 {
				options["responseMimeType"] = "application/json"
			}
			payload = map[string]any{"systemInstruction": map[string]any{"parts": []map[string]string{{"text": strings.Join(system, "\n")}}}, "contents": messages, "generationConfig": options}
		} else {
			return nil, errors.New("AI provider protocol is unsupported")
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("AI request could not be encoded")
	}
	req, err := http.NewRequestWithContext(original.Context(), http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("AI endpoint is invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	switch c.Protocol {
	case OpenAI:
		if c.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.APIKey)
		}
	case Anthropic:
		req.Header.Set("anthropic-version", "2026-10-21")
		if c.APIKey != "" {
			req.Header.Set("x-api-key", c.APIKey)
		}
	case Gemini:
		if c.APIKey != "" {
			req.Header.Set("x-goog-api-key", c.APIKey)
		}
	}
	response, err := g.base.RoundTrip(req)
	if err != nil {
		return nil, errors.New("AI provider could not be reached")
	}
	defer response.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(reply) > 1<<20 {
		return nil, errors.New("AI response exceeds its byte limit")
	}
	makeResponse := func(body []byte) *http.Response {
		return &http.Response{StatusCode: response.StatusCode, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body)), Request: original}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return makeResponse([]byte(`{"error":"AI provider rejected the request"}`)), nil
	}
	if c.Protocol == OpenAI {
		return makeResponse(reply), nil
	}
	text := ""
	model := c.Model
	finish := "stop"
	if c.Protocol == Anthropic {
		var result struct {
			Model      string                        `json:"model"`
			Content    []struct{ Type, Text string } `json:"content"`
			StopReason string                        `json:"stop_reason"`
		}
		if json.Unmarshal(reply, &result) != nil {
			return nil, errors.New("AI provider returned an unreadable reply")
		}
		for _, block := range result.Content {
			if block.Type == "text" {
				text += block.Text
			}
		}
		if result.Model != "" {
			model = result.Model
		}
		if result.StopReason == "max_tokens" {
			finish = "length"
		}
	} else {
		var result struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string `json:"text"`
						Thought bool   `json:"thought"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
			ModelVersion string `json:"modelVersion"`
		}
		if json.Unmarshal(reply, &result) != nil {
			return nil, errors.New("AI provider returned an unreadable reply")
		}
		if len(result.Candidates) > 0 {
			for _, part := range result.Candidates[0].Content.Parts {
				if !part.Thought {
					text += part.Text
				}
			}
			if result.Candidates[0].FinishReason == "MAX_TOKENS" {
				finish = "length"
			}
		}
		if result.ModelVersion != "" {
			model = result.ModelVersion
		}
	}
	envelope, _ := json.Marshal(map[string]any{"model": model, "choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": text}, "finish_reason": finish}}})
	return makeResponse(envelope), nil
}
