package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
)

var selectTag = regexp.MustCompile(`<select\b[^>]*>`)

func TestSearchPageSelectsAreSearchSelects(t *testing.T) {
	tw := newTestWeb(t)
	w := httptest.NewRecorder()
	tw.Ctrl.searchPageHandler(w, httptest.NewRequest(http.MethodGet, "/search", nil))
	body := w.Body.String()

	tags := selectTag.FindAllString(body, -1)
	if len(tags) != 5 {
		t.Fatalf("found %d select elements, want 5", len(tags))
	}
	wantAttrs := map[string][]string{
		"status":       {`name="status"`, `hx-get="/search/results"`, `hx-target="#results"`},
		"workflowType": {`name="workflowType"`, `hx-get="/search/states"`, `hx-target="#state"`, `hx-swap="outerHTML"`},
		"state":        {`name="state"`, `hx-get="/search/results"`, `disabled`},
		"limit":        {`name="limit"`, `hx-get="/search/results"`},
		"priority":     {`name="priority"`, `hx-get="/search/results"`, `hx-target="#results"`},
	}
	for id, attrs := range wantAttrs {
		var tag string
		for _, tg := range tags {
			if regexp.MustCompile(`\bid="` + id + `"`).MatchString(tg) {
				tag = tg
			}
		}
		if tag == "" {
			t.Errorf("no select with id %q", id)
			continue
		}
		for _, a := range append(attrs, `data-search-select`) {
			if !regexp.MustCompile(`[\s]` + regexp.QuoteMeta(a) + `([\s=>]|$)`).MatchString(tag) {
				t.Errorf("select #%s missing %q in %s", id, a, tag)
			}
		}
	}
}

func TestStateSelectFragmentIsSearchSelect(t *testing.T) {
	tw := newTestWeb(t)
	for _, q := range []string{"?workflowType=DemoWorkflow", ""} {
		body := getSearchStates(t, tw, q).Body.String()
		tag := selectTag.FindString(body)
		if !regexp.MustCompile(`\sdata-search-select([\s>]|$)`).MatchString(tag) {
			t.Errorf("%q: state fragment select lacks data-search-select: %s", q, tag)
		}
	}
}
