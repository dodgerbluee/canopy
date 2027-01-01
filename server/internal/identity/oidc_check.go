package identity

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/oauth2"
)

const newProviderScopes = "openid,profile,email"
const maxScopes = 1000

// cleanScopes returns the scopes separated by commas, with openid first because
// there is no sign-in without it. It reports false when one has a character that
// a scope cannot have.
func cleanScopes(text string) (string, bool) {
	scopes := []string{oidc.ScopeOpenID}
	for _, scope := range strings.FieldsFunc(text, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' }) {
		if strings.ContainsFunc(scope, func(c rune) bool { return c <= ' ' || c > '~' || c == '"' || c == '\\' }) {
			return "", false
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	return strings.Join(scopes, ","), true
}

// ProviderCheck is what testing a provider found. Works is nil when the address
// answers, but the client ID and secret could not be checked.
type ProviderCheck struct {
	Works  *bool  `json:"works"`
	Reason string `json:"reason"`
}

func fails(reason string) ProviderCheck {
	no := false
	return ProviderCheck{&no, reason}
}

// Test tries a saved provider, or with draft what is typed in its form, and says
// what is wrong in words. Without an id the form is for a new provider. Nobody
// signs in and nothing is saved.
func (s *OIDC) Test(ctx context.Context, owner, id pgtype.UUID, draft *OIDCInput) (ProviderCheck, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cfg, secret := OIDCSettings{Scopes: newProviderScopes}, ""
	if id.Valid {
		var sealed []byte
		var err error
		if cfg, sealed, err = s.saved(ctx, owner, id); err != nil {
			return ProviderCheck{}, err
		}
		secret, _ = s.box.open(sealed, uuidString(owner))
	}
	if draft == nil && !cfg.HasSecret {
		return fails("Its client secret can’t be read any more. Press Edit and enter it again."), nil
	}
	if draft != nil {
		issuer, client := strings.TrimSpace(draft.Issuer), strings.TrimSpace(draft.ClientID)
		// The saved secret only ever goes to the address it was saved for.
		if draft.ClientSecret != "" || issuer != cfg.Issuer || client != cfg.ClientID {
			secret = draft.ClientSecret
		} else if !cfg.HasSecret && cfg.Revision > 0 {
			return fails("The saved client secret can’t be read any more. Enter it again."), nil
		}
		cfg.Issuer, cfg.ClientID = issuer, client
	}
	return s.check(ctx, cfg, secret), nil
}

// check sends a made-up code: a provider looks at the client first, so only a
// complaint about the code means the client ID and secret are right.
func (s *OIDC) check(ctx context.Context, cfg OIDCSettings, secret string) ProviderCheck {
	if !validOIDCURL(cfg.Issuer) || len(cfg.Issuer) > 2048 {
		return fails("Enter the issuer address, starting with https://. Only localhost may use http://.")
	}
	if !validOIDCURL(s.PublicURL) {
		return fails("Single sign-on needs Canopy itself on HTTPS. Set CANOPY_PUBLIC_URL to its https:// address.")
	}
	// This client follows no redirect, which could take the secret elsewhere.
	ctx = oidc.ClientContext(ctx, s.Client)
	p, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return fails(discoveryProblem(err))
	}
	if !usableProvider(p) {
		return fails("The provider answered, but its sign-in addresses do not use HTTPS.")
	}
	if cfg.ClientID == "" || secret == "" {
		return ProviderCheck{nil, "The address works. Enter the client ID and secret to check those too."}
	}
	// Signing in works with either way of sending the secret, so both are tried.
	var result ProviderCheck
	for _, style := range []oauth2.AuthStyle{oauth2.AuthStyleInHeader, oauth2.AuthStyleInParams} {
		client := s.client(p, cfg, secret)
		client.Endpoint.AuthStyle = style
		_, err := client.Exchange(ctx, "made-up-test-code", oauth2.VerifierOption(oauth2.GenerateVerifier()))
		var refused *oauth2.RetrieveError
		var unreachable *url.Error
		switch {
		case err == nil:
			return fails("The sign-in address accepted a code that does not exist, so something is wrong with it.")
		case errors.As(err, &unreachable):
			return fails("The address works, but its sign-in address did not answer.")
		case !errors.As(err, &refused):
			return fails("The sign-in address gave an answer that makes no sense.")
		case refused.ErrorCode == "invalid_grant":
			yes := true
			return ProviderCheck{&yes, ""}
		case refused.ErrorCode == "invalid_client" || refused.ErrorCode == "unauthorized_client" || refused.Response.StatusCode == 401:
			result = fails("The provider does not accept this client ID and secret.")
		case result.Reason != "":
			// The first way already said more.
		case refused.ErrorCode != "":
			code := []rune(refused.ErrorCode)
			result = ProviderCheck{nil, "The address works, but the client ID and secret could not be checked. The provider answered “" + string(code[:min(60, len(code))]) + "”."}
		default:
			result = fails("The sign-in address gave an answer that makes no sense, with status " + strconv.Itoa(refused.Response.StatusCode) + ".")
		}
	}
	return result
}
