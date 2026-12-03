package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

type createRepo struct {
	MockWorkflowRepo
	existing *domain.Workflow
	saved    []*domain.Workflow
}

func (r *createRepo) FindByExternalId(string) (*domain.Workflow, error) { return r.existing, nil }
func (r *createRepo) Save(wf *domain.Workflow) (int64, error) {
	r.saved = append(r.saved, wf)
	return 42, nil
}

func newCreateManager(repo WorkflowRepo) *WorkflowManager {
	registry := map[string]func() core.Workflow{"MockWorkflow": func() core.Workflow { return &MockWorkflow{} }}
	return NewWorkflowManager(repo, &MockWorkflowActionRepo{}, nil, nil, nil, &registry, nil)
}

func createReq(ext string) models.CreateWorkflowRequest {
	return models.CreateWorkflowRequest{ExternalID: ext, ExecutorGroup: "default", WorkflowType: "MockWorkflow", BusinessKey: "bk"}
}

func TestCreateWorkflowUnknownType(t *testing.T) {
	repo := &createRepo{}
	wm := newCreateManager(repo)
	req := createReq("ext-1")
	req.WorkflowType = "NoSuchWorkflow"

	_, _, err := wm.CreateWorkflow(context.Background(), req)
	var invalid *InvalidCreateError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want an *InvalidCreateError", err)
	}
	if len(repo.saved) != 0 {
		t.Error("an unknown type was saved")
	}
}

func TestCreateWorkflowMissingFields(t *testing.T) {
	wm := newCreateManager(&createRepo{})
	req := createReq("")
	_, _, err := wm.CreateWorkflow(context.Background(), req)
	var invalid *InvalidCreateError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want an *InvalidCreateError", err)
	}
}

func TestCreateWorkflowExistingReturnsSameID(t *testing.T) {
	repo := &createRepo{existing: &domain.Workflow{ID: 7}}
	wm := newCreateManager(repo)

	id, created, err := wm.CreateWorkflow(context.Background(), createReq("ext-1"))
	if err != nil || id != 7 || created {
		t.Fatalf("CreateWorkflow = (%d, %v, %v), want (7, false, nil)", id, created, err)
	}
	if len(repo.saved) != 0 {
		t.Error("an existing external id was saved again")
	}
}

func TestCreateWorkflowNew(t *testing.T) {
	repo := &createRepo{}
	wm := newCreateManager(repo)
	ctx := context.WithValue(context.Background(), core.CtxKeyUsername, "alice")

	id, created, err := wm.CreateWorkflow(ctx, createReq("ext-1"))
	if err != nil || id != 42 || !created {
		t.Fatalf("CreateWorkflow = (%d, %v, %v), want (42, true, nil)", id, created, err)
	}
	wf := repo.saved[0]
	if wf.State != string(models.StateStart) || wf.Status != "NEW" || wf.StateVars.String != `{"createdBy":"alice"}` {
		t.Errorf("saved %+v", wf)
	}
}
