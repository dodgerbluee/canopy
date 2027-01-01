// Package integration keeps the outside services an admin can set up in the
// app: email and Pl@ntNet. What is saved here wins over the server's
// environment variables, which stay in use until something is saved.
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/aiconnection"
	"canopy/server/internal/platform"
)

const (
	EmailKind    = "EMAIL"
	PlantNetKind = "PLANTNET"
)

// Where the values in use come from.
const (
	None   = "NONE"
	Server = "SERVER"
	App    = "APP"
)

// Status is what every integration tells an admin about itself. The secret is
// never part of it.
type Status struct {
	Source    string
	On        bool
	HasSecret bool
	Revision  int
	Error     string // why it does not work, or empty
}

type Service struct {
	q     *dbgen.Queries
	vault *aiconnection.Vault
	http  *http.Client

	serverEmail    Email
	serverPassword string
	emailTimeout   time.Duration
	serverKey      string
	plantNetURL    string

	mu    sync.Mutex
	tests []time.Time
}

func New(pool *pgxpool.Pool, vault *aiconnection.Vault, c platform.Config) *Service {
	return &Service{
		q: dbgen.New(pool), vault: vault,
		// A key must not follow a redirect to another address.
		http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		serverEmail: Email{
			Host: c.SMTPHost, Port: int(c.SMTPPort), Username: c.SMTPUser, From: c.SMTPFrom, To: c.SMTPTo,
		},
		serverPassword: c.SMTPPass, emailTimeout: c.SMTPTimeout,
		serverKey: c.PlantNetAPIKey, plantNetURL: strings.TrimSuffix(c.PlantNetBaseURL, "/"),
	}
}

func invalid(field, message string) error {
	return &aiconnection.Problem{Code: "VALIDATION", Field: field, Message: message}
}

func changed(revision int) error {
	return &aiconnection.Problem{Code: "CONFLICT", Message: "This was changed somewhere else. Reload the page and try again.", Revision: &revision}
}

// saved is one integration as it is in use, with its secret opened.
type saved struct {
	Status
	secret     string
	sealed     []byte
	unreadable bool
	since      pgtype.Timestamptz
}

// load reads what an admin saved into settings, or reports that nothing was.
func (s *Service) load(ctx context.Context, ws pgtype.UUID, kind string, settings any) (saved, bool, error) {
	row, err := s.q.Integration(ctx, dbgen.IntegrationParams{WorkspaceID: ws, Kind: kind})
	if errors.Is(err, pgx.ErrNoRows) {
		return saved{}, false, nil
	}
	if err != nil {
		return saved{}, false, err
	}
	if err := json.Unmarshal(row.Settings, settings); err != nil {
		return saved{}, false, err
	}
	v := saved{sealed: row.SecretCiphertext, since: row.UpdatedAt}
	v.Status = Status{Source: App, On: row.Enabled, HasSecret: len(row.SecretCiphertext) > 0, Revision: int(row.Revision)}
	if v.secret, err = s.vault.Open(row.SecretCiphertext, purpose(ws, kind)); err != nil {
		v.unreadable = true
	}
	return v, true, nil
}

// purpose ties a sealed secret to one integration, so it opens nowhere else.
func purpose(ws pgtype.UUID, kind string) string {
	id, _ := ws.Value()
	text, _ := id.(string)
	return "integration|" + kind + "|" + text
}

func (s *Service) save(ctx context.Context, ws pgtype.UUID, kind string, on bool, settings any, sealed []byte, expected int) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	_, err = s.q.SaveIntegration(ctx, dbgen.SaveIntegrationParams{
		WorkspaceID: ws, Kind: kind, Enabled: on, Settings: data, SecretCiphertext: sealed, ExpectedRevision: int32(expected),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return changed(expected)
	}
	return err
}

// Remove forgets what was saved in the app. The server's own values, if it has
// any, are used again.
func (s *Service) Remove(ctx context.Context, ws pgtype.UUID, kind string, expected int) error {
	n, err := s.q.RemoveIntegration(ctx, dbgen.RemoveIntegrationParams{WorkspaceID: ws, Kind: kind, Revision: int32(expected)})
	if err == nil && n == 0 {
		return changed(expected)
	}
	return err
}

// secretFor picks the secret to use with new settings: a newly typed one, or
// the one in use when it may be kept.
func (s *Service) secretFor(ws pgtype.UUID, kind, field, typed string, old saved, keep, needed bool) (string, []byte, error) {
	if typed != "" {
		if len(typed) > 1000 || strings.ContainsAny(typed, "\r\n\x00") {
			return "", nil, invalid(field, "That does not look right. Copy it again, without line breaks.")
		}
		sealed, err := s.vault.Seal(typed, purpose(ws, kind))
		return typed, sealed, err
	}
	switch {
	case !old.HasSecret:
		return "", []byte{}, nil
	case !keep:
		return "", nil, invalid(field, "Enter it again, because the address is different. The saved one only goes to the address it was saved for.")
	case old.unreadable && needed:
		return "", nil, invalid(field, "The saved one can't be read any more. Enter it again.")
	case old.Source == App:
		return old.secret, old.sealed, nil
	}
	sealed, err := s.vault.Seal(old.secret, purpose(ws, kind))
	return old.secret, sealed, err
}

// reserveTest keeps the Test buttons from being used to try out addresses or
// passwords in bulk.
func (s *Service) reserveTest() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.tests) > 0 && time.Since(s.tests[0]) > time.Hour {
		s.tests = s.tests[1:]
	}
	if len(s.tests) >= 40 {
		return invalid("", "Too many tests this hour. Try again later.")
	}
	s.tests = append(s.tests, time.Now())
	return nil
}

func clip(text string) string {
	text = strings.ToValidUTF8(strings.Join(strings.Fields(text), " "), "")
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	return text
}
