package insights

import (
	dbgen "canopy/server/db/generated"
	"canopy/server/internal/aiconnection"
	"canopy/server/internal/media/processor"
	platformmedia "canopy/server/internal/platform/media"
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"sync"
)

// ConnectionRouter resolves a workspace's explicit selection for every attempt.
// Resolution errors and disabled selections fail closed; defaults retain the
// established deployment adapter, including local OCR and PlantNet.
type ConnectionRouter struct {
	Manager     *aiconnection.Manager
	Fallback    Port
	Q           *dbgen.Queries
	Store       platformmedia.Store
	SB          processor.Sandbox
	OCRLangs    string
	OCRMaxPages int
	// PlantNetKey is the garden's Pl@ntNet key, or empty when it is off.
	PlantNetKey func(ctx context.Context, ws pgtype.UUID) (string, error)
	PlantNetURL string
	// noJSONMode remembers servers that refused response_format.
	noJSONMode sync.Map
}

func WithConnections(m *aiconnection.Manager, fallback Port, pool *pgxpool.Pool, store platformmedia.Store, sb processor.Sandbox, langs string, pages int) *ConnectionRouter {
	return &ConnectionRouter{Manager: m, Fallback: fallback, Q: dbgen.New(pool), Store: store, SB: sb, OCRLangs: langs, OCRMaxPages: pages}
}

// plantNet is the garden's own identifier, or nil to leave it to the fallback.
func (r *ConnectionRouter) plantNet(ctx context.Context, ws pgtype.UUID) (*PlantNet, error) {
	if r.PlantNetKey == nil {
		return nil, nil
	}
	key, err := r.PlantNetKey(ctx, ws)
	if err != nil || key == "" {
		return nil, err
	}
	return &PlantNet{BaseURL: r.PlantNetURL, APIKey: key, Q: r.Q, Store: r.Store, SB: r.SB}, nil
}
func featureFor(c Capability) string {
	switch c {
	case CapTextAnalyzer:
		return aiconnection.Garden
	case CapVisionAnalyzer:
		return aiconnection.Vision
	case CapReceiptExtractor:
		return aiconnection.Receipt
	}
	return ""
}
func (r *ConnectionRouter) Capabilities(ctx context.Context) map[Capability]CapabilityStatus {
	caps := r.Fallback.Capabilities(ctx)
	ws, err := aiconnection.Workspace(ctx)
	if err != nil {
		return caps
	}
	if p, err := r.plantNet(ctx, ws); err != nil {
		caps[CapPlantIdentifier] = CapabilityStatus{Reason: "Pl@ntNet could not be loaded."}
	} else if p != nil {
		caps[CapPlantIdentifier] = p.Capabilities(ctx)[CapPlantIdentifier]
	}
	for _, cap := range []Capability{CapTextAnalyzer, CapVisionAnalyzer, CapReceiptExtractor} {
		selected, err := r.Manager.Resolve(ctx, ws, featureFor(cap))
		if err != nil {
			caps[cap] = CapabilityStatus{Reason: "Review the selected AI connection in Settings."}
			continue
		}
		if !selected.Explicit {
			continue
		}
		if selected.Disabled || selected.Config == nil {
			caps[cap] = CapabilityStatus{Reason: "This AI feature is turned off in Settings."}
			continue
		}
		c := selected.Config
		if cap != CapTextAnalyzer && !c.SupportsVision {
			caps[cap] = CapabilityStatus{Reason: "The selected connection needs image support."}
			continue
		}
		caps[cap] = CapabilityStatus{Available: true, Model: c.Model, ExternalData: !c.DeploymentLocal}
	}
	return caps
}
func (r *ConnectionRouter) Analyze(ctx context.Context, in AnalyzeInput) (AnalyzeOutput, error) {
	var ws pgtype.UUID
	if ws.Scan(in.WorkspaceID) != nil {
		return AnalyzeOutput{}, errors.New("invalid analysis workspace")
	}
	feature := featureFor(in.Capability)
	if feature == "" {
		if in.Capability == CapPlantIdentifier {
			if p, err := r.plantNet(ctx, ws); err != nil {
				return AnalyzeOutput{}, &ProviderError{Class: ClassRetryable, Err: err}
			} else if p != nil {
				return p.Analyze(ctx, in)
			}
		}
		return r.Fallback.Analyze(ctx, in)
	}
	selected, err := r.Manager.Resolve(ctx, ws, feature)
	if err != nil || selected.Disabled {
		return AnalyzeOutput{}, &ProviderError{Class: ClassUnavailable, Err: errors.New("The selected AI connection is unavailable.")}
	}
	if !selected.Explicit {
		return r.Fallback.Analyze(ctx, in)
	}
	if selected.Config == nil {
		return AnalyzeOutput{}, &ProviderError{Class: ClassUnavailable}
	}
	c := *selected.Config
	if in.Capability != CapTextAnalyzer && !c.SupportsVision {
		return AnalyzeOutput{}, &ProviderError{Class: ClassUnavailable}
	}
	v, err := NewVisionAnalyzer(c.Origin(), c.APIKey, c.Model, r.Manager.Timeout(c), 1<<20, 15<<20)
	if err != nil {
		return AnalyzeOutput{}, err
	}
	v.HTTP = r.Manager.Client(c)
	v.Q = r.Q
	v.Store = r.Store
	v.SB = r.SB
	v.External = !c.DeploymentLocal
	v.ReasoningEffort = c.ReasoningEffort
	v.ProviderName = c.Protocol
	if in.Capability == CapReceiptExtractor {
		return (&ReceiptVision{Vision: v, OCR: &ReceiptOCR{Q: r.Q, Store: r.Store, SB: r.SB, Langs: r.OCRLangs, MaxPages: r.OCRMaxPages}}).Analyze(ctx, in)
	}
	if in.Capability == CapVisionAnalyzer {
		return v.Analyze(ctx, in)
	}
	messages, err := historyMessages(in)
	if err != nil {
		return AnalyzeOutput{}, &ProviderError{Class: ClassPermanent, Err: err}
	}
	out, pe := v.complete(ctx, chatRequest{Model: c.Model, MaxTokens: 4000, Messages: messages})
	if pe != nil {
		return out, pe
	}
	return out, nil
}
