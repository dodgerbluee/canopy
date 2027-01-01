package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	candb "canopy/server/db"
	dbgen "canopy/server/db/generated"
	"canopy/server/internal/aiconnection"
	"canopy/server/internal/email"
	"canopy/server/internal/platform"
)

func garden(t *testing.T, c platform.Config) (*Service, *pgxpool.Pool, pgtype.UUID) {
	t.Helper()
	dsn := os.Getenv("PGTEST_DSN")
	if dsn == "" {
		t.Skip("PGTEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("integration_%d", time.Now().UnixNano())
	up, err := candb.AllUp()
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"CREATE SCHEMA " + schema, "SET search_path TO " + schema, up} {
		if _, err := admin.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	pool, err := pgxpool.New(ctx, dsn+"&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	vault, err := aiconnection.LoadVault(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	q, ids := dbgen.New(pool), platform.UUIDv4{}
	owner, err := q.InsertOwner(ctx, dbgen.InsertOwnerParams{ID: ids.New(), PasswordHash: "x"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := q.InsertWorkspace(ctx, dbgen.InsertWorkspaceParams{ID: ids.New(), OwnerID: owner.ID, DisplayName: "Test", Timezone: "UTC", DefaultCurrency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	return New(pool, vault, c), pool, ws.ID
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *aiconnection.Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Fatalf("err = %v, want %s about %q", err, code, field)
	}
}

func TestEmailUsesTheServersValuesUntilSomethingIsSaved(t *testing.T) {
	s, pool, ws := garden(t, platform.Config{SMTPHost: "old.example.com", SMTPPort: 587, SMTPUser: "garden", SMTPPass: "from-the-server", SMTPFrom: "a@example.com", SMTPTo: "b@example.com"})
	ctx := context.Background()
	sending := func() *email.SMTPSender {
		t.Helper()
		sender, _, err := s.Outbox(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := sender.(*email.SMTPSender)
		return out
	}
	if got := sending(); got == nil || got.Host != "old.example.com" || got.Password != "from-the-server" {
		t.Fatalf("server values are not in use: %+v", got)
	}

	in := EmailInput{Email: Email{Host: "old.example.com", Port: 587, Username: "garden", From: "Garden <new@example.com>", To: "b@example.com"}, On: true}
	if err := s.SaveEmail(ctx, ws, in); err != nil {
		t.Fatal(err)
	}
	if got := sending(); got.From != "new@example.com" || got.Password != "from-the-server" {
		t.Fatalf("the password was not kept: %+v", got)
	}
	e, status, err := s.EmailStatus(ctx, ws)
	if err != nil || status != (Status{Source: App, On: true, HasSecret: true, Revision: 1}) || e.From != "new@example.com" {
		t.Fatalf("status = %+v %+v %v", e, status, err)
	}
	var row string
	if err := pool.QueryRow(ctx, "SELECT row_to_json(i)::text || encode(secret_ciphertext, 'escape') FROM integrations i").Scan(&row); err != nil || strings.Contains(row, "from-the-server") {
		t.Fatalf("the password is readable in the database: %v", err)
	}

	problem(t, s.SaveEmail(ctx, ws, in), "CONFLICT", "") // revision 0 is no longer current
	in.Revision = 1
	for _, move := range []func(*EmailInput){func(i *EmailInput) { i.Host = "other.example.com" }, func(i *EmailInput) { i.Port = 2525 }} {
		moved := in
		move(&moved)
		problem(t, s.SaveEmail(ctx, ws, moved), "VALIDATION", "password")
		_, _, err := s.TestEmail(ctx, ws, moved)
		problem(t, err, "VALIDATION", "password")
	}

	in.On = false
	if err := s.SaveEmail(ctx, ws, in); err != nil {
		t.Fatal(err)
	}
	if got := sending(); got != nil {
		t.Fatal("turned off, but the server's values are used")
	}
	problem(t, s.Remove(ctx, ws, EmailKind, 1), "CONFLICT", "")
	if err := s.Remove(ctx, ws, EmailKind, 2); err != nil {
		t.Fatal(err)
	}
	if got := sending(); got == nil || got.From != "a@example.com" {
		t.Fatal("removing did not go back to the server's values")
	}
}

func TestEmailWithoutAnythingIsOff(t *testing.T) {
	s, _, ws := garden(t, platform.Config{})
	if sender, _, err := s.Outbox(context.Background(), ws); sender != nil || err != nil {
		t.Fatalf("sender = %v, err = %v", sender, err)
	}
	if _, status, err := s.EmailStatus(context.Background(), ws); err != nil || status != (Status{Source: None}) {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	good := EmailInput{Email: Email{Host: "mail.example.com", Port: 587, From: "a@example.com", To: "b@example.com"}, On: true}
	for field, change := range map[string]func(*EmailInput){
		"host": func(i *EmailInput) { i.Host = "https://mail.example.com" },
		"port": func(i *EmailInput) { i.Port = 0 },
		"from": func(i *EmailInput) { i.From = "a@example.com\r\nBcc: x@example.com" },
		"to":   func(i *EmailInput) { i.To = "" },
	} {
		in := good
		change(&in)
		problem(t, s.SaveEmail(context.Background(), ws, in), "VALIDATION", field)
	}
}

func TestEmailTestSaysWhyItFailed(t *testing.T) {
	s, _, ws := garden(t, platform.Config{SMTPTimeout: 2 * time.Second})
	in := EmailInput{Email: Email{Host: "127.0.0.1", Port: 1, Username: "garden", From: "a@example.com", To: "b@example.com"}, On: true, Password: "made-up"}
	ok, message, err := s.TestEmail(context.Background(), ws, in)
	if ok || err != nil || !strings.Contains(message, "could not connect to 127.0.0.1:1") || !strings.Contains(message, "refused") || strings.Contains(message, "made-up") {
		t.Fatalf("ok = %v, message = %q, err = %v", ok, message, err)
	}
	if _, status, _ := s.EmailStatus(context.Background(), ws); status.Source != None {
		t.Fatal("a test saved its values")
	}
}

func TestEmailStatusShowsTheLastFailure(t *testing.T) {
	s, pool, ws := garden(t, platform.Config{SMTPHost: "mail.example.com", SMTPPort: 587, SMTPFrom: "a@example.com", SMTPTo: "b@example.com"})
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `WITH n AS (INSERT INTO notifications(id,workspace_id,owner_id,ref_kind,ref_id,dedup_key,channel,title,body) SELECT gen_random_uuid(),id,owner_id,'OCCURRENCE',gen_random_uuid(),'x','EMAIL','t','b' FROM workspace WHERE id=$1 RETURNING id)
		INSERT INTO delivery_attempts(id,notification_id,workspace_id,state,error_code) SELECT gen_random_uuid(),id,$1,'FAILED','auth' FROM n`, ws); err != nil {
		t.Fatal(err)
	}
	if _, status, err := s.EmailStatus(ctx, ws); err != nil || !strings.Contains(status.Error, "username and password") {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	if err := s.SaveEmail(ctx, ws, EmailInput{Email: Email{Host: "mail.example.com", Port: 587, From: "a@example.com", To: "b@example.com"}, On: true}); err != nil {
		t.Fatal(err)
	}
	if _, status, err := s.EmailStatus(ctx, ws); err != nil || status.Error != "" {
		t.Fatalf("an old failure is held against new settings: %+v, %v", status, err)
	}
}

func TestPlantNetKey(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/quota/daily" || r.URL.Query().Get("api-key") != "good&key" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer web.Close()
	s, _, ws := garden(t, platform.Config{PlantNetAPIKey: "server-key", PlantNetBaseURL: web.URL})
	ctx := context.Background()
	inUse := func(want string) {
		t.Helper()
		if key, err := s.PlantNetKey(ctx, ws); err != nil || key != want {
			t.Fatalf("key = %q, err = %v, want %q", key, err, want)
		}
	}
	inUse("server-key")
	if ok, message, err := s.TestPlantNet(ctx, ws, PlantNetInput{On: true}); ok || err != nil || !strings.Contains(message, "did not accept") {
		t.Fatalf("ok = %v, message = %q, err = %v", ok, message, err)
	}
	if ok, _, err := s.TestPlantNet(ctx, ws, PlantNetInput{On: true, Key: "good&key"}); !ok || err != nil {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	inUse("server-key") // a test saves nothing
	if err := s.SavePlantNet(ctx, ws, PlantNetInput{On: true, Key: "good&key"}); err != nil {
		t.Fatal(err)
	}
	inUse("good&key")
	if err := s.SavePlantNet(ctx, ws, PlantNetInput{On: false, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	inUse("")
	if err := s.SavePlantNet(ctx, ws, PlantNetInput{On: true, Revision: 2}); err != nil {
		t.Fatal(err)
	}
	inUse("good&key")

	// With another key file, the saved key can't be opened.
	other, err := aiconnection.LoadVault(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	s.vault = other
	inUse("")
	if status, err := s.PlantNetStatus(ctx, ws); err != nil || status.Error == "" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	problem(t, s.SavePlantNet(ctx, ws, PlantNetInput{On: true, Revision: 3}), "VALIDATION", "apiKey")
	web.Close()
	if _, message, err := s.TestPlantNet(ctx, ws, PlantNetInput{On: true, Key: "good&key", Revision: 3}); err != nil || !strings.Contains(message, "could not connect") || strings.Contains(message, "good") {
		t.Fatalf("message = %q, err = %v", message, err)
	}
}
