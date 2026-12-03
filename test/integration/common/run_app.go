package common

import (
	"log/slog"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
)

// RunApp runs app until the test ends and makes the test's cleanup wait for Run to return. Run drains
// running work and then resets http.DefaultServeMux, so a test that does not wait races the next test's
// Setup registering the same routes.
func RunApp(t *testing.T, app *gopherflow.App) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := app.Run(t.Context()); err != nil {
			slog.Error("Engine exited with error", "error", err)
		}
	}()
	t.Cleanup(func() { <-done })
}
