package common

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/internal/util"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

const testAPIKey = "b5f0e8c4-daa6-465c-bded-50ca22b798b2"

// VerifyExecutorStats is the body of TestExecutorStatsRecorded for every
// dialect. The engine must already be running with a one second stats flush
// interval. It runs one quick workflow to completion, waits for the executor
// row and its executor_stats row to appear, then exercises the repository
// queries behind the executors page directly against db and requests the page.
func VerifyExecutorStats(t *testing.T, port int, db *sql.DB) {
	t.Helper()
	clock := core.NewRealClock()
	executorRepo := repository.NewExecutorRepository(db, clock)
	statsRepo := repository.NewExecutorStatsRepository(db, clock)
	workflowRepo := repository.NewWorkflowRepository(db, clock)
	client := &http.Client{Timeout: 10 * time.Second}

	// Run one workflow to completion so the executor records a finished run.
	WaitForExecutors(t, port, 30*time.Second)
	wfID := createQuickWorkflow(t, port, client)
	waitForWorkflowStatus(t, port, client, wfID, "FINISHED", 30*time.Second)

	// (a) the executors row carries worker count and group.
	var exec *domain.Executor
	waitFor(t, 20*time.Second, "an executor row with worker_count and executor_group", func() bool {
		list, err := executorRepo.GetExecutorsActiveSince(time.Now().Add(-24 * time.Hour))
		if err != nil {
			t.Fatalf("GetExecutorsActiveSince: %v", err)
		}
		for _, e := range list {
			if e.WorkerCount > 0 && e.Group != "" {
				exec = e
				return true
			}
		}
		return false
	})
	t.Logf("executor: %+v", *exec)

	// (b) an executor_stats row with at least one finished run.
	waitFor(t, 20*time.Second, "an executor_stats row with runs_finished >= 1", func() bool {
		sums, err := statsRepo.SumRunsByExecutor([]int64{exec.ID})
		if err != nil {
			t.Fatalf("SumRunsByExecutor: %v", err)
		}
		return sums[exec.ID] >= 1
	})
	recent, err := statsRepo.FindSince([]int64{exec.ID}, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("FindSince (recent): %v", err)
	}
	if len(recent) == 0 {
		t.Fatalf("FindSince returned no rows for the last hour")
	}
	for _, s := range recent {
		if s.Bucket.IsZero() || s.Bucket.Before(time.Now().Add(-time.Hour)) || s.Bucket.After(time.Now().Add(time.Hour)) {
			t.Errorf("stats bucket %v is not within an hour of now", s.Bucket)
		}
	}

	// Heartbeat round trip. Use a second executor row that no engine
	// heartbeats, so nothing can overwrite the values between write and read.
	startedAt := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Millisecond)
	silent := &domain.Executor{
		Name: "stats-check-silent", Started: startedAt, LastActive: startedAt,
		Group: "stats-check-group", WorkerCount: 9, QueueCapacity: 11, Version: "v-test",
	}
	if _, err := executorRepo.Save(silent); err != nil {
		t.Fatalf("Save silent executor: %v", err)
	}
	findSilent := func() *domain.Executor {
		list, err := executorRepo.GetExecutorsActiveSince(time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatalf("GetExecutorsActiveSince: %v", err)
		}
		for _, e := range list {
			if e.ID == silent.ID {
				return e
			}
		}
		return nil
	}
	saved := findSilent()
	if saved == nil {
		t.Fatalf("saved executor %d missing from GetExecutorsActiveSince(1h)", silent.ID)
	}
	if saved.Name != silent.Name || saved.Group != "stats-check-group" || saved.WorkerCount != 9 ||
		saved.QueueCapacity != 11 || saved.Version != "v-test" || saved.BusyWorkers != 0 || saved.QueueDepth != 0 {
		t.Errorf("executor did not round-trip from Save: %+v", *saved)
	}
	if !saved.Started.Equal(startedAt) || !saved.LastActive.Equal(startedAt) {
		t.Errorf("saved started/last_active = %v / %v, want %v", saved.Started, saved.LastActive, startedAt)
	}
	hb := time.Now().UTC().Truncate(time.Millisecond)
	if err := executorRepo.UpdateHeartbeat(silent.ID, hb, 3, 7); err != nil {
		t.Fatalf("UpdateHeartbeat: %v", err)
	}
	beat := findSilent()
	if beat == nil {
		t.Fatalf("heartbeated executor %d missing from GetExecutorsActiveSince(1h)", silent.ID)
	}
	if beat.BusyWorkers != 3 || beat.QueueDepth != 7 {
		t.Errorf("after UpdateHeartbeat busy/queue = %d/%d, want 3/7", beat.BusyWorkers, beat.QueueDepth)
	}
	if !beat.LastActive.Equal(hb) {
		t.Errorf("after UpdateHeartbeat last_active = %v, want %v", beat.LastActive, hb)
	}
	if !beat.Started.Equal(startedAt) || beat.Group != "stats-check-group" || beat.WorkerCount != 9 {
		t.Errorf("UpdateHeartbeat changed other columns: %+v", *beat)
	}
	if far, err := executorRepo.GetExecutorsActiveSince(time.Now().Add(time.Hour)); err != nil || len(far) != 0 {
		t.Errorf("GetExecutorsActiveSince(future) = %d rows, err %v; want none", len(far), err)
	}

	// Stats rows: save, find, sum and delete with known buckets.
	old := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	if err := statsRepo.Save(&domain.ExecutorStat{
		ExecutorID: exec.ID, Bucket: old, RunsFinished: 40, Errors: 2, Retries: 3, Repairs: 4, BusyWorkers: 5, QueueDepth: 6,
	}); err != nil {
		t.Fatalf("Save stat: %v", err)
	}
	rows, err := statsRepo.FindSince([]int64{exec.ID, exec.ID + 1000}, old.Add(-time.Minute))
	if err != nil {
		t.Fatalf("FindSince: %v", err)
	}
	if len(rows) < 2 || !rows[0].Bucket.Equal(old) {
		t.Fatalf("FindSince should return the old bucket first, got %+v", rows)
	}
	want := domain.ExecutorStat{ExecutorID: exec.ID, Bucket: rows[0].Bucket, RunsFinished: 40, Errors: 2, Retries: 3, Repairs: 4, BusyWorkers: 5, QueueDepth: 6}
	if rows[0] != want {
		t.Errorf("stored stat = %+v, want %+v", rows[0], want)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Bucket.Before(rows[i-1].Bucket) {
			t.Errorf("FindSince rows are not ordered by bucket: %+v", rows)
		}
	}
	sums, err := statsRepo.SumRunsByExecutor([]int64{exec.ID, exec.ID + 1000})
	if err != nil {
		t.Fatalf("SumRunsByExecutor: %v", err)
	}
	if sums[exec.ID] < 41 {
		t.Errorf("SumRunsByExecutor = %d, want at least 41 (40 saved plus the finished workflow)", sums[exec.ID])
	}
	if _, ok := sums[exec.ID+1000]; ok {
		t.Errorf("an executor with no rows should be absent from the sums: %v", sums)
	}
	n, err := statsRepo.DeleteOlderThan(old.Add(time.Minute))
	if err != nil {
		t.Fatalf("DeleteOlderThan: %v", err)
	}
	if n != 1 {
		t.Errorf("DeleteOlderThan deleted %d rows, want 1", n)
	}
	after, err := statsRepo.FindSince([]int64{exec.ID}, old.Add(-time.Minute))
	if err != nil {
		t.Fatalf("FindSince after delete: %v", err)
	}
	if len(after) == 0 || after[0].Bucket.Equal(old) {
		t.Errorf("the old bucket should be gone, got %+v", after)
	}

	// Workflow queries. Use a group no engine serves so nothing picks these up.
	now := time.Now().UTC()
	executing := &domain.Workflow{
		Status: "EXECUTING", Created: now, Modified: now,
		ExecutorID:    sql.NullString{String: strconv.FormatInt(exec.ID, 10), Valid: true},
		ExecutorGroup: "stats-check-nobody", WorkflowType: "QuickWorkflow",
		ExternalID: "stats-check-executing", BusinessKey: "stats-check", State: "Init",
	}
	if _, err := workflowRepo.Save(executing); err != nil {
		t.Fatalf("save EXECUTING workflow: %v", err)
	}
	overdueAt := now.Add(-2 * time.Hour)
	overdue := &domain.Workflow{
		Status: "NEW", Created: now, Modified: now,
		NextActivation: sql.NullTime{Time: overdueAt, Valid: true},
		ExecutorGroup:  "stats-check-nobody", WorkflowType: "QuickWorkflow",
		ExternalID: "stats-check-overdue", BusinessKey: "stats-check", State: "Init",
	}
	if _, err := workflowRepo.Save(overdue); err != nil {
		t.Fatalf("save overdue workflow: %v", err)
	}
	got, err := workflowRepo.FindExecutingByExecutors([]int64{exec.ID, exec.ID + 1000}, 10)
	if err != nil {
		t.Fatalf("FindExecutingByExecutors: %v", err)
	}
	if len(*got) != 1 || (*got)[0].ID != executing.ID {
		t.Errorf("FindExecutingByExecutors = %+v, want only workflow %d", *got, executing.ID)
	}
	if none, err := workflowRepo.FindExecutingByExecutors([]int64{exec.ID + 1000}, 10); err != nil || len(*none) != 0 {
		t.Errorf("FindExecutingByExecutors(other) = %v, err %v; want none", none, err)
	}
	count, oldest, err := workflowRepo.GetOverdueSummary(models.PriorityNormal)
	if err != nil {
		t.Fatalf("GetOverdueSummary: %v", err)
	}
	if count < 1 || !oldest.Valid {
		t.Fatalf("GetOverdueSummary = %d, %+v; want at least one overdue workflow", count, oldest)
	}
	if d := oldest.Time.Sub(overdueAt); d < -2*time.Second || d > 2*time.Second {
		t.Errorf("oldest overdue = %v, want about %v", oldest.Time, overdueAt)
	}

	// The page itself, authenticated with the API key.
	body := getPage(t, port, client, "/executors/live")
	if !strings.Contains(body, exec.Name) {
		t.Errorf("/executors/live does not mention the executor %q:\n%s", exec.Name, body)
	}
	if link := fmt.Sprintf(`href="/details/%d"`, executing.ID); !strings.Contains(body, link) {
		t.Errorf("/executors/live does not list the running workflow (%s)", link)
	}
	if page := getPage(t, port, client, "/executors"); !strings.Contains(page, "/executors/live") {
		t.Errorf("/executors does not load the live fragment")
	}
}

