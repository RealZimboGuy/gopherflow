package maintenance

import (
	"fmt"
	"math"
	"strconv"
)

// WorkflowType is the registered type name of the built-in maintenance workflow.
const WorkflowType = "gopherflowMaintenance"

const (
	StateInit     = "Init"
	StateMaintain = "Maintain"
	StateFinish   = "Finish"
)

const (
	VarArchiveAfterDays        = "archiveAfterDays"
	VarDeleteArchivedAfterDays = "deleteArchivedAfterDays"
	VarRunIntervalMinutes      = "runIntervalMinutes"
	VarBatchSize               = "batchSize"
	VarMaxActionsPerWorkflow   = "maxActionsPerWorkflow"
)

// Upper bounds that keep time arithmetic from overflowing.
const (
	MaxDays               = 36500   // about 100 years
	MaxRunIntervalMinutes = 525600  // one year
	MaxActionsCap         = 1000000 // per-workflow action cap
	maxBatchSize          = 500     // the repository clamps to this anyway
)

const (
	defaultArchiveAfterDays        = 30
	defaultDeleteArchivedAfterDays = 365
	defaultRunIntervalMinutes      = 60
	defaultBatchSize               = 500
	defaultMaxActionsPerWorkflow   = 1000
)

// DefaultStateVars returns the five state variables with their default values.
func DefaultStateVars() map[string]string {
	return map[string]string{
		VarArchiveAfterDays:        strconv.Itoa(defaultArchiveAfterDays),
		VarDeleteArchivedAfterDays: strconv.Itoa(defaultDeleteArchivedAfterDays),
		VarRunIntervalMinutes:      strconv.Itoa(defaultRunIntervalMinutes),
		VarBatchSize:               strconv.Itoa(defaultBatchSize),
		VarMaxActionsPerWorkflow:   strconv.Itoa(defaultMaxActionsPerWorkflow),
	}
}

// ExternalID is the external id of the maintenance instance for an executor group.
func ExternalID(executorGroup string) string {
	return WorkflowType + ":" + executorGroup
}

// Config is the parsed form of the maintenance state variables. A zero
// ArchiveAfterDays, DeleteArchivedAfterDays or MaxActionsPerWorkflow means the
// step is off.
type Config struct {
	ArchiveAfterDays        int
	DeleteArchivedAfterDays int
	RunIntervalMinutes      int
	BatchSize               int
	MaxActionsPerWorkflow   int
	Problems                []string
}

// ParseConfig reads the state variables, applying defaults for missing keys and
// recording a problem for each value that is not a non-negative integer.
func ParseConfig(vars map[string]string) Config {
	var c Config
	// steps: missing = default, 0/empty = off, invalid = off + problem
	step := func(name string, def, max int) int {
		v, ok := vars[name]
		if !ok {
			return def
		}
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > max {
			c.Problems = append(c.Problems, fmt.Sprintf("%s: invalid value %q", name, v))
			return 0
		}
		return n
	}
	// sizes: missing, 0, empty or invalid = default (invalid also a problem)
	size := func(name string, def, max int) int {
		v, ok := vars[name]
		if !ok || v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > max {
			c.Problems = append(c.Problems, fmt.Sprintf("%s: invalid value %q", name, v))
			return def
		}
		if n == 0 {
			return def
		}
		return n
	}
	c.ArchiveAfterDays = step(VarArchiveAfterDays, defaultArchiveAfterDays, MaxDays)
	c.DeleteArchivedAfterDays = step(VarDeleteArchivedAfterDays, defaultDeleteArchivedAfterDays, MaxDays)
	c.RunIntervalMinutes = size(VarRunIntervalMinutes, defaultRunIntervalMinutes, MaxRunIntervalMinutes)
	c.BatchSize = size(VarBatchSize, defaultBatchSize, math.MaxInt)
	if c.BatchSize > maxBatchSize {
		c.BatchSize = maxBatchSize
	}
	c.MaxActionsPerWorkflow = step(VarMaxActionsPerWorkflow, defaultMaxActionsPerWorkflow, MaxActionsCap)
	return c
}
