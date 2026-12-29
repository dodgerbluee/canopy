package aiconnection

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
)

// Probe asks for a tiny JSON answer the way real garden requests do: with room
// to think, JSON mode where the server has it, and an image a vision model can
// name the colour of. It sends no garden data.
func (m *Manager) Probe(ctx context.Context, c Config, vision bool) (bool, string) {
	ask := "Connection test only. Return exactly this JSON object: {\"status\":\"ok\"}."
	content := []map[string]any{}
	if vision {
		if !c.SupportsVision {
			return false, "This connection is not marked as vision-capable."
		}
		ask = "Connection test only. The image is one solid colour. Return exactly this JSON object, with the colour as one lowercase English word: {\"status\":\"ok\",\"color\":\"...\"}."
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": testImage()}})
	}
	content = append([]map[string]any{{"type": "text", "text": ask}}, content...)
	request := map[string]any{"model": c.Model, "max_tokens": 4000, "response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]any{{"role": "system", "content": "You are testing an AI connection. Reply with JSON only. No user garden records are included."}, {"role": "user", "content": content}}}
	status, raw, problem := m.probeOnce(ctx, c, request)
	if problem == "" && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) {
		// Some local servers reject JSON mode. Garden requests fall back too.
		delete(request, "response_format")
		status, raw, problem = m.probeOnce(ctx, c, request)
	}
	switch {
	case problem != "":
		return false, problem
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return false, "The provider rejected authentication. Check the API key and permissions."
	case status == http.StatusNotFound:
		return false, "The provider has no such model or address. Check the model name and the endpoint."
	case status == http.StatusTooManyRequests:
		return false, "The provider is rate-limited. Try again later."
	case status != http.StatusOK && vision:
		return false, fmt.Sprintf("The provider returned HTTP %d. If the model has no image support, turn that off for this connection.", status)
	case status != http.StatusOK:
		return false, fmt.Sprintf("The provider returned HTTP %d. Check the protocol, model and advanced options.", status)
	}
	var envelope struct {
		Choices []struct {
			Message      struct{ Content string }
			FinishReason string `json:"finish_reason"`
		}
	}
	if json.Unmarshal(raw, &envelope) != nil || len(envelope.Choices) == 0 {
		return false, "The provider returned an unreadable completion."
	}
	var result struct {
		Status string `json:"status"`
		Color  string `json:"color"`
	}
	answer := envelope.Choices[0]
	if json.Unmarshal(ReplyJSON(answer.Message.Content), &result) != nil || result.Status != "ok" {
		if answer.FinishReason == "length" {
			return false, "The model used its whole reply on thinking. Lower its reasoning effort or turn thinking off, then test again."
		}
		return false, "The model did not return the expected JSON test response. Check the model and reasoning options."
	}
	if vision && !strings.Contains(strings.ToLower(result.Color), "red") {
		return true, "Connected, but the model could not name the colour of a test image. Photo checks may be unreliable. Confirm that this model supports images."
	}
	if vision {
		return true, "Connected. The model read a test image correctly."
	}
	return true, "Connected. The model returned a valid test response."
}

func (m *Manager) probeOnce(ctx context.Context, c Config, request map[string]any) (int, []byte, string) {
	body, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Origin()+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return 0, nil, "The connection endpoint is invalid."
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := m.Client(c).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, "The model did not answer in time. It may still be loading. Try again in a minute."
		}
		return 0, nil, "Could not reach the provider. Check its address, network access and local-service setting."
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return 0, nil, "The provider response exceeded its limit."
	}
	return response.StatusCode, raw, ""
}

// testImage is a solid red square. Vision models reject or cannot read images
// much smaller than their patch size.
func testImage() string {
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for i := range 128 * 128 {
		img.Set(i%128, i/128, color.RGBA{R: 220, G: 20, B: 20, A: 255})
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
}
