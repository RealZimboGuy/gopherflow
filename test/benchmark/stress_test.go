package benchmark

// Stress harness: several engine processes against one Postgres, a mix of
// workflow shapes, and a set of invariants checked afterwards. The point is to
// find logic faults under load, so a scenario fails when an invariant is
// broken, not when it is slow.
//
//	GFLOW_STRESS=1 go test ./test/benchmark/ -run TestStress -v -timeout 60m
//	GFLOW_STRESS=1 go test ./test/benchmark/ -run 'TestStress/FourNodes' -v
//
// Optional: GFLOW_STRESS_SCALE (workload multiplier, default 1),
// GFLOW_STRESS_OUT (directory for node logs and report.txt),
// GFLOW_STRESS_FILLER (rows pre-filled in the BigTable scenario, default 1000000).

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/migrations"
	"github.com/RealZimboGuy/gopherflow/test/benchmark/stress"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/lib/pq"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const adminAPIKey = "b5f0e8c4-daa6-465c-bded-50ca22b798b2" // seeded by the first migration

// expectation is what one workflow type must look like when the run is over.
type expectation struct {
	status, state string
	ledger        map[string][2]int // state -> min, max executions
}

func one() [2]int { return [2]int{1, 1} }

func defaultExpectations() map[string]expectation {
	return map[string]expectation{
		stress.TypeQuick:    {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StWork: one()}},
		stress.TypeResched:  {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StTick: {stress.ReschedTicks + 1, stress.ReschedTicks + 1}}},
		stress.TypeFlakyNil: {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StWork: {stress.FlakyFailures + 1, stress.FlakyFailures + 1}}},
		stress.TypeFlakyVal: {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StWork: {stress.FlakyFailures + 1, stress.FlakyFailures + 1}}},
		// The engine fails a workflow when RetryCount > MaxRetryCount, so a state runs MaxRetryCount+2 times.
		stress.TypeAlwaysFail: {"FAILED", stress.StWork, map[string][2]int{stress.StInit: one(), stress.StWork: {stress.AlwaysFailMaxRetry + 2, stress.AlwaysFailMaxRetry + 2}}},
		stress.TypePanic:      {"ERROR", stress.StWork, map[string][2]int{stress.StInit: one(), stress.StWork: one()}},
		stress.TypeParent:     {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StSpawn: one(), stress.StWait: {1, stress.ChildrenPerParent}}},
		stress.TypeChild:      {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StWork: one()}},
		stress.TypeSlow:       {"FINISHED", stress.StDone, map[string][2]int{stress.StInit: one(), stress.StWork: one()}},
	}
}

type harness struct {
	t       *testing.T
	baseDSN string // DSN of the server's default database, with a %s for the database name
	nodeBin string
	outDir  string
	nextIdx int
}

type scenario struct {
	h       *harness
	t       *testing.T
	name    string
	dsn     string
	db      *sql.DB
	port    int
	nodes   []*node
	expects map[string]expectation
	report  strings.Builder
	seeded  int

	peakConns       int
	allowRepairXtra bool
	settledAfter    time.Duration
}

type node struct {
	name    string
	cmd     *exec.Cmd
	logPath string
	port    int
	done    chan struct{}
	killed  bool
}

func scale() int { return envInt("GFLOW_STRESS_SCALE", 1) }

