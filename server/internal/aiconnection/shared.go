package aiconnection

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Seal and Open let another owner-configured integration (Home Assistant)
// share the private key file. The associated data binds each ciphertext to
// its own row, so one can never be replayed as another.
func (v *Vault) Seal(secret, purpose string) ([]byte, error) { return v.seal(secret, purpose) }
func (v *Vault) Open(sealed []byte, purpose string) (string, error) {
	return v.open(sealed, purpose)
}

// RestrictedTransport applies the owner-endpoint dial policy: no proxies, no
// link-local or metadata addresses, and nothing but private ones when local.
func RestrictedTransport(local bool) *http.Transport {
	return restrictedTransport(Config{DeploymentLocal: local})
}

// Models asks an OpenAI-compatible or Anthropic service which models it
// serves, so the owner can pick one instead of copying an exact identifier.
func (m *Manager) Models(ctx context.Context, ws pgtype.UUID, in SaveInput) ([]string, error) {
	if in.Model == "" {
		in.Model = "discovery"
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = "discovery"
	}
	if !in.DeploymentLocal && !in.ExternalConsent {
		return nil, invalid("externalConsent", "Allow this hosted service before contacting it.")
	}
	c, _, _, err := m.prepare(ctx, m.Q, ws, in)
	if err != nil {
		return nil, err
	}
	if c.Protocol == Gemini {
		return nil, invalid("protocol", "Model lists are not available for Gemini. Enter the model identifier.")
	}
	if err = m.reserveTest(ws); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiPath(c.Endpoint, "/v1/models", "/models"), nil)
	if err != nil {
		return nil, invalid("endpoint", "Check the API base URL.")
	}
	if c.Protocol == Anthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("x-api-key", c.APIKey)
	} else if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	base := m.Transport
	if base == nil {
		base = restrictedTransport(c)
	}
	client := http.Client{Transport: base, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, invalid("endpoint", "The service did not answer at this address. Inside Docker, use host.docker.internal or the computer's network address, not localhost.")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, invalid("apiKey", "The service rejected this API key.")
	case res.StatusCode != http.StatusOK:
		return nil, invalid("endpoint", "This address does not offer a model list. Check the URL or enter the model identifier.")
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		return nil, invalid("endpoint", "The model list could not be read.")
	}
	out := []string{}
	for _, v := range body.Data {
		if v.ID != "" && len(v.ID) <= 200 && !strings.ContainsAny(v.ID, "\r\n\t") && len(out) < 300 {
			out = append(out, v.ID)
		}
	}
	if len(out) == 0 {
		return nil, invalid("endpoint", "The service is reachable but lists no models. Load a model there first.")
	}
	// The newest Qwen generation first: it is the model Canopy is tuned for.
	sort.SliceStable(out, func(i, j int) bool { return modelRank(out[i]) < modelRank(out[j]) })
	return out, nil
}
func modelRank(id string) int {
	l := strings.ToLower(id)
	switch {
	case strings.Contains(l, "embed") || strings.Contains(l, "rerank"):
		return 3
	case strings.Contains(l, "qwen4") || strings.Contains(l, "qwen-4") || strings.Contains(l, "qwen 4"):
		return 0
	case strings.Contains(l, "qwen"):
		return 1
	}
	return 2
}
