package core

import (
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	models "github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// Workflow is the interface that all workflows must implement. Embed [BaseWorkflow] for Setup, then implement
// the rest; GetWorkflowData and GetStateVariables usually return BaseWorkflow's WorkflowState and
// StateVariables.
type Workflow interface {
	// StateTransitions maps each state to the states it may move to. A state that waits (returns itself with
	// a delay) must list itself.
	StateTransitions() map[string][]string
	// InitialState is the state a new workflow starts in, normally the one of type StateStart.
	InitialState() string
	// Description is shown in the console's list of workflow definitions.
	Description() string
	// Setup is called by the engine before each run with the stored workflow row. BaseWorkflow.Setup loads
	// the state variables from it.
	Setup(wf *domain.Workflow)
	GetWorkflowData() *domain.Workflow
	// GetStateVariables returns the map the engine saves after each state. States read and write it.
	GetStateVariables() map[string]string
	// GetAllStates declares every state with its type. Every state named in StateTransitions must be here.
	GetAllStates() []models.WorkflowState
	// GetRetryConfig sets how often, and with what back-off, a state that returns an error is retried.
	GetRetryConfig() models.RetryConfig
}
