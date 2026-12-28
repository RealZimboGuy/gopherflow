package gopherflow

import (
	"context"
	"database/sql"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/internal/controllers"
	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/internal/maintenance"
	"github.com/RealZimboGuy/gopherflow/internal/migrations"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/internal/web"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/lmittmann/tint"

	_ "github.com/go-sql-driver/mysql"
	migrate "github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/golang-migrate/migrate/v4/source/iofs"
	_ "modernc.org/sqlite"
)

// App wires together the workflow engine, repositories, and HTTP server.
type App struct {
	DB                 *sql.DB
	Manager            *engine.WorkflowManager
	WorkflowRegistry   map[string]func() core.Workflow
	clock              core.Clock
	mux                *http.ServeMux
	builtInMaintenance bool // SetupWithClock registered the framework's maintenance workflow
	Repos              struct {
		Workflows     *repository.WorkflowRepository
		Actions       *repository.WorkflowActionRepository
		Executors     *repository.ExecutorRepository
		ExecutorStats *repository.ExecutorStatsRepository
		Definitions   *repository.WorkflowDefinitionRepository
		Users         *repository.UserRepository
		Archive       *repository.ArchiveRepository
	}
}
type logHandler struct {
	slog.Handler
	Clock core.Clock
}

// Setup wires the engine, repositories, REST API and web console together and
// returns the App ready to Run. The database is chosen by GFLOW_DATABASE_TYPE
// and its schema migrations are applied automatically.
//
// registry maps each workflow type name to a factory returning a fresh
// instance; the engine calls the factory once per execution, so instances are
// never shared between workflows.
//
// Setup panics if the database configuration is missing or invalid.
func Setup(registry map[string]func() core.Workflow) *App {
	return SetupWithClock(registry, core.NewRealClock())
}

// SetupWithClock sets up the database, repositories, workflow manager, and HTTP mux.
func SetupWithClock(registry map[string]func() core.Workflow, clock core.Clock) *App {
	databaseType := config.GetSystemSettingString(config.DATABASE_TYPE)
	if databaseType == "" || (databaseType != config.DATABASE_TYPE_POSTGRES &&
		databaseType != config.DATABASE_TYPE_MYSQL &&
		databaseType != config.DATABASE_TYPE_SQLLITE) {
		panic("GFLOW_DATABASE_TYPE must be set to one of: POSTGRES, MYSQL, SQLLITE")
	}

	var db *sql.DB
	switch databaseType {
	case config.DATABASE_TYPE_POSTGRES:
		db = setupPostgresDatabase()
	case config.DATABASE_TYPE_SQLLITE:
		db = setupSqlLiteDatabase()
	case config.DATABASE_TYPE_MYSQL:
		db = setupMysqlDatabase()
	}

	app := &App{DB: db, mux: http.NewServeMux()}

	// Repositories
	app.Repos.Workflows = repository.NewWorkflowRepository(db, clock)
	app.Repos.Actions = repository.NewWorkflowActionRepository(db, clock)
	app.Repos.Executors = repository.NewExecutorRepository(db, clock)
	app.Repos.ExecutorStats = repository.NewExecutorStatsRepository(db, clock)
	app.Repos.Definitions = repository.NewWorkflowDefinitionRepository(db, clock)
	app.Repos.Users = repository.NewUserRepository(db, clock)
	app.Repos.Archive = repository.NewArchiveRepository(db, clock)

	// Copy the caller's registry so the built-in workflow is not added to their map,
	// and a workflow the caller registered under the same name wins.
	fullRegistry := make(map[string]func() core.Workflow, len(registry)+1)
	for name, factory := range registry {
		fullRegistry[name] = factory
	}
	if _, ok := fullRegistry[maintenance.WorkflowType]; !ok {
		app.builtInMaintenance = true
		fullRegistry[maintenance.WorkflowType] = maintenance.NewFactory(
			app.Repos.Archive, clock, config.GetSystemSettingString(config.ENGINE_EXECUTOR_GROUP))
	}
	app.clock = clock

	// Workflows manager
	app.Manager = engine.NewWorkflowManager(
		app.Repos.Workflows,
		app.Repos.Actions,
		app.Repos.Executors,
		app.Repos.ExecutorStats,
		app.Repos.Definitions,
		&fullRegistry,
		clock,
	)

	app.Manager.ArchiveRepo = app.Repos.Archive
	if app.builtInMaintenance {
		app.Manager.MarkBuiltIn(maintenance.WorkflowType)
	}

	controllers.NewWorkflowsController(app.Repos.Workflows, app.Repos.Actions, app.Manager, app.Repos.Users).Routes(app.mux)
	actionsCtrl := controllers.NewActionsController(app.Repos.Workflows, app.Repos.Actions, app.Repos.Users)
	actionsCtrl.ArchiveRepo = app.Repos.Archive
	actionsCtrl.Routes(app.mux)
	controllers.NewExecutorsController(app.Repos.Executors, app.Repos.Users).Routes(app.mux)
	controllers.NewUsersController(app.Repos.Users).Routes(app.mux)
	controllers.NewHealthController(app.DB).Routes(app.mux)
	web.NewWebController(app.Manager, app.Repos.Users).Routes(app.mux)

	return app
}

