package models

import (
	"fmt"
	"strconv"
)

// Workflow priorities. Normal work is always claimed first; low-priority work may hold at most
// GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT of a node's workers.
const (
	PriorityNormal = 0
	PriorityLow    = 1
)

// ParsePriority turns the API form ("", "normal" or "low") into a priority. Anything else is an error.
func ParsePriority(s string) (int, error) {
	switch s {
	case "", "normal":
		return PriorityNormal, nil
	case "low":
		return PriorityLow, nil
	}
	return 0, fmt.Errorf("priority must be \"normal\" or \"low\", not %q", s)
}

// PriorityName is the API form of a priority: "normal", "low", or the number for any other value.
func PriorityName(p int) string {
	switch p {
	case PriorityNormal:
		return "normal"
	case PriorityLow:
		return "low"
	}
	return strconv.Itoa(p)
}
