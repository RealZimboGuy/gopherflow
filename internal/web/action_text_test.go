package web

import (
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// A long action text is clamped with a "show more" toggle and may break anywhere, so an unbroken string (a
// hex payload) cannot widen the table. Short texts get no toggle.
func TestDetailsClampsLongActionText(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-long-text")
	long := "Signal received: " + strings.Repeat("A1B2C3D4E5F60718", 40)
	for _, text := range []string{long, "short text"} {
		if _, err := tw.Actions.Save(&domain.WorkflowAction{WorkflowID: id, ExecutorID: 1, Type: "LOG", Name: "n", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	body := tw.getDetails(id).Body.String()
	if strings.Count(body, "data-action-more") != 1 {
		t.Errorf("want exactly one show-more toggle (for the long text), got %d", strings.Count(body, "data-action-more"))
	}
	if !strings.Contains(body, "line-clamp-2") || !strings.Contains(body, "[overflow-wrap:anywhere]") {
		t.Error("long action text is not clamped and breakable")
	}
	if !strings.Contains(body, long) {
		t.Error("the full text must still be on the page for the toggle to reveal")
	}
}
