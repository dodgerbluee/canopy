package graphql

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"reflect"
	"strings"

	"github.com/99designs/gqlgen/graphql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"canopy/server/internal/transport/graphql/gql"
	httpx "canopy/server/internal/transport/http"
)

// logErrors logs what internalError keeps from the client. Of any other error,
// such as a value that is no number, it logs only where it happened.
func logErrors(log *slog.Logger) graphql.ErrorPresenterFunc {
	return func(ctx context.Context, err error) *gqlerror.Error {
		e := graphql.DefaultErrorPresenter(ctx, err)
		cause := errors.Unwrap(e)
		switch {
		case errors.Is(cause, context.Canceled): // they left the page
		case cause != nil && e.Extensions["code"] == "INTERNAL":
			log.ErrorContext(ctx, "graphql field failed", "field", e.Path.String(), "err", safeCause(cause))
		default:
			log.WarnContext(ctx, "graphql field refused", "field", e.Path.String(), "code", e.Extensions["code"])
		}
		return e
	}
}

// safeCause describes an error without what people wrote. PostgreSQL quotes
// values in its messages, and a web address can hold a key.
func safeCause(err error) string {
	text := err.Error()
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		where := strings.Join(strings.Fields(pg.TableName+" "+pg.ColumnName+" "+pg.ConstraintName), " ")
		text = strings.ReplaceAll(text, pg.Error(), strings.TrimSpace(fmt.Sprintf("PostgreSQL error %s %s", pg.Code, where)))
	}
	var web *url.Error
	if errors.As(err, &web) {
		text = strings.ReplaceAll(text, web.URL, "(address left out)")
	}
	return text[:min(len(text), 500)]
}

// logChanges logs every mutation with who made it and, when it was refused, the
// codes of its problems. Names and ids only: what was entered stays private.
func logChanges(log *slog.Logger) graphql.FieldMiddleware {
	return func(ctx context.Context, next graphql.Resolver) (any, error) {
		out, err := next(ctx)
		field := graphql.GetFieldContext(ctx)
		if field == nil || field.Object != "Mutation" || err != nil {
			return out, err
		}
		by := "agent"
		if p, ok := httpx.PrincipalFrom(ctx); ok && p.UserID.Valid {
			by = uuidString(p.UserID)
		}
		if codes := problemCodes(out); len(codes) > 0 {
			log.WarnContext(ctx, "garden change refused", "change", field.Field.Name, "by", by, "codes", strings.Join(codes, " "))
		} else {
			log.InfoContext(ctx, "garden changed", "change", field.Field.Name, "by", by)
		}
		return out, err
	}
}

// problemCodes reads the Problems that every mutation payload has.
func problemCodes(payload any) (codes []string) {
	v := reflect.Indirect(reflect.ValueOf(payload))
	if v.Kind() != reflect.Struct {
		return nil
	}
	if field := v.FieldByName("Problems"); field.IsValid() {
		if problems, ok := field.Interface().([]*gql.MutationProblem); ok {
			for _, p := range problems {
				codes = append(codes, string(p.Code))
			}
		}
	}
	return codes
}
