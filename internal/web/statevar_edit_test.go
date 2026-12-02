package web

import (
	"fmt"
	"strings"
	"testing"
)

// Each state var row has an Edit button for admins on live workflows only.
func TestStateVarEditButtonByRoleAndArchive(t *testing.T) {
	rw := newRoleWeb(t)
	live := rw.seedWorkflow(t, "ext-sv-live")
	arch := rw.seedWorkflow(t, "ext-sv-arch")
	for _, id := range []int64{live, arch} {
		if err := rw.Workflow.SaveWorkflowVariables(id, `{"colour":"blue","size":"large"}`); err != nil {
			t.Fatalf("SaveWorkflowVariables: %v", err)
		}
	}
	rw.archiveWorkflow(t, arch)

	page := func(id int64, sess string) string {
		return rw.do("GET", fmt.Sprintf("/details/%d", id), sess, nil).Body.String()
	}

	admin := page(live, "sess-admin")
	for _, want := range []string{`data-sv-edit="colour"`, `data-sv-edit="size"`, `querySelectorAll('[data-sv-edit]')`} {
		if !strings.Contains(admin, want) {
			t.Errorf("admin live details missing %q", want)
		}
	}
	if strings.Contains(page(live, "sess-ro"), "data-sv-edit") {
		t.Error("read-only user must not get state var Edit buttons")
	}
	if strings.Contains(page(arch, "sess-admin"), "data-sv-edit") {
		t.Error("archived workflow must not get state var Edit buttons")
	}
}

// The Update State select is a search-select, and the details page ships the script that enhances it.
func TestUpdateStateSelectIsSearchSelect(t *testing.T) {
	rw := newRoleWeb(t)
	id := rw.seedWorkflow(t, "ext-ss-details")
	body := rw.do("GET", fmt.Sprintf("/details/%d", id), "sess-admin", nil).Body.String()
	for _, want := range []string{`<select id="newState" data-search-select`, "initSearchSelects()"} {
		if !strings.Contains(body, want) {
			t.Errorf("details page missing %q", want)
		}
	}
}
