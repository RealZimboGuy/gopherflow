package engine

import (
	"context"
	"testing"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

func TestResolveExecutorName(t *testing.T) {
	suffix := func() string { return "ab12" }
	tests := []struct {
		envName, hostname, kRevision string
		want                         string
	}{
		{"custom", "host", "rev", "custom"},
		{"", "web-1", "", "web-1"},
		{"", "localhost", "gflow-00042", "gflow-00042-ab12"},
		{"", "localhost", "", "node-ab12"},
		{"", "", "", "node-ab12"},
	}
	for _, tt := range tests {
		got := resolveExecutorName(tt.envName, tt.hostname, tt.kRevision, suffix)
		if got != tt.want {
			t.Errorf("resolveExecutorName(%q, %q, %q) = %q, want %q", tt.envName, tt.hostname, tt.kRevision, got, tt.want)
		}
	}
}

func TestRegisterExecutorWritesCapacity(t *testing.T) {
	t.Setenv(config.ENGINE_EXECUTOR_GROUP, "billing")
	t.Setenv(config.ENGINE_EXECUTOR_SIZE, "7")

	prevQueue := workflowQueue
	workflowQueue = make(chan core.Workflow, 12)
	t.Cleanup(func() { workflowQueue = prevQueue })

	var saved *domain.Executor
	execRepo := &MockExecutorRepo{
		SaveFunc: func(e *domain.Executor) (int64, error) {
			saved = e
			return 42, nil
		},
	}
	wm := NewWorkflowManager(nil, nil, execRepo, nil, nil, nil, nil)

	if !registerExecutorInstance(context.Background(), wm) {
		t.Fatal("registerExecutorInstance reported failure")
	}

	if saved == nil {
		t.Fatal("executor was not saved")
	}
	if wm.executorID != 42 {
		t.Errorf("executorID = %d, want 42", wm.executorID)
	}
	if saved.Name == "" {
		t.Error("Name is empty")
	}
	if saved.Group != "billing" {
		t.Errorf("Group = %q, want billing", saved.Group)
	}
	if saved.WorkerCount != 7 {
		t.Errorf("WorkerCount = %d, want 7", saved.WorkerCount)
	}
	if saved.QueueCapacity != 12 {
		t.Errorf("QueueCapacity = %d, want 12", saved.QueueCapacity)
	}
}

func TestShortenVersion(t *testing.T) {
	tests := map[string]string{
		"v1.9.1":                               "v1.9.1",
		"v1.10.0-rc.1":                         "v1.10.0-rc.1",
		"":                                     "",
		"v1.9.2-0.20261202101500-abcdef123456": "v1.9.2-dev+abcdef1",
		"v1.10.0-pre.0.20261202101500-0123456789ab":  "v1.10.0-dev+0123456",
		"v0.0.0-20261202101500-abcdef123456":         "v0.0.0-dev+abcdef1",
		"v1.9.2-0.20261202101500-abcdef123456+dirty": "v1.9.2-dev+abcdef1",
	}
	for in, want := range tests {
		if got := shortenVersion(in); got != want {
			t.Errorf("shortenVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
