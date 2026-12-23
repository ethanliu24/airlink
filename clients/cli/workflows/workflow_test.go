package workflows

import (
	"testing"

	"github.com/google/uuid"
)

func TestNewWorkflowId(t *testing.T) {
	seen := make(map[WorkflowId]struct{})
	for range 100 {
		id := NewWorkflowId()
		if err := uuid.Validate(string(id)); err != nil {
			t.Fatalf("invalid workflow ID %q: %v", id, err)
		}
		if _, exists := seen[id]; exists {
			t.Fatalf("duplicate workflow ID %q", id)
		}
		seen[id] = struct{}{}
	}
}
