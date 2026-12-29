package insights

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	dbgen "canopy/server/db/generated"

	"canopy/server/internal/aiconnection"
)

// ChatRequest is one bounded background question. Images are asset ids of
// READY photos in the same workspace, sent in the order given.
type ChatRequest struct {
	Workspace      pgtype.UUID
	Feature        string // aiconnection.Garden or aiconnection.Vision
	System, Prompt string
	PhotoAssets    []pgtype.UUID
	RepairOf       string
}

// ChatStatus says whether a feature can run and where its data would go.
type ChatStatus struct {
	Available, Local bool
	Model, Reason    string
	// Origin tells two providers of the same model apart. Never shown.
	Origin string
	// PromptBytes is how much evidence fits this model beside photos and the
	// reply. 0 means no known limit.
	PromptBytes int
}

func (r *ConnectionRouter) ChatStatus(ctx context.Context, ws pgtype.UUID, feature string) ChatStatus {
	selected, err := r.Manager.Resolve(ctx, ws, feature)
	switch {
	case err != nil:
		return ChatStatus{Reason: "Review the selected AI connection in Settings."}
	case selected.Disabled:
		return ChatStatus{Reason: "This AI feature is turned off in Settings."}
	case selected.Config == nil:
		return ChatStatus{Reason: "Connect a model in Settings to turn this on."}
	case feature == aiconnection.Vision && !selected.Config.SupportsVision:
		return ChatStatus{Reason: "The selected model needs image support."}
	}
	images := 0
	if feature == aiconnection.Vision {
		images = 2
	}
	_, room := r.Manager.Room(*selected.Config, images)
	return ChatStatus{Available: true, PromptBytes: room, Local: selected.Config.DeploymentLocal, Model: selected.Config.Model, Origin: selected.Config.Origin()}
}

// Chat resolves the workspace's connection for every call, so changing or
// disabling it in Settings takes effect immediately. The reply is untrusted.
func (r *ConnectionRouter) Chat(ctx context.Context, in ChatRequest) (AnalyzeOutput, error) {
	selected, err := r.Manager.Resolve(ctx, in.Workspace, in.Feature)
	if err != nil || selected.Disabled || selected.Config == nil {
		return AnalyzeOutput{}, &ProviderError{Class: ClassUnavailable, Err: errors.New("no AI connection is available")}
	}
	return r.chat(ctx, *selected.Config, in)
}

func (r *ConnectionRouter) chat(ctx context.Context, c aiconnection.Config, in ChatRequest) (AnalyzeOutput, error) {
	if len(in.PhotoAssets) > 0 && !c.SupportsVision {
		return AnalyzeOutput{}, &ProviderError{Class: ClassUnavailable, Err: errors.New("the selected model has no image support")}
	}
	v, err := NewVisionAnalyzer(c.Origin(), c.APIKey, c.Model, r.Manager.Timeout(c), 1<<20, 15<<20)
	if err != nil {
		return AnalyzeOutput{}, &ProviderError{Class: ClassPermanent, Err: err}
	}
	v.HTTP, v.ReasoningEffort, v.ProviderName = r.Manager.Client(c), c.ReasoningEffort, c.Protocol
	content := []chatPart{{Type: "text", Text: in.Prompt}}
	if len(in.PhotoAssets) > 0 {
		dir, err := os.MkdirTemp("", "canopy-photo-check-")
		if err != nil {
			return AnalyzeOutput{}, &ProviderError{Class: ClassRetryable, Err: err}
		}
		defer func() { _ = os.RemoveAll(dir) }()
		for i, id := range in.PhotoAssets {
			asset, pe := resolveReadyPhotoAsset(ctx, r.Q, id, in.Workspace)
			if pe != nil {
				return AnalyzeOutput{}, pe
			}
			data, mime, pe := adapterPhotoBytes(ctx, r.Q, r.Store, r.SB, dir, i, asset, 15<<20)
			if pe != nil {
				return AnalyzeOutput{}, pe
			}
			content = append(content, chatPart{Type: "image_url", ImageURL: &imageURL{URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)}})
		}
	}
	if in.RepairOf != "" {
		prev := []rune(in.RepairOf)
		if len(prev) > 2000 {
			prev = prev[:2000]
		}
		content = append(content, chatPart{Type: "text", Text: "Your previous reply could not be used: " + string(prev) + "\nReply again with only the JSON object described in the system message."})
	}
	reply, _ := r.Manager.Room(c, len(in.PhotoAssets))
	request := chatRequest{Model: c.Model, MaxTokens: reply, Messages: []chatMsg{{Role: "system", Content: in.System}, {Role: "user", Content: content}}}
	// JSON mode helps small models. A repair goes without it, in case the mode
	// itself is what broke the first reply.
	server := c.Endpoint + "|" + c.Model
	if _, refused := r.noJSONMode.Load(server); !refused && in.RepairOf == "" {
		request.ResponseFormat = map[string]string{"type": "json_object"}
	}
	out, pe := v.complete(ctx, request)
	if pe != nil && request.ResponseFormat != nil && (pe.Status == http.StatusBadRequest || pe.Status == http.StatusUnprocessableEntity) {
		request.ResponseFormat = nil
		if out, pe = v.complete(ctx, request); pe == nil {
			r.noJSONMode.Store(server, true)
		}
	}
	if pe != nil {
		return AnalyzeOutput{}, pe
	}
	// Local servers silently drop the start of a prompt that exceeds their
	// context. No tokenizer packs eight bytes of JSON into every token.
	if sent := len(in.System) + len(in.Prompt); out.PromptTokens > 0 && sent > 6000 && sent > out.PromptTokens*8 {
		out.ShortContext = true
	}
	return out, nil
}

// backgroundMicroUSD is what hosted photo checks and garden briefs may have
// cost since an instant. They share the owner's one monthly ceiling.
func (s *Service) backgroundMicroUSD(ctx context.Context, q *dbgen.Queries, ws pgtype.UUID, since time.Time) (int64, error) {
	n, err := q.GardenAIAttempts(ctx, dbgen.GardenAIAttemptsParams{WorkspaceID: ws, CreatedAt: pgtype.Timestamptz{Time: since, Valid: true}})
	return n.BillableAttempts * s.Limit.AttemptCostMicroUSD, err
}
