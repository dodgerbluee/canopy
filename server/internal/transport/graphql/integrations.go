package graphql

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"canopy/server/internal/integration"
	"canopy/server/internal/transport/graphql/gql"
)

// integrations gives the service and the garden, for an operation that
// access.go already keeps to admins.
func (r *Resolver) integrations(ctx context.Context) (*integration.Service, pgtype.UUID, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, pgtype.UUID{}, err
	}
	if r.Integrations == nil {
		return nil, pgtype.UUID{}, capabilityUnavailable("Integrations")
	}
	return r.Integrations, p.WorkspaceID, nil
}

func (q queryResolver) Integrations(ctx context.Context) (*gql.Integrations, error) {
	s, ws, err := q.r.integrations(ctx)
	if err != nil {
		return nil, err
	}
	out, err := integrationsOut(ctx, s, ws)
	if err != nil {
		return nil, internalError(ctx, err)
	}
	return out, nil
}

func integrationsOut(ctx context.Context, s *integration.Service, ws pgtype.UUID) (*gql.Integrations, error) {
	e, emailStatus, err := s.EmailStatus(ctx, ws)
	if err != nil {
		return nil, err
	}
	plantNet, err := s.PlantNetStatus(ctx, ws)
	if err != nil {
		return nil, err
	}
	return &gql.Integrations{
		Email:    &gql.EmailIntegration{Status: statusOut(emailStatus), Host: e.Host, Port: e.Port, Username: e.Username, From: e.From, To: e.To},
		PlantNet: &gql.PlantNetIntegration{Status: statusOut(plantNet)},
	}, nil
}

func statusOut(s integration.Status) *gql.IntegrationStatus {
	out := &gql.IntegrationStatus{Source: gql.IntegrationSource(s.Source), On: s.On, HasSecret: s.HasSecret, Revision: s.Revision}
	if s.Error != "" {
		out.Error = &s.Error
	}
	return out
}

// saveIntegration runs one change and answers with everything as it is now.
func (m mutationResolver) saveIntegration(ctx context.Context, key *string, change func(*integration.Service, pgtype.UUID) error) (*gql.IntegrationsPayload, error) {
	s, ws, err := m.r.integrations(ctx)
	if err != nil {
		return nil, err
	}
	problems, fatal := aiProblems(ctx, change(s, ws))
	if fatal != nil {
		return nil, fatal
	}
	out := &gql.IntegrationsPayload{Problems: problems, ClientMutationID: key}
	if len(problems) == 0 {
		if out.Integrations, err = integrationsOut(ctx, s, ws); err != nil {
			return nil, internalError(ctx, err)
		}
	}
	return out, nil
}

func (m mutationResolver) testIntegration(ctx context.Context, test func(*integration.Service, pgtype.UUID) (bool, string, error)) (*gql.IntegrationTestPayload, error) {
	s, ws, err := m.r.integrations(ctx)
	if err != nil {
		return nil, err
	}
	ok, message, err := test(s, ws)
	problems, fatal := aiProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	out := &gql.IntegrationTestPayload{Problems: problems}
	if err == nil {
		out.Result = &gql.IntegrationTest{Succeeded: ok, Message: message}
	}
	return out, nil
}

func emailIn(in gql.EmailIntegrationInput) integration.EmailInput {
	return integration.EmailInput{
		Email: integration.Email{Host: in.Host, Port: in.Port, Username: in.Username, From: in.From, To: in.To},
		On:    in.On, Password: deref(in.Password), Revision: in.ExpectedRevision,
	}
}

func plantNetIn(in gql.PlantNetIntegrationInput) integration.PlantNetInput {
	return integration.PlantNetInput{On: in.On, Key: deref(in.APIKey), Revision: in.ExpectedRevision}
}

func (m mutationResolver) SaveEmailIntegration(ctx context.Context, in gql.EmailIntegrationInput, key *string) (*gql.IntegrationsPayload, error) {
	return m.saveIntegration(ctx, key, func(s *integration.Service, ws pgtype.UUID) error {
		return s.SaveEmail(ctx, ws, emailIn(in))
	})
}

func (m mutationResolver) TestEmailIntegration(ctx context.Context, in gql.EmailIntegrationInput) (*gql.IntegrationTestPayload, error) {
	return m.testIntegration(ctx, func(s *integration.Service, ws pgtype.UUID) (bool, string, error) {
		return s.TestEmail(ctx, ws, emailIn(in))
	})
}

func (m mutationResolver) SavePlantNetIntegration(ctx context.Context, in gql.PlantNetIntegrationInput, key *string) (*gql.IntegrationsPayload, error) {
	return m.saveIntegration(ctx, key, func(s *integration.Service, ws pgtype.UUID) error {
		return s.SavePlantNet(ctx, ws, plantNetIn(in))
	})
}

func (m mutationResolver) TestPlantNetIntegration(ctx context.Context, in gql.PlantNetIntegrationInput) (*gql.IntegrationTestPayload, error) {
	return m.testIntegration(ctx, func(s *integration.Service, ws pgtype.UUID) (bool, string, error) {
		return s.TestPlantNet(ctx, ws, plantNetIn(in))
	})
}

func (m mutationResolver) RemoveIntegration(ctx context.Context, kind gql.IntegrationKind, expectedRevision int, key *string) (*gql.IntegrationsPayload, error) {
	return m.saveIntegration(ctx, key, func(s *integration.Service, ws pgtype.UUID) error {
		return s.Remove(ctx, ws, string(kind), expectedRevision)
	})
}

func deref(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