// ensureMaintenance creates the maintenance instance, unless the application registered its own
// workflow under the maintenance type name (the framework's instance would then run the wrong code).
func (a *App) ensureMaintenance() {
	if !a.builtInMaintenance {
		return
	}
	if err := maintenance.EnsureInstance(a.Repos.Workflows, a.Repos.Archive, a.clock,
		config.GetSystemSettingString(config.ENGINE_EXECUTOR_GROUP)); err != nil {
		slog.Error("Could not ensure the maintenance workflow exists", "error", err)
	}
}

// Handler returns the app's REST API, web console and health check.
// It is ready after Setup and does not start the engine or listen on a port.
func (a *App) Handler() http.Handler {
	return a.mux
}

// Run starts the workflow engine and HTTP server.
func (a *App) Run(ctx context.Context) error {
	a.ensureMaintenance()

	// start engine in background
	dur, _ := time.ParseDuration(config.GetSystemSettingString(config.ENGINE_CHECK_DB_INTERVAL))
	go a.Manager.StartEngine(ctx, dur)

	addr := ":" + config.GetSystemSettingString(config.ENGINE_SERVER_WEB_PORT)
	if v := os.Getenv("HTTP_ADDR"); v != "" {
		addr = v
	}
	slog.Info("Starting HTTP server", "addr", addr)

	server := &http.Server{
		Addr:        addr,
		Handler:     a.Handler(),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	// Graceful shutdown: stop taking HTTP requests, let the engine drain (running states finish, unstarted
	// claims are handed back), then close the database. Run returns only when all of that is done.
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("Server shutdown error", "error", err)
		}
		engineWait := durationSetting(config.ENGINE_SHUTDOWN_TIMEOUT, 30*time.Second) + 10*time.Second
		select {
		case <-a.Manager.Done():
		case <-time.After(engineWait):
			slog.Warn("Engine did not stop in time; closing the database anyway", "waited", engineWait.String())
		}
		a.Shutdown()
	}()

	err := server.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	<-shutdownDone
	return nil
}

