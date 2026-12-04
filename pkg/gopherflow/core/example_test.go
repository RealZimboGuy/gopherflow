package core_test

import (
	"fmt"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// A parent in its waiting state returns WaitForChildren. The engine loads the children before each run.
func ExampleBaseWorkflow_WaitForChildren() {
	parent := core.BaseWorkflow{WorkflowState: &domain.Workflow{State: "WaitForAll"}}

	parent.SetChildWorkflows([]domain.Workflow{{ID: 7, Status: "FINISHED"}, {ID: 8, Status: "IN_PROGRESS"}})
	ns := parent.WaitForChildren("Done", "SomeFailed", "30 minutes")
	fmt.Println(ns.Name, ns.NextExecutionOffset)

	parent.SetChildWorkflows([]domain.Workflow{{ID: 7, Status: "FINISHED"}, {ID: 8, Status: "FAILED"}})
	ns = parent.WaitForChildren("Done", "SomeFailed", "30 minutes")
	fmt.Println(ns.Name, parent.ChildrenStatus().FailedIDs)

	parent.SetChildWorkflows([]domain.Workflow{{ID: 7, Status: "FINISHED"}, {ID: 8, Status: "FINISHED"}})
	fmt.Println(parent.WaitForChildren("Done", "SomeFailed", "30 minutes").Name)
	// Output:
	// WaitForAll 30 minutes
	// SomeFailed [8]
	// Done
}
