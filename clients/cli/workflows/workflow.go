package workflows

import "github.com/google/uuid"

type WorkflowId string

func NewWorkflowId() WorkflowId {
	return WorkflowId(uuid.NewString())
}