func createQuickWorkflow(t *testing.T, port int, client *http.Client) int64 {
	t.Helper()
	data, _ := json.Marshal(models.CreateWorkflowRequest{
		ExternalID:    "external-id-stats",
		ExecutorGroup: "default",
		WorkflowType:  "QuickWorkflow",
		BusinessKey:   "business-key-stats",
		StateVars:     map[string]string{"ip": "127.0.0.1"},
	})
	req, err := http.NewRequest("POST", fmt.Sprintf("http://localhost:%d/api/workflows", port), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", testAPIKey)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/workflows: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/workflows: got %d", resp.StatusCode)
	}
	wf, err := util.DecodeJSONBodyResponse[models.CreateWorkflowResponse](resp)
	if err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	return wf.ID
}

func waitForWorkflowStatus(t *testing.T, port int, client *http.Client, id int64, status string, timeout time.Duration) {
	t.Helper()
	waitFor(t, timeout, fmt.Sprintf("workflow %d to reach %s", id, status), func() bool {
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://localhost:%d/api/workflows/%d", port, id), nil)
		req.Header.Set("X-API-Key", testAPIKey)
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false
		}
		wf, err := util.DecodeJSONBodyResponse[models.WorkflowApiResponse](resp)
		if err != nil {
			return false
		}
		return wf.Status == status
	})
}

func getPage(t *testing.T, port int, client *http.Client, path string) string {
	t.Helper()
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://localhost:%d%s", port, path), nil)
	req.Header.Set("X-API-Key", testAPIKey)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: got %d: %s", path, resp.StatusCode, body)
	}
	return string(body)
}

// waitFor polls cond every 100ms until it is true or the timeout passes.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, what)
}
