package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// disabledAttr is the disabled attribute as rendered; a bare "disabled" would
// also match the Tailwind "disabled:" classes on the select.
const disabledAttr = " disabled title="

func getSearchStates(t *testing.T, tw *testWeb, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/search/states"+query, nil)
	w := httptest.NewRecorder()
	tw.Ctrl.searchStatesHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	return w
}

func TestSearchStatesListsStatesOfSelectedType(t *testing.T) {
	tw := newTestWeb(t)

	w := getSearchStates(t, tw, "?workflowType=DemoWorkflow")
	body := w.Body.String()

	for _, want := range []string{
		`id="state"`,
		`<option value="">All states</option>`,
		`<option value="Init">Init</option>`,
		`<option value="Review">Review</option>`,
		`<option value="Finish">Finish</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, disabledAttr) {
		t.Errorf("state select should be enabled when a type is selected:\n%s", body)
	}
	if got := w.Header().Get("HX-Trigger-After-Swap"); got != "refreshSearch" {
		t.Errorf("HX-Trigger-After-Swap = %q, want refreshSearch", got)
	}
}

func TestSearchStatesDisabledWithoutType(t *testing.T) {
	tw := newTestWeb(t)

	for _, query := range []string{"", "?workflowType=", "?workflowType=NoSuchWorkflow"} {
		w := getSearchStates(t, tw, query)
		body := w.Body.String()
		if !strings.Contains(body, `id="state"`) || !strings.Contains(body, disabledAttr) {
			t.Errorf("%q: want a disabled state select, got:\n%s", query, body)
		}
		if !strings.Contains(body, "Select a type first") {
			t.Errorf("%q: missing the hint option:\n%s", query, body)
		}
		if strings.Contains(body, `value="Init"`) {
			t.Errorf("%q: must not list states:\n%s", query, body)
		}
		if got := w.Header().Get("HX-Trigger-After-Swap"); got != "refreshSearch" {
			t.Errorf("%q: HX-Trigger-After-Swap = %q, want refreshSearch", query, got)
		}
	}
}

func TestSearchPageFilterLayout(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")

	req := httptest.NewRequest(http.MethodGet, "/search", nil)
	w := httptest.NewRecorder()
	tw.Ctrl.searchPageHandler(w, req)
	body := w.Body.String()

	typeAt := strings.Index(body, `id="workflowType"`)
	stateAt := strings.Index(body, `id="state"`)
	if typeAt < 0 || stateAt < 0 || typeAt > stateAt {
		t.Fatalf("workflow type (at %d) must come before state (at %d)", typeAt, stateAt)
	}
	// State starts as a disabled dropdown until a type is chosen.
	stateTag := body[strings.LastIndex(body[:stateAt], "<"):]
	stateTag = stateTag[:strings.Index(stateTag, ">")]
	if !strings.HasPrefix(stateTag, "<select") || !strings.Contains(stateTag, disabledAttr) {
		t.Errorf("state should start as a disabled select, got tag: %s", stateTag)
	}
	if !strings.Contains(body, `hx-get="/search/states"`) {
		t.Errorf("workflow type select should load states from /search/states")
	}
	// Status options are the statuses the engine actually writes.
	for _, status := range []string{"NEW", "SCHEDULED", "EXECUTING", "IN_PROGRESS", "FINISHED", "FAILED", "ERROR", "LOCK"} {
		if !strings.Contains(body, "<option>"+status+"</option>") {
			t.Errorf("status dropdown missing %s", status)
		}
	}
	if strings.Contains(body, "<option>DONE</option>") {
		t.Errorf("status dropdown still offers DONE, which the engine never writes")
	}
}
