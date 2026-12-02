package web

import (
	"html/template"
	"log/slog"
	"net/http"
)

// stateSelectVM drives the State filter on the search page. States belong to a
// workflow type, so the dropdown is only enabled once a type is chosen.
type stateSelectVM struct {
	Enabled bool
	States  []string
}

// stateSelectFor lists the states the given workflow type defines. An empty or
// unregistered type yields a disabled dropdown.
func (wc *WebController) stateSelectFor(workflowType string) stateSelectVM {
	// Look the type up directly: it comes from a query parameter, and an
	// unknown value is not worth the error log CreateWorkflowInstance writes.
	if wc.manager.WorkflowRegistry == nil {
		return stateSelectVM{}
	}
	factory, ok := (*wc.manager.WorkflowRegistry)[workflowType]
	if !ok {
		return stateSelectVM{}
	}
	inst := factory()
	vm := stateSelectVM{Enabled: true}
	for _, st := range inst.GetAllStates() {
		vm.States = append(vm.States, st.Name)
	}
	return vm
}

// searchStatesHandler renders the State dropdown for the workflow type picked
// on the search page. Changing the type resets the state, so the response asks
// the page to refresh its results once the new dropdown is in place.
func (wc *WebController) searchStatesHandler(w http.ResponseWriter, r *http.Request) {
	vm := wc.stateSelectFor(r.URL.Query().Get("workflowType"))

	tmpl, err := template.ParseFS(templatesFS, "templates/search/state_select.html")
	if err != nil {
		slog.Error("Failed to parse state select template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("HX-Trigger-After-Swap", "refreshSearch")
	if err := tmpl.ExecuteTemplate(w, "search_state_select", vm); err != nil {
		slog.Error("Failed to execute state select template", "error", err)
	}
}
