package graphql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"canopy/server/internal/platform"
	"canopy/server/internal/transport/graphql/gql"
	httpx "canopy/server/internal/transport/http"
)

// A new field must be given to admins or to everyone on purpose.
func TestEveryRootFieldSaysWhoMayUseIt(t *testing.T) {
	schema := gql.NewExecutableSchema(gql.Config{}).Schema()
	seen := map[string]bool{}
	for _, root := range []*ast.Definition{schema.Query, schema.Mutation} {
		for _, f := range root.Fields {
			seen[f.Name] = true
			if !strings.HasPrefix(f.Name, "__") && adminFields[f.Name] == everyoneFields[f.Name] {
				t.Errorf("%s.%s must be in exactly one of adminFields and everyoneFields", root.Name, f.Name)
			}
		}
	}
	for _, list := range []map[string]bool{adminFields, everyoneFields} {
		for name := range list {
			if !seen[name] {
				t.Errorf("%s is listed but not in the schema", name)
			}
		}
	}
}

// Forgetting to list a field keeps members out of it.
func TestAnUnlistedFieldIsForAdmins(t *testing.T) {
	schema := gqlparser.MustLoadSchema(&ast.Source{Input: `type Query { brandNew: Int tags: Int }`})
	for query, want := range map[string]bool{`{ tags }`: false, `{ tags: brandNew }`: true, `{ __typename tags }`: false} {
		if got := needsAdmin(gqlparser.MustLoadQuery(schema, query).Operations[0].SelectionSet); got != want {
			t.Errorf("%s needs an admin: %v", query, got)
		}
	}
}

func logText(buffer *platform.LogBuffer) (text string) {
	for _, e := range buffer.Recent(slog.LevelDebug, 100) {
		text += e.Level + " " + e.Message + " " + strings.ReplaceAll(e.Detail, "\n", " ") + "\n"
	}
	return text
}

func TestInternalErrorsAreLoggedWithoutPrivateContent(t *testing.T) {
	buffer := platform.NewLogBuffer(10)
	present := logErrors(buffer.Wrap(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ctx := graphql.WithFieldContext(context.Background(), &graphql.FieldContext{Field: graphql.CollectedField{Field: &ast.Field{Alias: "plants", Name: "plants"}}})
	database := &pgconn.PgError{Severity: "ERROR", Code: "22P02", TableName: "plants", Message: `invalid input syntax: "my secret note"`}
	address := &url.Error{Op: "Get", URL: "https://example.com/?api-key=sesame", Err: errors.New("connection refused")}
	for _, cause := range []error{fmt.Errorf("read plants: %w", database), address, errors.New("disk is gone")} {
		if e := present(ctx, internalError(ctx, cause)); e.Message != "Internal error." {
			t.Fatalf("the client was told %q", e.Message)
		}
	}
	present(ctx, errors.New(`no number: "my secret note"`))
	text := logText(buffer)
	for _, want := range []string{
		"ERROR graphql field failed field: plants err: read plants: PostgreSQL error 22P02 plants\n",
		"connection refused", "disk is gone", "WARN graphql field refused field: plants",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret") || strings.Contains(text, "sesame") {
		t.Errorf("private content in the log:\n%s", text)
	}
}

func TestChangesAreLoggedByNameAndPerson(t *testing.T) {
	e := newEnv(t, DefaultLimits())
	buffer := platform.NewLogBuffer(20)
	log := buffer.Wrap(slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := NewHandler(NewResolverFromPool(e.pool, log), DefaultLimits(), log)
	person := httpx.Principal{WorkspaceID: e.wsID, OwnerID: e.ownerID, UserID: e.ownerID, Role: "ADMIN"}
	run := func(query string) {
		t.Helper()
		if _, err := (&AgentExecutor{h}).Execute(t.Context(), person, query, nil); err != nil {
			t.Fatal(err)
		}
	}
	run(`mutation { createTag(input: {label: "Private tag"}) { problems { code } } }`)
	run(`mutation { createTag(input: {label: ""}) { problems { code } } }`)
	run(`{ tags { items { id } } }`)
	text := logText(buffer)
	by := "change: createTag by: " + uuidString(e.ownerID)
	if !strings.Contains(text, "INFO garden changed "+by) || !strings.Contains(text, "WARN garden change refused "+by+" codes: VALIDATION") || strings.Count(text, "\n") != 2 || strings.Contains(text, "Private") {
		t.Fatalf("log:\n%s", text)
	}
}
