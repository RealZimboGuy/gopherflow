package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Next button is only offered when another page exists.
func TestSearchResultsNextOnlyWhenMorePages(t *testing.T) {
	tw := newTestWeb(t)
	for _, ext := range []string{"page-a", "page-b", "page-c"} {
		tw.seedWorkflow(t, ext)
	}

	get := func(query string) string {
		req := httptest.NewRequest(http.MethodGet, "/search/results?workflowType=DemoWorkflow&"+query, nil)
		w := httptest.NewRecorder()
		tw.Ctrl.searchResultsHandler(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	rows := func(body string) int { return strings.Count(body, "window.location.href='/details/") }
	const next, prev = `data-page="next"`, `data-page="prev"`

	first := get("limit=2&offset=0")
	if rows(first) != 2 || !strings.Contains(first, next) || strings.Contains(first, prev) {
		t.Errorf("first page: want 2 rows, Next and no Prev; rows=%d next=%v prev=%v",
			rows(first), strings.Contains(first, next), strings.Contains(first, prev))
	}
	if !strings.Contains(first, "offset=2") {
		t.Errorf("Next should link to offset 2")
	}

	last := get("limit=2&offset=2")
	if rows(last) != 1 || strings.Contains(last, next) || !strings.Contains(last, prev) {
		t.Errorf("last page: want 1 row, Prev and no Next; rows=%d next=%v prev=%v",
			rows(last), strings.Contains(last, next), strings.Contains(last, prev))
	}

	exact := get("limit=3&offset=0")
	if rows(exact) != 3 || strings.Contains(exact, next) {
		t.Errorf("a full final page must not offer Next; rows=%d", rows(exact))
	}
}
