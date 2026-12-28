package common

import (
	"log/slog"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
)

// RunApp runs app until the test ends and waits for Run to drain running work
// and close the database before the test finishes.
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