// durationSetting reads a Go duration setting, falling back when it is unset, unreadable or not positive.
func durationSetting(key string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(config.GetSystemSettingString(key))
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

// InvalidCreateError is returned by StartWorkflow for a request that can never succeed as sent.
type InvalidCreateError = engine.InvalidCreateError

// InvalidSignalError is returned by Signal for a request that can never be accepted as sent.
type InvalidSignalError = engine.InvalidSignalError

// Errors returned by the App's workflow operations.
var (
	// ErrWorkflowNotFound: no workflow has that id or external id (Restore: it is not archived).
	ErrWorkflowNotFound = engine.ErrWorkflowNotFound
	// ErrWorkflowEnded: Signal to a workflow in ERROR, which is never run again.
	ErrWorkflowEnded = engine.ErrWorkflowEnded
	// ErrWorkflowRunning: ChangeState on a workflow that is SCHEDULED or EXECUTING.
	ErrWorkflowRunning = engine.ErrWorkflowRunning
	// ErrWorkflowBusy: the workflow changed while ChangeState was locking it; retry.
	ErrWorkflowBusy = engine.ErrWorkflowBusy
)

// InvalidRequestError is returned for a request that can never succeed as sent (a missing field, an
// unknown state, a from-state that does not match, a search limit over 1000).
type InvalidRequestError = engine.InvalidRequestError

// ExternalIDInUseError is returned by Restore when a live workflow already has the archived workflow's
// external id.
type ExternalIDInUseError = repository.ExternalIDInUseError

// StartWorkflow creates a workflow from Go code, the same way POST /api/workflows does, and wakes the engine
// so it runs without waiting for the next poll. It is idempotent on the external id: when a workflow with
// req.ExternalID already exists, its id is returned and nothing is created. A username stored in ctx under
// core.CtxKeyUsername is recorded in the state variable createdBy.
//
// An invalid request (missing field, unknown or built-in workflow type, unreadable nextActivationOffset)
// returns an *InvalidCreateError; any other error comes from the database.
func (a *App) StartWorkflow(ctx context.Context, req models.CreateWorkflowRequest) (int64, error) {
	id, created, err := a.Manager.CreateWorkflow(ctx, req)
	if err != nil {
		return 0, err
	}
	if created {
		a.Manager.Wakeup()
	}
	return id, nil
}

// Signal sends a signal to a workflow and returns the signal's id. At the start of the workflow's next run
// the payload is merged into its state variables, the state variable lastSignal is set to req.Name and, when
// req.State is not empty, the workflow moves to that state. A waiting workflow runs at once; a running one
// picks the signal up as soon as its run ends.
//
// A FINISHED or FAILED workflow is reopened: it runs again with a fresh retry count, from req.State when set,
// otherwise from where it stopped. Use this to handle events that arrive after a workflow ended.
//
// It returns ErrWorkflowNotFound for an unknown id, ErrWorkflowEnded for a workflow in ERROR and an
// *InvalidSignalError for a request without a name or with a state the workflow does not have.
func (a *App) Signal(ctx context.Context, workflowID int64, req models.SignalRequest) (int64, error) {
	return a.Manager.SendSignal(ctx, workflowID, req)
}

// SignalByExternalID is Signal for the live workflow with this external id. It returns ErrWorkflowNotFound
// when no live workflow has it (an archived workflow has ended and cannot be signalled).
func (a *App) SignalByExternalID(ctx context.Context, externalID string, req models.SignalRequest) (int64, error) {
	return a.Manager.SendSignalByExternalID(ctx, externalID, req)
}

// GetWorkflow returns a workflow by id: its status, state, state variables and timestamps, in the form
// GET /api/workflows/{id} returns. A workflow that has been archived is still found, with Archived set. It
// returns ErrWorkflowNotFound when there is no such workflow.
func (a *App) GetWorkflow(ctx context.Context, id int64) (*models.WorkflowApiResponse, error) {
	return a.Manager.GetWorkflow(id)
}

// GetWorkflowByExternalID returns the workflow with this external id, like GetWorkflow. When no live
// workflow has it, the most recently created archived one is returned.
func (a *App) GetWorkflowByExternalID(ctx context.Context, externalID string) (*models.WorkflowApiResponse, error) {
	return a.Manager.GetWorkflowByExternalID(externalID)
}

// ChangeState moves a workflow to req.State (merging req.StateVars) and makes it due at req.NextActivation,
// now when nil, as POST /api/workflows/{id}/state does. A FINISHED, FAILED or ERROR workflow is reopened.
// It returns the workflow after the change, ErrWorkflowNotFound, ErrWorkflowRunning while it is running,
// ErrWorkflowBusy when it changed concurrently, or an *InvalidRequestError (unknown state, FromStates not
// matching). The action log names the user in ctx (core.CtxKeyUsername), or "system".
//
// ChangeState is for repairs. To hand a workflow data or an outside event in normal operation, use Signal,
// which is accepted while the workflow runs and reopens a workflow that has ended.
func (a *App) ChangeState(ctx context.Context, id int64, req models.ChangeStateRequest) (*models.WorkflowApiResponse, error) {
	return a.Manager.ChangeState(ctx, id, req)
}

// ChangeStateByExternalID is ChangeState for the live workflow with the given external id.
func (a *App) ChangeStateByExternalID(ctx context.Context, externalID string, req models.ChangeStateRequest) (*models.WorkflowApiResponse, error) {
	wf, err := a.Manager.FindLiveByExternalID(externalID)
	if err != nil {
		return nil, err
	}
	return a.Manager.ChangeState(ctx, wf.ID, req)
}

// SetStateVariables merges vars into a workflow's state variables, as POST /api/workflows/{id}/statevars
// does. A run in progress writes its own copy back when it ends; to hand a running workflow data, use Signal.
func (a *App) SetStateVariables(ctx context.Context, id int64, vars map[string]string) error {
	return a.Manager.SetStateVariables(ctx, id, vars)
}

// WaitForState polls a workflow every poll (1s when 0) until it is in one of states (any state when
// empty) and returns it, as the createAndWait and stateAndWait requests do. Bound it with a ctx deadline;
// it returns ctx's error when ctx ends first. Prefer an end state in states, or a state the workflow waits
// in, so the wait cannot miss a state the workflow passes through quickly.
func (a *App) WaitForState(ctx context.Context, id int64, states []string, poll time.Duration) (*models.WorkflowApiResponse, error) {
	return a.Manager.WaitForState(ctx, id, states, poll)
}

// Restore moves an archived workflow back to the live tables, as POST /api/workflows/{id}/restore does.
// It returns ErrWorkflowNotFound when the workflow is not archived and an *ExternalIDInUseError when a
// live workflow has its external id.
func (a *App) Restore(ctx context.Context, id int64) (*models.WorkflowApiResponse, error) {
	return a.Manager.Restore(ctx, id)
}

// SearchWorkflows searches workflows (the archive when req.Archived is set), as POST
// /api/workflows/search does. req.Limit is at most 1000.
func (a *App) SearchWorkflows(ctx context.Context, req models.SearchWorkflowRequest) (*models.SearchWorkflowResponse, error) {
	return a.Manager.Search(req)
}

// GetActions returns a workflow's action history (from the archive when it is archived), as GET
// /api/actions/byWorkflowId/{id} does.
func (a *App) GetActions(ctx context.Context, id int64) ([]domain.WorkflowAction, error) {
	return a.Manager.GetActions(id)
}

// ListDefinitions returns the workflow definitions, as GET /api/definitions does.
func (a *App) ListDefinitions(ctx context.Context) ([]domain.WorkflowDefinition, error) {
	defs, err := a.Manager.ListWorkflowDefinitions()
	if err != nil || defs == nil {
		return nil, err
	}
	return *defs, nil
}

// GetDefinition returns one workflow definition by name, as GET /api/definitions/{name} does.
func (a *App) GetDefinition(ctx context.Context, name string) (*domain.WorkflowDefinition, error) {
	return a.Manager.GetWorkflowDefinitionByName(name)
}

// ListExecutors returns the 20 most recently active nodes, as GET /api/executors does.
func (a *App) ListExecutors(ctx context.Context) ([]*domain.Executor, error) {
	return a.Manager.ListExecutors(20)
}

// Shutdown closes the database connection. It is called automatically
// when the context passed to Run is cancelled.
func (a *App) Shutdown() {
	// Close the DB connection
	if a.DB != nil {
		a.DB.Close()
	}
	slog.Info("DB connection closed")

	slog.Info("Shutdown complete")
}

func setupPostgresDatabase() *sql.DB {
	dbURL := config.GetSystemSettingString(config.DATABASE_URL)
	if dbURL == "" {
		panic("GFLOW_DATABASE_URL must be set when using POSTGRES")
	}
	slog.Info("Using Postgres database", "url", redactDSN(dbURL))
	slog.Info("Running migrations")
	if err := runMigrationsFromEmbed("postgres", dbURL); err != nil {
		slog.Error("DB migration failed", "error", err)
		os.Exit(1)
	}
	slog.Info("Opening Postgres database")
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		slog.Error("DB connection failed", "error", err)
		os.Exit(1)
	}
	return db
}

