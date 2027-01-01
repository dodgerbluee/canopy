package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5/pgtype"
)

type PlantNetInput struct {
	On       bool
	Key      string // empty keeps the saved one
	Revision int
}

func (s *Service) plantNet(ctx context.Context, ws pgtype.UUID) (saved, error) {
	v, ok, err := s.load(ctx, ws, PlantNetKind, &struct{}{})
	if ok || err != nil {
		return v, err
	}
	if s.serverKey == "" {
		return saved{Status: Status{Source: None}}, nil
	}
	return saved{Status: Status{Source: Server, On: true, HasSecret: true}, secret: s.serverKey}, nil
}

func (s *Service) PlantNetStatus(ctx context.Context, ws pgtype.UUID) (Status, error) {
	v, err := s.plantNet(ctx, ws)
	if err == nil && v.On && v.unreadable {
		v.Error = "Its key can't be read any more. Press Edit and enter it again."
	}
	return v.Status, err
}

// PlantNetKey is the key to identify plants with, or empty when it is off.
func (s *Service) PlantNetKey(ctx context.Context, ws pgtype.UUID) (string, error) {
	v, err := s.plantNet(ctx, ws)
	if err != nil || !v.On {
		return "", err
	}
	return v.secret, nil
}

func (s *Service) checkPlantNet(ctx context.Context, ws pgtype.UUID, in PlantNetInput, needed bool) (string, []byte, error) {
	old, err := s.plantNet(ctx, ws)
	if err != nil {
		return "", nil, err
	}
	if old.Revision != in.Revision {
		return "", nil, changed(old.Revision)
	}
	key, sealed, err := s.secretFor(ws, PlantNetKind, "apiKey", in.Key, old, true, needed)
	if err == nil && needed && key == "" {
		err = invalid("apiKey", "Enter your Pl@ntNet API key.")
	}
	return key, sealed, err
}

func (s *Service) SavePlantNet(ctx context.Context, ws pgtype.UUID, in PlantNetInput) error {
	_, sealed, err := s.checkPlantNet(ctx, ws, in, in.On)
	if err != nil {
		return err
	}
	return s.save(ctx, ws, PlantNetKind, in.On, struct{}{}, sealed, in.Revision)
}

// TestPlantNet asks Pl@ntNet what is left of today's quota, which needs a good
// key and sends no photo.
func (s *Service) TestPlantNet(ctx context.Context, ws pgtype.UUID, in PlantNetInput) (bool, string, error) {
	key, _, err := s.checkPlantNet(ctx, ws, in, true)
	if err != nil {
		return false, "", err
	}
	if err := s.reserveTest(); err != nil {
		return false, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.plantNetURL+"/v2/quota/daily?api-key="+url.QueryEscape(key), nil)
	if err != nil {
		return false, "", errors.New("Pl@ntNet address is not valid")
	}
	res, err := s.http.Do(req)
	if err != nil {
		// The error's own text has the whole address, key included.
		var web *url.Error
		if errors.As(err, &web) {
			err = web.Err
		}
		return false, "Canopy could not connect to Pl@ntNet. It said: " + clip(err.Error()), nil
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return true, "Pl@ntNet accepted the key.", nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return false, "Pl@ntNet did not accept this key. Copy it again from your Pl@ntNet account, and check that it allows this server's address.", nil
	case http.StatusTooManyRequests:
		return false, "Pl@ntNet has had too many requests today. Try again tomorrow.", nil
	}
	return false, fmt.Sprintf("Pl@ntNet answered with status %d, so the key could not be checked.", res.StatusCode), nil
}
