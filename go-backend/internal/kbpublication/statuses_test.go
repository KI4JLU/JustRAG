package kbpublication

import (
	"slices"
	"testing"

	"github.com/justrag/go-backend/internal/kbvisibility"
)

// Oracle: openStatuses' doc — a direct publication closes a proposal in
// exactly the states this package treats as open. If the lists drift, a
// direct publication would leave a proposal open (or close a decided one).
func TestOpenStatusesMatchVisibility(t *testing.T) {
	if !slices.Equal(openStatuses, kbvisibility.OpenProposalStatuses) {
		t.Fatalf("openStatuses %v != kbvisibility.OpenProposalStatuses %v", openStatuses, kbvisibility.OpenProposalStatuses)
	}
}
