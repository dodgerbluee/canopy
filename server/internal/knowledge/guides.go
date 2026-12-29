package knowledge

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"canopy/server/internal/garden"
)

// SeasonalGuides offers this garden's cited facts to the garden watch. It
// returns nothing while the owner has regional knowledge switched off.
func SeasonalGuides(s *Service) func(context.Context, pgtype.UUID) ([]garden.Guide, error) {
	return func(ctx context.Context, ws pgtype.UUID) ([]garden.Guide, error) {
		if s == nil {
			return nil, nil
		}
		g, err := s.Garden(ctx, ws, time.Now().Year())
		if err != nil || !g.Settings.Enabled {
			return nil, err
		}
		out := []garden.Guide{}
		for _, p := range g.Plants {
			for _, f := range p.Facts {
				out = append(out, garden.Guide{ID: f.ID, PlantID: p.PlantID, Text: p.Name + ": " + f.Label + ". " + f.Summary, Publisher: f.Publisher, URL: f.SourceURL, Months: f.Months})
			}
		}
		return out, nil
	}
}
