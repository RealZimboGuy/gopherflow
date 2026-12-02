package domain

import "time"

// ExecutorStat is one time bucket of activity counters and load readings for an executor.
type ExecutorStat struct {
	ExecutorID   int64
	Bucket       time.Time
	RunsFinished int
	Errors       int
	Retries      int
	Repairs      int
	BusyWorkers  int
	QueueDepth   int
}