func TestStress(t *testing.T) {
	if os.Getenv("GFLOW_STRESS") == "" {
		t.Skip("stress harness; set GFLOW_STRESS=1 to run")
	}
	h := newHarness(t)

	t.Run("Baseline1Node", func(t *testing.T) {
		s := h.scenario(t, "baseline")
		s.seedMix(scale())
		s.startNodes(1, nil)
		s.waitSettled(20*time.Second, 4*time.Minute)
		s.finish()
	})

	t.Run("FourNodes", func(t *testing.T) {
		s := h.scenario(t, "fournodes")
		s.seedMix(2 * scale())
		s.startNodes(4, nil)
		s.waitSettled(20*time.Second, 6*time.Minute)
		s.finish()
	})

	t.Run("KillNode", func(t *testing.T) {
		s := h.scenario(t, "killnode")
		s.seedMix(scale())
		s.seed(stress.TypeSlow, 60*scale(), `{"sleepMs":"3000"}`)
		s.allowRepairXtra = true
		s.startNodes(3, nil)
		time.Sleep(2500 * time.Millisecond)
		s.kill(1)
		// Repair needs the dead node's heartbeat to be a minute old.
		s.waitSettled(130*time.Second, 6*time.Minute)
		s.finish()
	})

	t.Run("ManualChangeDuringRun", func(t *testing.T) {
		s := h.scenario(t, "manualchange")
		delete(s.expects, stress.TypeSlow)
		s.seed(stress.TypeSlow, 150*scale(), `{"sleepMs":"1500"}`)
		s.startNodes(1, nil)
		accepted := s.parkWhileExecuting()
		s.waitSettled(15*time.Second, 4*time.Minute)
		s.checkParked(accepted)
		s.finish()
	})

	t.Run("ConnectionFaults", func(t *testing.T) {
		s := h.scenario(t, "faults")
		s.seedMix(scale())
		s.allowRepairXtra = true // a released workflow re-runs the state it was in
		s.startNodes(2, nil)
		s.terminateBackends(15*time.Second, 3*time.Millisecond)
		s.waitSettled(25*time.Second, 5*time.Minute)
		s.finish()
	})

	t.Run("NodeMissingAType", func(t *testing.T) {
		s := h.scenario(t, "missingtype")
		s.seed(stress.TypeQuick, 400*scale(), `{}`)
		s.startNodes(2, func(i int) []string {
			if i == 1 {
				return []string{"STRESS_OMIT=" + stress.TypeQuick}
			}
			return nil
		})
		s.waitSettled(20*time.Second, 3*time.Minute)
		s.finish()
	})

	t.Run("BigTable", func(t *testing.T) {
		s := h.scenario(t, "bigtable")
		filler := envInt("GFLOW_STRESS_FILLER", 1000000)
		s.prefill(filler)
		s.seedMix(scale())
		s.explainClaim("claim query, pending work present")
		s.startNodes(1, func(int) []string { return []string{"GFLOW_MAINTENANCE_ENABLED=true"} })
		s.waitSettled(20*time.Second, 6*time.Minute)
		s.explainClaim("claim query, nothing pending")
		s.checkFillerConserved(filler)
		s.finish()
	})
}

// ---- harness setup ----------------------------------------------------------

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t}

	h.outDir = os.Getenv("GFLOW_STRESS_OUT")
	if h.outDir == "" {
		dir, err := os.MkdirTemp("", "gflow-stress-")
		if err != nil {
			t.Fatal(err)
		}
		h.outDir = dir
	}
	if err := os.MkdirAll(h.outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Logf("node logs and report in %s", h.outDir)

	h.nodeBin = filepath.Join(h.outDir, "stressnode")
	build := exec.Command("go", "build", "-o", h.nodeBin, "./test/benchmark/stress/node")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build node binary: %v\n%s", err, out)
	}

	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:16-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env:          map[string]string{"POSTGRES_PASSWORD": "test", "POSTGRES_USER": "test", "POSTGRES_DB": "testdb"},
			Cmd:          []string{"postgres", "-c", "max_connections=500", "-c", "shared_preload_libraries=pg_stat_statements"},
			WaitingFor: wait.ForAll(
				wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(3*time.Minute),
				wait.ForListeningPort("5432/tcp"),
			).WithDeadline(4 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	host, _ := container.Host(ctx)
	port, _ := container.MappedPort(ctx, "5432")
	h.baseDSN = "postgres://test:test@" + host + ":" + port.Port() + "/%s?sslmode=disable"

	admin := h.open("testdb")
	defer admin.Close()
	deadline := time.Now().Add(90 * time.Second)
	for admin.Ping() != nil {
		if time.Now().After(deadline) {
			t.Fatal("Postgres did not accept connections")
		}
		time.Sleep(500 * time.Millisecond)
	}
	return h
}

