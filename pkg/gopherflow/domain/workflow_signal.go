package domain

import (
	"database/sql"
	"time"
)

// WorkflowSignal is a message sent to a running workflow. The engine delivers it at the start of the
// workflow's next run: Payload (a JSON object of strings) is merged into the state variables and, when
// TargetState is set, the workflow moves to that state. Consumed is set once it has been delivered.
type WorkflowSignal struct {
	ID          int64
	WorkflowID  int64
	Name        string
	Payload     string // JSON object; empty for none
	TargetState string // empty for none
	Created     time.Time
	Consumed    sql.NullTime
}
