package insights

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestLocalCauseNeverPrintsAddressesOrReplies(t *testing.T) {
	wrapped := &ProviderError{Class: ClassRetryable, Err: &url.Error{Op: "Post", URL: "https://x.test/v2?api-key=hunter2", Err: errors.New("connection refused")}}
	if got := localCause(wrapped); got != "connection refused" {
		t.Fatal(got)
	}
	if got := localCause(&ProviderError{Class: ClassRetryable, Status: 503, Err: errors.New("the owner's note")}); got != "" {
		t.Fatal(got)
	}
	if m := safeFailureMessage(wrapped); strings.Contains(m, "status 0") {
		t.Fatal(m)
	}
}
