// Command node is one engine process for the stress harness. The harness
// starts several of these against the same database, because the engine keeps
// its queue and configuration in package-level state and cannot run twice in
// one process.
package main

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/test/benchmark/stress"

	_ "github.com/lib/pq"
)

func main() {
	level := slog.LevelWarn
	if os.Getenv("STRESS_LOG") == "info" {
		level = slog.LevelInfo
	}
	gopherflow.SetupLogger(level)

	ledger, err := sql.Open("postgres", os.Getenv("STRESS_LEDGER_URL"))
	if err != nil {
		slog.Error("ledger connection failed", "error", err)
		os.Exit(2)
	}
	ledger.SetMaxOpenConns(16)

	omit := map[string]bool{}
	for _, name := range strings.Split(os.Getenv("STRESS_OMIT"), ",") {
		if name != "" {
			omit[name] = true
		}
	}
	env := &stress.Env{Ledger: ledger, Node: os.Getenv("STRESS_NODE")}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	app := gopherflow.Setup(stress.Registry(env, omit))
	if err := app.Run(ctx); err != nil {
		slog.Error("engine exited with error", "error", err)
		os.Exit(1)
	}
}