func (h *harness) open(dbName string) *sql.DB {
	db, err := sql.Open("postgres", fmt.Sprintf(h.baseDSN, dbName))
	if err != nil {
		h.t.Fatal(err)
	}
	return db
}

func (h *harness) scenario(t *testing.T, name string) *scenario {
	t.Helper()
	h.nextIdx++
	dbName := "s_" + name
	admin := h.open("testdb")
	if _, err := admin.Exec(`CREATE DATABASE ` + dbName); err != nil {
		t.Fatalf("create database: %v", err)
	}
	admin.Close()

	s := &scenario{h: h, t: t, name: name, dsn: fmt.Sprintf(h.baseDSN, dbName), port: 19100 + h.nextIdx*10, expects: defaultExpectations()}
	s.db = h.open(dbName)
	s.db.SetMaxOpenConns(8)
	t.Cleanup(func() {
		s.stopNodes()
		s.db.Close()
	})

	sub, err := fs.Sub(migrations.FS, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	src, err := iofs.New(sub, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, s.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_, _ = m.Close()

	s.exec(stress.LedgerDDL)
	s.exec(`CREATE INDEX stress_ledger_wf ON stress_ledger (workflow_id)`)
	s.exec(`CREATE EXTENSION IF NOT EXISTS pg_stat_statements`)
	fmt.Fprintf(&s.report, "\n================ %s ================\n", name)
	return s
}

func (s *scenario) exec(q string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(q, args...); err != nil {
		s.t.Fatalf("%s: %v", strings.SplitN(strings.TrimSpace(q), "\n", 2)[0], err)
	}
}

func (s *scenario) logf(format string, args ...any) {
	fmt.Fprintf(&s.report, format+"\n", args...)
}

// violation records a broken invariant: it fails the scenario and goes in the report.
func (s *scenario) violation(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.logf("  VIOLATION: %s", msg)
	s.t.Errorf("%s: %s", s.name, msg)
}

// ---- seeding ----------------------------------------------------------------

func (s *scenario) seed(wfType string, n int, vars string) {
	s.exec(`INSERT INTO workflow (status, execution_count, retry_count, created, modified, next_activation,
			executor_group, workflow_type, external_id, business_key, state, state_vars)
		SELECT 'NEW', 0, 0, now(), now(), now(), 'default', $1, $1 || '-' || g, $1 || '-' || g, 'Init', $3
		FROM generate_series(1, $2::int) g`, wfType, n, vars)
	s.seeded += n
}

func (s *scenario) seedMix(k int) {
	s.seed(stress.TypeQuick, 2000*k, `{}`)
	s.seed(stress.TypeResched, 300*k, `{}`)
	s.seed(stress.TypeFlakyNil, 300*k, `{}`)
	s.seed(stress.TypeFlakyVal, 300*k, `{}`)
	s.seed(stress.TypeAlwaysFail, 200*k, `{}`)
	s.seed(stress.TypePanic, 100*k, `{}`)
	s.seed(stress.TypeParent, 200*k, `{}`)
}

func (s *scenario) prefill(n int) {
	s.exec(`INSERT INTO workflow (status, execution_count, retry_count, created, modified, next_activation, started,
			executor_group, workflow_type, external_id, business_key, state, state_vars)
		SELECT 'FINISHED', 1, 0, now() - interval '61 days', now() - interval '60 days' - (g || ' seconds')::interval,
			now() - interval '61 days', now() - interval '61 days',
			'default', 'StressFiller', 'filler-' || g, 'filler-' || g, 'Done', '{}'
		FROM generate_series(1, $1::int) g`, n)
	s.exec(`ANALYZE workflow`)
	s.logf("pre-filled %d finished rows", n)
}

// ---- nodes ------------------------------------------------------------------

func (s *scenario) startNodes(n int, extraEnv func(i int) []string) {
	s.t.Helper()
	s.exec(`SELECT pg_stat_statements_reset()`)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("node-%d", i)
		nd := &node{name: name, port: s.port + i, done: make(chan struct{}),
			logPath: filepath.Join(s.h.outDir, s.name+"-"+name+".log")}
		logFile, err := os.Create(nd.logPath)
		if err != nil {
			s.t.Fatal(err)
		}
		cmd := exec.Command(s.h.nodeBin)
		cmd.Env = append(os.Environ(),
			"GFLOW_DATABASE_TYPE=POSTGRES",
			"GFLOW_DATABASE_URL="+s.dsn+"&application_name=gflow-"+name,
			fmt.Sprintf("HTTP_ADDR=:%d", nd.port),
			"GFLOW_ENGINE_EXECUTOR_SIZE=16",
			"GFLOW_ENGINE_BATCH_SIZE=50",
			"GFLOW_ENGINE_CHECK_DB_INTERVAL=100ms",
			"GFLOW_ENGINE_STUCK_WORKFLOWS_INTERVAL=5s",
			"GFLOW_ENGINE_STUCK_WORKFLOWS_REPAIR_AFTER_MINUTES=1",
			"GFLOW_ENGINE_ORPHAN_WORKFLOWS_INTERVAL=2s",
			"GFLOW_ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER=5s",
			"GFLOW_MAINTENANCE_ENABLED=false",
			"STRESS_NODE="+name,
			"STRESS_LEDGER_URL="+s.dsn+"&application_name=ledger",
		)
		if extraEnv != nil {
			cmd.Env = append(cmd.Env, extraEnv(i)...)
		}
		cmd.Stdout, cmd.Stderr = logFile, logFile
		if err := cmd.Start(); err != nil {
			s.t.Fatalf("start %s: %v", name, err)
		}
		nd.cmd = cmd
		go func() {
			_ = cmd.Wait()
			logFile.Close()
			close(nd.done)
		}()
		s.nodes = append(s.nodes, nd)
	}
	for _, nd := range s.nodes {
		deadline := time.Now().Add(60 * time.Second)
		for {
			resp, err := http.Get(fmt.Sprintf("http://localhost:%d/healthz", nd.port))
			if err == nil {
				resp.Body.Close()
				break
			}
			select {
			case <-nd.done:
				s.violation("%s exited during startup (log %s)", nd.name, nd.logPath)
			default:
			}
			if time.Now().After(deadline) {
				s.t.Fatalf("%s did not become healthy", nd.name)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func (s *scenario) kill(i int) {
	nd := s.nodes[i]
	nd.killed = true
	_ = nd.cmd.Process.Signal(syscall.SIGKILL)
	<-nd.done
	s.logf("killed %s with SIGKILL", nd.name)
}

func (s *scenario) stopNodes() {
	for _, nd := range s.nodes {
		select {
		case <-nd.done:
		default:
			_ = nd.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-nd.done:
			case <-time.After(10 * time.Second):
				_ = nd.cmd.Process.Kill()
				<-nd.done
			}
		}
	}
}

// ---- running ----------------------------------------------------------------

// waitSettled waits until no stress workflow is left in a non-terminal status.
// It gives up early when the action log has not grown for quiet, which means
// the engine has nothing more it is going to do.
func (s *scenario) waitSettled(quiet, limit time.Duration) {
	start := time.Now()
	lastActions, lastChange := -1, time.Now()
	for {
		var open, actions, conns int
		err := s.db.QueryRow(`SELECT
			(SELECT count(*) FROM workflow WHERE workflow_type LIKE 'Stress%' AND status NOT IN ('FINISHED','FAILED','ERROR')),
			(SELECT count(*) FROM workflow_actions),
			(SELECT count(*) FROM pg_stat_activity WHERE datname = current_database())`).Scan(&open, &actions, &conns)
		if err != nil {
			s.t.Fatalf("poll: %v", err)
		}
		if conns > s.peakConns {
			s.peakConns = conns
		}
		if open == 0 {
			s.settledAfter = time.Since(start)
			return
		}
		if actions != lastActions {
			lastActions, lastChange = actions, time.Now()
		}
		if time.Since(lastChange) > quiet {
			s.logf("gave up after %s: %d workflows still open and no engine activity for %s",
				time.Since(start).Round(time.Second), open, quiet)
			return
		}
		if time.Since(start) > limit {
			s.logf("gave up at the %s limit: %d workflows still open", limit, open)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// terminateBackends kills engine connections for d, polling every interval and
// taking only connections that are in the middle of a statement: database/sql
// quietly replaces a dead idle connection, so only an in-flight kill is a fault.
func (s *scenario) terminateBackends(d, interval time.Duration) {
	go func() {
		end := time.Now().Add(d)
		n := 0
		for time.Now().Before(end) {
			var killed sql.NullBool
			_ = s.db.QueryRow(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
				WHERE datname = current_database() AND application_name LIKE 'gflow-node%' AND state = 'active'
				ORDER BY random() LIMIT 1`).Scan(&killed)
			if killed.Valid && killed.Bool {
				n++
			}
			time.Sleep(interval)
		}
		s.logf("terminated %d engine connections mid-statement over %s", n, d)
	}()
	time.Sleep(d + time.Second)
}

// parkWhileExecuting asks the API to move workflows to the manual Parked state
// while a worker is in the middle of running them. It returns the ids the API
// accepted (HTTP 200).
func (s *scenario) parkWhileExecuting() map[int64]bool {
	accepted := map[int64]bool{}
	tried := map[int64]bool{}
	codes := map[int]int{}
	end := time.Now().Add(25 * time.Second)
	for time.Now().Before(end) && len(tried) < 60 {
		rows, err := s.db.Query(`SELECT id FROM workflow WHERE workflow_type = $1 AND status = 'EXECUTING' LIMIT 20`, stress.TypeSlow)
		if err != nil {
			s.t.Fatal(err)
		}
		var ids []int64
		for rows.Next() {
			var id int64
			_ = rows.Scan(&id)
			if !tried[id] {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			tried[id] = true
			req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://localhost:%d/api/workflows/%d/state", s.port, id),
				bytes.NewBufferString(`{"state":"`+stress.StParked+`"}`))
			req.Header.Set("X-API-Key", adminAPIKey)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				codes[-1]++
				continue
			}
			resp.Body.Close()
			codes[resp.StatusCode]++
			if resp.StatusCode == http.StatusOK {
				accepted[id] = true
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.logf("manual state change on %d executing workflows, responses by HTTP code: %v", len(tried), codes)
	return accepted
}

func (s *scenario) checkParked(accepted map[int64]bool) {
	lost, double := 0, 0
	var sample int64
	for id := range accepted {
		var state, status string
		var work int
		if err := s.db.QueryRow(`SELECT state, status, (SELECT count(*) FROM stress_ledger WHERE workflow_id = w.id AND state = 'Work')
			FROM workflow w WHERE id = $1`, id).Scan(&state, &status, &work); err != nil {
			s.t.Fatal(err)
		}
		if state != stress.StParked {
			lost++
			sample = id
		}
		if work > 1 {
			double++
		}
	}
	if lost > 0 {
		s.violation("%d of %d manual state changes the API accepted were overwritten by the running worker (e.g. workflow %d)", lost, len(accepted), sample)
	}
	if double > 0 {
		s.violation("%d workflows ran Work more than once after a manual state change", double)
	}
}

func (s *scenario) explainClaim(label string) {
	rows, err := s.db.Query(`EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM workflow
		WHERE next_activation <= now() AND status IN ('NEW','IN_PROGRESS') AND executor_id IS NULL AND executor_group = 'default'
		ORDER BY next_activation ASC LIMIT 50`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	s.logf("%s:", label)
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		s.logf("    %s", line)
	}
}

func (s *scenario) checkFillerConserved(n int) {
	var live, archived int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM workflow WHERE workflow_type = 'StressFiller'),
		(SELECT count(*) FROM workflow_archive WHERE workflow_type = 'StressFiller')`).Scan(&live, &archived); err != nil {
		s.t.Fatal(err)
	}
	s.logf("filler rows: %d live + %d archived", live, archived)
	if live+archived != n {
		s.violation("filler rows not conserved: %d live + %d archived, want %d", live, archived, n)
	}
}

// ---- invariants and report --------------------------------------------------

func (s *scenario) finish() {
	s.t.Helper()
	time.Sleep(time.Second) // let the last writes of a run land

	for _, nd := range s.nodes {
		select {
		case <-nd.done:
			if !nd.killed {
				s.violation("%s exited on its own (log %s)", nd.name, nd.logPath)
			}
		default:
		}
	}

	var total int
	_ = s.db.QueryRow(`SELECT count(*) FROM workflow WHERE workflow_type LIKE 'Stress%' AND workflow_type <> 'StressFiller'`).Scan(&total)
	if s.settledAfter > 0 {
		s.logf("settled in %s: %d workflows, %.0f workflows/sec, peak %d connections",
			s.settledAfter.Round(10*time.Millisecond), total, float64(total)/s.settledAfter.Seconds(), s.peakConns)
	} else {
		s.logf("did NOT settle: %d workflows, peak %d connections", total, s.peakConns)
	}

	s.checkStatuses()
	s.checkLedger()
	s.checkVars()
	s.checkParents()
	s.reportActions()
	s.reportStatements()

	if err := appendFile(filepath.Join(s.h.outDir, "report.txt"), s.report.String()); err != nil {
		s.t.Logf("write report: %v", err)
	}
	s.t.Log(s.report.String())
}

func (s *scenario) checkStatuses() {
	rows, err := s.db.Query(`SELECT workflow_type, status, state, executor_id IS NOT NULL, count(*), min(id)
		FROM workflow WHERE workflow_type LIKE 'Stress%' AND workflow_type <> 'StressFiller' GROUP BY 1,2,3,4 ORDER BY 1,2,3,4`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	s.logf("final rows (type, status, state, has executor_id, count):")
	for rows.Next() {
		var typ, status, state string
		var hasExec bool
		var n int
		var sample int64
		_ = rows.Scan(&typ, &status, &state, &hasExec, &n, &sample)
		s.logf("    %-18s %-12s %-7s exec=%-5t %d", typ, status, state, hasExec, n)
		want, ok := s.expects[typ]
		if !ok {
			continue
		}
		if status != want.status || state != want.state {
			s.violation("%d %s ended %s/%s, want %s/%s (e.g. workflow %d)", n, typ, status, state, want.status, want.state, sample)
		}
	}
}

func (s *scenario) checkLedger() {
	var vals []string
	for typ, e := range s.expects {
		for state, r := range e.ledger {
			vals = append(vals, fmt.Sprintf("('%s','%s',%d,%d)", typ, state, r[0], r[1]))
		}
	}
	if len(vals) == 0 {
		return
	}
	sort.Strings(vals)
	rows, err := s.db.Query(`WITH exp(t, s, lo, hi) AS (VALUES `+strings.Join(vals, ",")+`),
		got AS (
			SELECT w.id, e.t, e.s, e.lo, e.hi,
				(SELECT count(*) FROM stress_ledger l WHERE l.workflow_id = w.id AND l.state = e.s) AS c,
				EXISTS (SELECT 1 FROM workflow_actions a WHERE a.workflow_id = w.id AND a.type = 'REPAIRED') AS repaired
			FROM workflow w JOIN exp e ON e.t = w.workflow_type)
		SELECT t, s, c, lo, hi, count(*), min(id) FROM got
		WHERE c < lo OR (c > hi AND NOT ($1 AND repaired))
		GROUP BY 1,2,3,4,5 ORDER BY 1,2,3`, s.allowRepairXtra)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var typ, state string
		var c, lo, hi, n int
		var sample int64
		_ = rows.Scan(&typ, &state, &c, &lo, &hi, &n, &sample)
		s.violation("%d %s ran state %s %d times, want %d..%d (e.g. workflow %d)", n, typ, state, c, lo, hi, sample)
	}
}

func (s *scenario) checkVars() {
	check := func(typ, key string, want int) {
		if _, ok := s.expects[typ]; !ok {
			return
		}
		rows, err := s.db.Query(`SELECT coalesce(state_vars::jsonb ->> $2, '<unset>'), count(*), min(id) FROM workflow
			WHERE workflow_type = $1 AND coalesce(state_vars::jsonb ->> $2, '') <> $3 GROUP BY 1`, typ, key, fmt.Sprint(want))
		if err != nil {
			s.t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var got string
			var n int
			var sample int64
			_ = rows.Scan(&got, &n, &sample)
			s.violation("%d %s have state var %s=%s, want %d (e.g. workflow %d)", n, typ, key, got, want, sample)
		}
	}
	check(stress.TypeResched, "n", stress.ReschedTicks)
	check(stress.TypeFlakyNil, "attempts", stress.FlakyFailures+1)
	check(stress.TypeFlakyVal, "attempts", stress.FlakyFailures+1)
}

func (s *scenario) checkParents() {
	if _, ok := s.expects[stress.TypeParent]; !ok {
		return
	}
	var lostWake, wrongKids, early int
	var sample sql.NullInt64
	err := s.db.QueryRow(`WITH p AS (
			SELECT w.id, w.status, w.state, w.state_vars,
				(SELECT count(*) FROM workflow c WHERE c.parent_workflow_id = w.id) AS kids,
				(SELECT count(*) FROM workflow c WHERE c.parent_workflow_id = w.id AND c.status = 'FINISHED') AS kids_done
			FROM workflow w WHERE w.workflow_type = $1)
		SELECT count(*) FILTER (WHERE status <> 'FINISHED' AND kids = $2 AND kids_done = $2),
			min(id) FILTER (WHERE status <> 'FINISHED' AND kids = $2 AND kids_done = $2),
			count(*) FILTER (WHERE state <> 'Init' AND state <> 'Spawn' AND kids <> $2),
			count(*) FILTER (WHERE state_vars::jsonb ->> 'sawUnfinishedDoneChild' = '1')
		FROM p`, stress.TypeParent, stress.ChildrenPerParent).Scan(&lostWake, &sample, &wrongKids, &early)
	if err != nil {
		s.t.Fatal(err)
	}
	if lostWake > 0 {
		s.violation("%d parents are still waiting although all their children finished: the wake was lost (e.g. workflow %d)", lostWake, sample.Int64)
	}
	if wrongKids > 0 {
		s.violation("%d parents do not have exactly %d children", wrongKids, stress.ChildrenPerParent)
	}
	s.logf("parents woken while a child was in its end state but not yet FINISHED: %d", early)
}

func (s *scenario) reportActions() {
	rows, err := s.db.Query(`SELECT type, count(*) FROM workflow_actions GROUP BY 1 ORDER BY 2 DESC`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var typ string
		var n int
		_ = rows.Scan(&typ, &n)
		parts = append(parts, fmt.Sprintf("%s=%d", typ, n))
	}
	s.logf("actions: %s", strings.Join(parts, " "))
}

func (s *scenario) reportStatements() {
	rows, err := s.db.Query(`SELECT calls, round(total_exec_time::numeric, 0), round(mean_exec_time::numeric, 3), left(regexp_replace(query, '\s+', ' ', 'g'), 110)
		FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND query NOT ILIKE '%pg_stat%' AND query NOT ILIKE '%stress_ledger%'
		ORDER BY total_exec_time DESC LIMIT 8`)
	if err != nil {
		s.logf("pg_stat_statements unavailable: %v", err)
		return
	}
	defer rows.Close()
	s.logf("top statements (calls, total ms, mean ms):")
	for rows.Next() {
		var calls int64
		var total, mean float64
		var q string
		_ = rows.Scan(&calls, &total, &mean, &q)
		s.logf("    %8d %8.0f %8.3f  %s", calls, total, mean, q)
	}
}

var reportMu sync.Mutex

func appendFile(path, text string) error {
	reportMu.Lock()
	defer reportMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}
