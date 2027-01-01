package platform

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// Problem mirrors the frozen MutationProblem contract shape
// (contracts/graphql/shared.graphql) for transport-level errors.
type Problem struct {
	Code            string `json:"code"`
	Field           string `json:"field,omitempty"`
	Message         string `json:"message"`
	CurrentRevision *int64 `json:"currentRevision,omitempty"`
}

type problemEnvelope struct {
	Problems []Problem `json:"problems"`
}

// WriteProblem emits a safe, structured error and logs it by code and path.
// Causes of internal errors are for the caller to log, never for the client.
func WriteProblem(w http.ResponseWriter, r *http.Request, log *slog.Logger, status int, code, message string) {
	path := r.URL.Path[:min(len(r.URL.Path), 200)]
	switch code {
	case "INTERNAL":
		log.Error("internal error", "path", path, "status", status)
		message = "Internal server error"
	case "UNAUTHENTICATED", "SESSION_EXPIRED": // every visit to the sign-in page
		log.Info("request refused", "code", code, "method", r.Method, "path", path)
	case "NOT_FOUND", "NOT_READY", "INVALID_CREDENTIALS": // nothing was refused, or the caller logs more
	default:
		log.Warn("request refused", "code", code, "method", r.Method, "path", path)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problemEnvelope{
		Problems: []Problem{{Code: code, Message: message}},
	})
}