func setupSqlLiteDatabase() *sql.DB {
	fileName := config.GetSystemSettingString(config.DATABASE_SQLLITE_FILE_NAME)
	if fileName == "memory" {
		// Use shared in-memory database, primarily for testing
		fileName = "file::memory:?cache=shared"
		slog.Warn("Using in-memory SQLite database")
	}
	if fileName == "" {
		panic("DATABASE_SQLLITE_FILE_NAME must be set")
	}
	dsn := sqliteDSN(fileName)
	dbURL := "sqlite://" + dsn
	slog.Info("Using SQLite database", "file", fileName)
	slog.Info("Running migrations")
	if err := runMigrationsFromEmbed("sqllite3", dbURL); err != nil {
		slog.Error("DB migration failed", "error", err)
		os.Exit(1)
	}
	slog.Info("Opening SQLite database")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		log.Fatalf("Failed to open SQLite DB: %v", err)
	}
	if err := db.Ping(); err != nil {
		log.Fatalf("Failed to ping SQLite DB: %v", err)
	}
	return db
}

func setupMysqlDatabase() *sql.DB {
	dbURL := config.GetSystemSettingString(config.DATABASE_URL)
	if dbURL == "" {
		panic("GFLOW_DATABASE_URL must be set when using MYSQL")
	}
	if !strings.Contains(dbURL, "parseTime=true") {
		panic("GFLOW_DATABASE_URL must contain 'parseTime=true' for MySQL")
	}
	if !strings.HasPrefix(dbURL, "mysql://") {
		panic("GFLOW_DATABASE_URL must start with 'mysql://' for MySQL")
	}

	slog.Info("Using MySQL database", "url", redactDSN(dbURL))
	slog.Info("Running migrations")
	if err := runMigrationsFromEmbed("mysql", dbURL); err != nil {
		slog.Error("DB migration failed", "error", err)
		os.Exit(1)
	}
	slog.Info("Opening MySQL database")
	db, err := sql.Open("mysql", strings.TrimPrefix(dbURL, "mysql://"))
	if err != nil {
		slog.Error("DB connection failed", "error", err)
		os.Exit(1)
	}

	// Configure connection settings for better stability in tests
	db.SetMaxIdleConns(10)
	db.SetMaxOpenConns(20)
	db.SetConnMaxLifetime(1 * time.Hour)
	db.SetConnMaxIdleTime(30 * time.Minute)

	return db
}

func runMigrationsFromEmbed(migrationsPath string, dbURL string) error {
	sub, err := fs.Sub(migrations.FS, migrationsPath)
	if err != nil {
		return err
	}
	source, err := iofs.New(sub, ".")
	if err != nil {
		return err
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, dbURL)
	if err != nil {
		return err
	}
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		return err
	}
	return nil
}

// SetupLoggerWithClock installs a slog default logger that timestamps records
// using the given Clock, which lets tests with a fake clock produce log lines
// consistent with the time the engine believes it is.
func SetupLoggerWithClock(logLevel slog.Leveler, clock core.Clock) {
	w := os.Stderr
	baseHandler := tint.NewHandler(w, &tint.Options{
		Level:      logLevel,
		TimeFormat: "",
	})
	// set default logger to the tint handler first
	//slog.SetDefaultault(slog.New(baseHandler))
	// wrap the base handler with our custom logHandler for extra fields
	logger := slog.New(&logHandler{Handler: baseHandler, Clock: clock})
	slog.SetDefault(logger)
}

// SetupLogger installs a slog default logger at the given level. Call it before
// Setup, or install your own logger instead.
func SetupLogger(logLevel slog.Leveler) {
	SetupLoggerWithClock(logLevel, core.NewRealClock())
}

// Handle adds a Cloud Logging compatible "severity" field, replaces the record
// timestamp with the handler's clock, and copies the executor id and username
// from the context onto the record when they are present.
func (h *logHandler) Handle(ctx context.Context, r slog.Record) error {
	// Map slog level to Cloud severity, useful for google cloud run
	// Clone so we don't mutate the original record (handlers may share it).
	r2 := r.Clone()

	// Replace the internal timestamp with your accelerated clock.
	r2.Time = h.Clock.Now()

	var sev string
	switch {
	case r2.Level >= slog.LevelError:
		sev = "ERROR"
	case r2.Level >= slog.LevelWarn:
		sev = "WARNING"
	case r2.Level >= slog.LevelInfo:
		sev = "INFO"
	case r2.Level >= slog.LevelDebug:
		sev = "DEBUG"
	default:
		sev = "DEFAULT"
	}

	// Add Cloud Logging–compatible field
	r2.AddAttrs(slog.String("severity", sev))

	// Try to extract request ID from context
	if reqID := ctx.Value(core.CtxKeyExecutorId); reqID != nil {
		if s, ok := reqID.(string); ok && s != "" {
			r2.AddAttrs(slog.String(string(core.CtxKeyExecutorId), s))
		}
	}
	if reqID := ctx.Value(core.CtxKeyUsername); reqID != nil {
		if s, ok := reqID.(string); ok && s != "" {
			r2.AddAttrs(slog.String(string(core.CtxKeyUsername), s))
		}
	}

	// Call the wrapped handler
	return h.Handler.Handle(ctx, r2)
}
