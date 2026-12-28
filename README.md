# GopherFlow

[![CI](https://github.com/RealZimboGuy/gopherflow/actions/workflows/ci.yml/badge.svg)](https://github.com/RealZimboGuy/gopherflow/actions/workflows/ci.yml)
[![Lint](https://github.com/RealZimboGuy/gopherflow/actions/workflows/lint.yml/badge.svg)](https://github.com/RealZimboGuy/gopherflow/actions/workflows/lint.yml)
[![codecov](https://codecov.io/gh/RealZimboGuy/gopherflow/branch/master/graph/badge.svg)](https://codecov.io/gh/RealZimboGuy/gopherflow)
[![Go Reference](https://pkg.go.dev/badge/github.com/RealZimboGuy/gopherflow.svg)](https://pkg.go.dev/github.com/RealZimboGuy/gopherflow)
[![Go Version](https://img.shields.io/github/go-mod/go-version/RealZimboGuy/gopherflow)](https://github.com/RealZimboGuy/gopherflow/blob/master/go.mod)
[![Docker Image](https://img.shields.io/docker/v/juliangpurse/gopherflow?label=docker&sort=semver)](https://hub.docker.com/r/juliangpurse/gopherflow)
[![License](https://img.shields.io/github/license/RealZimboGuy/gopherflow)](LICENSE)

**Temporal-style durable workflows without running Temporal.**

<p align="center">
  <img src="logo_transparent.png" alt="GopherFlow" height="380">
  <img src="screenshots/executed-path.gif" alt="A workflow advancing through its states, with the executed path highlighted on the generated diagram" height="380">
</p>

<p align="center"><em>The diagram is generated from the workflow definition. Blue marks the path this run actually took.</em></p>

Write workflows as plain Go structs. Every state transition is persisted to a database you already run — Postgres, MySQL or SQLite — so workflows survive restarts, crashes and deploys, and resume from where they stopped. The engine, the REST API and the web console are a library you import into your own binary: no control-plane cluster, no broker, no sidecar, no separate worker fleet to operate.

```
go get github.com/RealZimboGuy/gopherflow@v1.15.3
```

## Why GopherFlow

- **One static binary, one database.** `gopherflow.Setup(registry)` in your `main()` gives you the engine, the API and the console. Schema migrations run themselves on start. Pure Go, no cgo — the container runs under the default seccomp profile and cross-compiles without a C toolchain.
- **No determinism rules to learn.** States are ordinary Go methods that return the next state. Keep them idempotent and the engine handles persistence, retry and backoff — there is no replay model and no workflow-versioning trap.
- **Operable on day one.** Dashboard, search by type, state and status, per-workflow action history, a live view of every node (busy workers, queue, runs per minute, errors), and a flow diagram generated from the definition with the executed path overlaid.
- **Scale by starting another copy.** Executors register in the database, heartbeat, and repair each other's stuck workflows. Adding capacity means running your binary again.

## How it compares

|                             | **GopherFlow**              | **Temporal (self-hosted)**                                                    | **Dagu**                      | **Hand-rolled cron + DB** |
| --------------------------- | --------------------------- | ----------------------------------------------------------------------------- | ----------------------------- | ------------------------- |
| What you operate            | your binary + a DB          | frontend / history / matching / worker services, a DB, often Elasticsearch, plus your own workers | one binary + files on disk    | your binary + a DB        |
| How workflows are defined   | Go structs and methods      | Go / Java / TS / Python SDK, replay-deterministic code                         | YAML DAGs of commands         | however you write them    |
| Durable state, retry, resume| built in                    | built in                                                                      | per-step retry and run history| you build it              |
| Web console                 | built in                    | built in (separate UI service)                                                | built in                      | you build it              |
| Parent / child, parallel fan-out | yes                    | yes, plus signals, queries, timers, sagas                                     | DAG deps and nested DAGs      | you build it              |
| What you have to learn      | one Go interface            | determinism, versioning, task queues                                          | the YAML schema               | nothing, until it grows   |
| Scale ceiling               | ~19k workflows/min on one laptop + SQLite ([measured](#performance)) | very high, multi-cluster                                        | single-node scheduler         | whatever you build        |

Choose **Temporal** if you need signals and queries, workers in several languages, or scale that outgrows a single database. Choose **Dagu** if your steps are shell commands on a schedule rather than Go code. Choose **GopherFlow** if you want durable, retryable, observable business workflows written in Go — without operating another distributed system to get them.

## Highlights

- Define workflows in Go using a state-machine approach
- each function is idempotent and can be retried
- Persistent storage (Postgres, SQLite, Mysql supported) with action history
- Concurrent execution with executor registration, heartbeats, and stuck-workflow repair
- Low-priority backlogs: work through thousands of workflows on a capped share of the workers without slowing online work
- Web console (dashboard, search, definitions with diagrams, live executor load and throughput graphs, details)
- Built-in maintenance workflow that archives old finished workflows, deletes old archived ones and trims long action histories; archived workflows stay searchable and can be restored
- Mermaid-like flow visualization generated from workflow definitions
- Container-friendly, single-binary deployment
- Parent / Child Workflows
- - GopherFlow supports parent workflows spawning child workflows, allowing for parallel execution and coordination.
- - **Spawn Children**: A parent workflow can create multiple child workflow requests.
- - **Wait & Wake**: The parent can wait for children to complete. Children can explicitly wake their parent when they reach a certain state or finish.
- - **Parallel Execution**: Child workflows run independently and in parallel.


## Quick start

Prerequisites:
- Go 1.26+ (or Docker if you prefer containers)

## Demo Application
This starts the demo application with a SQLite database, there are two workflows

* DemoWorkflow - does some ficticious steps and adds some variables
* GetIpWorkflow - gets the current public IP address from ifconfig.io and puts it into a state variable

        docker run -p 8080:8080 \
        -e GFLOW_DATABASE_TYPE=SQLLITE \
        -e GFLOW_DATABASE_SQLLITE_FILE_NAME=/data/gflow.db \
        -v gflow-data:/data \
        juliangpurse/gopherflow:1.15.3

Access the web console at http://localhost:8080/

    Username : admin
    Password : admin

Change the password from **Change password** in the sidebar. Every user can
change their own password there (it asks for the current one); an admin can
also set any user's password on the Edit User page.

The session cookie is marked `Secure` when the console is served over HTTPS or
behind a proxy that sends `X-Forwarded-Proto: https`, and left off for plain
HTTP such as localhost. Set `GFLOW_WEB_COOKIE_SECURE` to `true` or `false` to
force it either way (default `auto`).

The database lives in the named volume `gflow-data`, which survives `docker rm`
and can be removed with `docker volume rm gflow-data`.

To keep the database file in the current directory instead, bind mount it and
run as yourself. The image runs as a non-root user, so a bind mount owned by
your account is not writable by the container unless you say who to run as:

        docker run -p 8080:8080 \
        -e GFLOW_DATABASE_TYPE=SQLLITE \
        -e GFLOW_DATABASE_SQLLITE_FILE_NAME=/data/gflow.db \
        -v "$(pwd):/data" \
        --user $(id -u):$(id -g) \
        juliangpurse/gopherflow:1.15.3

### Postgres quickstart (docker compose)

SQLite serialises writes, so Postgres takes you further on concurrent
executions. The `docker-compose.yml` at the repo root brings up Postgres and
the demo image wired together:

        docker compose up

That gives you a working console at http://localhost:8080/ (admin / admin)
with a real database behind it. Migrations run automatically on start —
there is no init step. The compose file spells out the `GFLOW_DATABASE_*`
environment variables rather than hiding them in an `.env`, so it doubles as
documentation of how to configure a database connection. Postgres data lives
in the named volume `gopherflow-postgres`.

## Web Console

<p align="center">
<img src="screenshots/dashboard_view.png" alt="Dashboard: workflow counts by type and status" width="32%">
<img src="screenshots/workflow_view.png" alt="A single workflow with its action history" width="32%">
<img src="screenshots/definition.png" alt="A workflow definition rendered as a flow diagram" width="32%">
</p>

### Executors

<p align="center">
<img src="screenshots/executors.png" alt="Executors page: live nodes, busy workers, throughput and problems, a runs-per-minute chart and a card per node" width="90%">
</p>

The Executors page shows what the cluster is doing right now, refreshed every
15 seconds:

- **Summary tiles** — live nodes, workers busy out of total capacity,
  throughput (a 5-minute average), and errors, retries, repairs and overdue
  workflows over the last 15 minutes.
- **Workflow runs per minute** — finished runs and errors across all nodes for
  the last 60 minutes, ending at the last complete minute.
- **A card per live node** — its group and version, uptime and last heartbeat,
  busy workers and queue depth as of the last heartbeat (plus the peak over the
  last 2 minutes, since short runs finish between heartbeats), its own
  60-minute graph, and the workflows it is running right now, each linking to
  its details.
- **Stopped executors** — nodes seen in the last 48 hours that are no longer
  heartbeating, collapsed into an expandable section with how long each ran
  and how many runs it recorded within the retention period.

A node counts as live while its heartbeat is less than 2 minutes old. Each node
registers under its hostname; where every host reports `localhost` (Cloud Run,
some containers) it uses the revision name, or `node`, plus a short random
suffix, and `EXECUTOR_NAME` overrides both.

The graphs are fed by the `executor_stats` table: each node writes one small
row per flush interval, and rows older than the retention period are deleted
automatically. The page never reads the action history, so it stays cheap on a
large database. Graphs start empty after an upgrade and fill in as nodes
report.

| Setting | Default | Meaning |
| --- | --- | --- |
| `GFLOW_ENGINE_STATS_FLUSH_INTERVAL` | `60s` | How often each node writes an `executor_stats` row (a Go duration, `1s` to `60s`) |
| `GFLOW_ENGINE_STATS_RETENTION_DAYS` | `7` | How many days of `executor_stats` rows to keep |
| `EXECUTOR_NAME` | hostname | The name this node registers under |
| `GFLOW_MAINTENANCE_ENABLED` | `true` | Create the maintenance instance on start. When `false` nothing is created; an instance that already exists is left alone, so stop it from the console |

Upgrading from a release without this page adds a schema migration. Upgrade
every node together: a node still on the old version will refuse to start once
the migration has run. Upgrade all nodes of an executor group together for a
second reason: an older node that picks up the `gopherflowMaintenance` instance
does not know the type.

### Search

Search filters by ID, external ID or business key, status, workflow type,
state, executor group and priority. The State filter lists the states of the selected
workflow type, so it is enabled once a type is chosen. The Status, Workflow
type, State and limit filters are type-to-search dropdowns.

Tick **Search archived** to search the archive instead of the live workflows
(see below). Archived results are marked "Archived" and open a read-only details
page.

### Maintenance and archiving

The `workflow` and `workflow_actions` tables grow without bound, so GopherFlow
runs a built-in workflow, `gopherflowMaintenance`, that keeps them small. You
do not register it, and it cannot be created manually (the console and the API
refuse it). On start, each node's executor group gets one instance
(external ID `gopherflowMaintenance:<group>`, shown with the other workflows in
the console) unless a live one already exists. Each run, in this order:

1. **Deletes from the archive** the archived workflows (and their actions)
   archived more than `deleteArchivedAfterDays` ago.
2. **Archives** workflows with status FINISHED, FAILED or ERROR that were last
   modified more than `archiveAfterDays` ago, moving the workflow and its
   actions to the `workflow_archive` and `workflow_actions_archive` tables in
   one transaction. A workflow that is still live is never archived, a parent
   waits until its children are archived, and a child is kept while its parent
   is still running. A workflow parked in a Manual state has status FINISHED
   and is archived like any other.
3. **Trims action history**: a live workflow with more than
   `maxActionsPerWorkflow` action rows loses its oldest rows. Trimmed rows are
   deleted permanently, not archived. The limit is not hard: a workflow can
   pass it between runs.

Each run writes a `LOG` action on the maintenance instance, such as
`Archived:120 Deleted archived:40 Trimmed actions:300`, or `No actions`. A run
stops starting new batches after 60 seconds and, if work is left, runs again
in a minute instead of waiting for the full interval. A problem in a run (a bad
variable, a database error) is reported in that action and tried again at the
next interval; it does not stop the workflow.

The retention is set by state variables on the maintenance instance. They are
created with these defaults, so you can edit them from the details page or the
API without a redeploy. An edit applies from the next run. `0` turns that step
off (for the interval and batch size it means "use the default").

| State variable | Default | Meaning |
| --- | --- | --- |
| `archiveAfterDays` | `30` | Days a finished workflow rests before it is archived (`0` = off) |
| `deleteArchivedAfterDays` | `365` | Days an archived workflow is kept, counted from when it was archived (`0` = off) |
| `runIntervalMinutes` | `60` | Minutes between runs |
| `batchSize` | `500` | Workflows moved or deleted per transaction (at most 500) |
| `maxActionsPerWorkflow` | `1000` | Newest action rows kept per live workflow (`0` = off) |

A value that is not a non-negative integer turns that step off for the run and
is reported in the run's action. Limits: day values above 36500 are rejected,
so that step is skipped for the run and reported in the run's action;
`runIntervalMinutes` above 525600 falls back to 60; `maxActionsPerWorkflow`
above 1000000 switches trimming off for the run; `batchSize` above 500 is
treated as 500.

`GFLOW_MAINTENANCE_ENABLED` (default `true`, see the settings table above)
controls whether the instance is created on start. When `false` nothing is
created, and an instance that already exists is left alone, so stop it from the
console.

The first run happens one run interval (60 minutes by default) after the
instance is first created, which gives you time to change the state variables or
set them to `0` before anything is archived or trimmed. Catching up a large
backlog takes many runs: each run stops after 60 seconds of work and resumes a
minute later. Trimmed action rows are permanently deleted.

If the maintenance instance ever ends at rest (an operator moves it to `Finish`,
or it ends in ERROR), the next application start creates a new instance with the
default variables. To switch a step off, set its variable to `0` rather than
finishing the instance. To stop maintenance entirely, set
`GFLOW_MAINTENANCE_ENABLED=false` and finish the instance. An application that
registers its own workflow under the name `gopherflowMaintenance` gets no
built-in instance.

**Reading the archive.** Search can look in the archive (the "Search archived"
checkbox, or `"archived": true` in `POST /api/workflows/search`).
`GET /api/workflows/{id}` and `GET /api/actions/byWorkflowId/{id}` fall back to
the archive, and the workflow response carries `archived` and `archivedAt`.
Archived workflows cannot be changed: every other endpoint looks only at the
live table and answers not found. The home overview and definition counts show
live workflows only. A new workflow may reuse the external ID of an archived
one.

**Restore.** The details page of an archived workflow has a "Restore to
active" button, and `POST /api/workflows/{id}/restore` does the same (200, 404
if the workflow is not archived, 409 if any workflow in the live
tables already uses its external ID, whatever its type or status). The workflow and its actions return to the live tables with their
original IDs, `modified` is set to now so the next run does not archive it
again, and a `RESTORED` action records who did it. Status, state and state
variables are unchanged; move it on with the normal controls. An archived parent
is restored with it (and its parent, and so on), since the live table needs it;
if the parent no longer exists anywhere, the workflow is restored without the
parent link. Children stay in the archive.

**Upgrading.** The release adds migration 000005, which creates the two archive
tables and adds an index on `workflow.parent_workflow_id` (on Postgres this
briefly write-locks the `workflow` table while it builds). MySQL 8.0 or later is
required for archiving: earlier versions can reuse an auto-increment id after a
restart, which would collide with an archived row. The first run happens one run
interval (60 minutes by default) after the instance is first created. On that
run, workflows that have been at rest for more than 30 days move to the archive
and workflows with more than 1000 action rows lose their oldest ones
permanently. Nothing is deleted from the archive for a year, because that age
counts from the moment of archiving. If you do not want this, set
`GFLOW_MAINTENANCE_ENABLED=false` before upgrading, or change `archiveAfterDays`
and `maxActionsPerWorkflow` on the maintenance instance (to `0` to turn them off)
before the first run.

### Users and roles

Every user has one of two roles, set when the user is created or edited on the
Users tab:

- **Admin** can do everything: create workflows, change a workflow's state or
  state variables, restore archived workflows, manage users, and see the
  Settings page.
- **Read only** can look but not change. A read-only user can see the dashboard,
  search (live and archive), workflow details with their actions and state
  variables, definitions and executors. They cannot create a workflow, update a
  state or state variable, restore an archived workflow, or see the Users and
  Settings tabs. The console hides those controls, and the server refuses the
  request regardless: the answer is `403` with `Forbidden: read-only user`.
  `POST /api/workflows/search` is a read and works for a read-only user.

The role applies to a user's API key as well as the console login, so an API
key belonging to a read-only user can call every `GET` endpoint (except
`/api/users`) and the search, but gets `403` on every endpoint that creates or
changes data and on all of `/api/users`. The role is read from the database on
each request, so demoting a user takes effect on their next request, including
for a session that is already signed in.

In the console the role is a required choice and defaults to "Read only". In
the API, `POST /api/users` takes `"role": "ADMIN"` or `"role": "READ_ONLY"`; if
`role` is left out the user is created as `ADMIN`, so existing API clients keep
working, and any other value is a `400`. `GET /api/users` and the Users tab show
each user's role. The users API never returns password hashes or session
ids; it does return each user's API key, which is why it is admin only. The API can create and delete users; changing a role, disabling a user or
changing an API key is done in the console. GopherFlow will not let you delete,
disable or demote the last enabled admin (the API answers `409` to a delete, the
console shows the message).

Manual changes are attributed. When someone changes a workflow's state or a
state variable from the console or the API, the `LOG` action added to that
workflow names the user, for example `User admin manually changed state to
Init`. A request made with an API key is named after the key's user.

A manual state change is refused while a worker holds the workflow. If its
status is `SCHEDULED` or `EXECUTING`, the API answers `409` with `workflow is
executing, try again`; the worker would otherwise overwrite the change when it
finished.

**Upgrading.** The release adds migration 000006, which adds a `role` column to
`users`. Every existing user, including the seeded `admin`, becomes an Admin, so
nothing changes for them until you set someone to Read only. On Postgres the
migration also moves the `users` id sequence past the seeded admin, which fixes
a duplicate key error when creating the first user on a fresh database.

### Recovery

Two background checks put a stranded workflow back in the queue. Both mark it
with a `REPAIRED` action, and both mean the state it was in runs again, so a
state must tolerate being run twice.

- **A node died.** Every node looks for workflows held by an executor that has
  stopped heartbeating and re-queues them. Tune with
  `GFLOW_ENGINE_STUCK_WORKFLOWS_INTERVAL` (default `60s`) and
  `GFLOW_ENGINE_STUCK_WORKFLOWS_REPAIR_AFTER_MINUTES` (default `5`).
- **A write failed on a live node.** If a database statement fails part-way
  through a run, the row still names the node although nothing is running it.
  Each node knows what it has in flight, so it releases any workflow it holds on
  paper but is not running. Tune with `GFLOW_ENGINE_ORPHAN_WORKFLOWS_INTERVAL`
  (default `60s`) and `GFLOW_ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER` (default
  `5m`, how long the row must be untouched). A long-running state is never
  released by this check, however long it takes.

**Stopping a node.** When the context passed to `app.Run` is cancelled, the node stops claiming work, lets each
running workflow finish its current state and save the result, and hands back
every workflow it had claimed but not started, so other nodes pick those up at
once instead of after the repair delay. `Run` returns once that is done and the
database is closed. A state still running after `GFLOW_ENGINE_SHUTDOWN_TIMEOUT`
(default `30s`) is left for the repair service. Give your container a stop
grace period a little longer than this timeout. Go does not cancel the context
on `SIGTERM` by itself: create it with `signal.NotifyContext(ctx, os.Interrupt,
syscall.SIGTERM)` as in the [main function](#main-function) example. The
`gopherflow` binary and Docker image already do.

A node skips workflows whose type it has not registered and leaves them for a
node that has, so nodes running different versions can share a database during
a rolling deploy.

**Upgrading an embedded server.** `app.Run` now serves only GopherFlow's routes.
If you relied on it serving handlers registered on `http.DefaultServeMux`, mount
`app.Handler()` alongside those handlers on your own server.

**Upgrading from 1.15.0.** There is no migration. A `SIGNAL` history entry now
lists the payload's keys (`Signal received: keys approved, approver`) instead of
the whole payload; the values are still merged into the state variables. Entries
written before the upgrade are left as they are.

**Upgrading to 1.15.** Migration `000009` adds a `priority` column to the
`workflow` and `workflow_archive` tables, and an index for claiming by priority
(on Postgres and SQLite it covers only claimable rows). Existing rows become normal priority. On a large
Postgres or MySQL table the index build can take a while, so run the upgrade in
a quiet window, and upgrade every node together. One behaviour changes: a child
workflow now takes its parent's executor group, not the group of the node that
ran the parent. With one group per node these were always the same.

**Upgrading to 1.14.** There is no migration. Two behaviours change: a signal
to a `FINISHED` or `FAILED` workflow now reopens it instead of answering `409`
(only `ERROR` still does; see "Signalling a workflow that has ended"); and a
manual state change answers `400` for a state the workflow type does not have.

**Upgrading to 1.13.** Migrations `000007` and `000008` run on start-up.
`000007` makes `external_id` unique: where two live workflows already share an
external id, every one but the oldest is renamed `<id>#dup-<workflow id>`
(nothing is deleted). On MySQL the column becomes `VARCHAR(512)` and the
comparison follows the table collation, so ids that differ only in case or
accents count as duplicates; the `ALTER` copies the table, so allow time on a
large install. Two behaviours change: a `NextExecutionOffset` the engine cannot
read now ends the workflow in `ERROR` instead of being guessed as minutes
(every form 1.12 scheduled correctly, such as `"5 mins"`, `"1 hour, 30
minutes"` or `"1h30m"`, still works); and `app.Run` now returns only after the
node has drained (see "Stopping a node").

**Upgrading to 1.11.** There is no migration. Three behaviours change: a state
that returns `(nil, err)` is now retried like any other error (it used to end the
workflow in `ERROR`); a manual state change on a running workflow answers `409`
instead of being silently overwritten; and a lost claim between nodes no longer
writes a `LOCK_FAILED` action.

## REST API

GopherFlow provides a REST API for programmatic interaction with workflows. A Postman collection is available in the `postman` directory to help you get started:

- **Collection File**: in the `postman/` directory
- **API Key Authentication**: All endpoints use an `X-API-Key` header for authentication, check users tab in the web ui for the api key. A key carries the role of its user: see [Users and roles](#users-and-roles)

### Available Endpoints:

1. **Get Workflow Definitions** - `GET /api/definitions`
2. **Create Workflow** - `POST /api/workflows` - add `"priority": "low"` for backlog work (see [Low-priority work](#low-priority-work))
3. **Get Workflow Details** - `GET /api/workflows/{id}`
4. **Get Workflow by External ID** - `GET /api/workflowByExternalId/{externalId}` - falls back to the archive, like the by-ID request
5. **Search Workflows** - `POST /api/workflows/search` - add `"archived": true` to search the archive, `"priority": "low"` or `"normal"` to filter by priority
6. **Create and Wait** - `POST /api/createAndWait` - Create a workflow and wait for it to reach specific states
7. **Update State and Wait** - `POST /api/workflows/{id}/stateAndWait` - Update a workflow's state and wait for it to reach specific states (`{id}` may be the numeric ID or the external ID)
8. **Get Executors** - `GET /api/executors` - The 20 most recently active nodes with their group, worker count, queue capacity, version and the busy workers and queue depth from their last heartbeat
9. **Restore Archived Workflow** - `POST /api/workflows/{id}/restore` - Move an archived workflow (and any archived parent) back to the live tables
10. **Signal Workflow** - `POST /api/workflows/{id}/signal` - Send a signal (`{"name": "approve", "payload": {"approved": "yes"}, "state": "Approved"}`) to a workflow; answers 202 with `{"signalId": ...}`. See [Signals](#signals)

To use the Postman collection:
1. Import the collection into Postman
2. Configure your environment variables (if needed)
3. Use the pre-configured requests to interact with your GopherFlow instance

### Health check

`GET /healthz` needs no session or API key. It returns `200 {"status":"ok","database":"ok"}`
when the server is up and the database answers a ping, and `503` otherwise.

Use it as a **readiness** probe, not a liveness probe. It reports on the
database, and a liveness probe that fails during a database outage makes
Kubernetes restart every GopherFlow pod, which cannot fix the database.

```yaml
readinessProbe:
  httpGet:
    path: /healthz
    port: 8080
```

Each app owns its routes, so your host can also register `GET /healthz`.
For example, to serve the app's health check at `/flow/healthz` on a host mux:

```go
mux.Handle("GET /flow/healthz", http.StripPrefix("/flow", app.Handler()))
```

`app.Handler()` is ready after `Setup`. It does not start the workflow engine.

### Performance

Measured on an 8-core Apple M3 (16 GB, macOS 26.6, Go 1.26) against SQLite in
WAL mode, pushing 20,000 three-state workflows through a single process with
32 executors and a batch size of 200:

| | |
| --- | --- |
| Workflows completed | 20,000 |
| State transitions | 140,000 |
| Wall time | 63.3 s |
| **Throughput** | **~19,000 workflows/min** (316/sec) |
| | **~2,200 state transitions/sec** |

Every state transition is a state function call plus a workflow row update plus
an action-history insert, so transitions/sec is the honest unit of work —
workflows/min just happens to be the number people ask for. Smaller batches run
faster per workflow (~37,000 workflows/min at 5,000 workflows) because the
tables are still small; the figure above is the sustained one.

Reproduce it yourself:

```
GFLOW_BENCH=1 GFLOW_BENCH_WORKFLOWS=20000 go test ./test/benchmark/ -run TestThroughput -v -timeout 20m
```

The harness is [`test/benchmark/throughput_test.go`](test/benchmark/throughput_test.go).
It is skipped unless `GFLOW_BENCH` is set, and it measures execution only — the
seed inserts happen before the clock starts.

Tune with `GFLOW_ENGINE_EXECUTOR_SIZE`, `GFLOW_ENGINE_BATCH_SIZE` and
`GFLOW_ENGINE_CHECK_DB_INTERVAL`. Postgres will take you further than SQLite on
concurrent writes; SQLite is the easy default, not the ceiling.

A caveat worth stating plainly: if you need far more throughput than this, you
probably do not want a workflow engine at all — you want hand-written code and
a queue. GopherFlow is for workflows whose rate is set by the APIs and humans
they wait on, where what you actually want is persistence, retry and a console
to see what happened.

### Low-priority work

To push a backlog through without slowing online work (a bulk re-run,
a migration, a few thousand catch-up jobs), create it as low priority:

```json
POST /api/workflows
{ "externalId": "rerun-42", "executorGroup": "default", "workflowType": "BillingWorkflow",
  "businessKey": "acct-42", "priority": "low" }
```

From Go, set `Priority: "low"` on `models.CreateWorkflowRequest` and call
`app.StartWorkflow`. The console's create form has a Priority choice too.
Priority is `"normal"` (the default) or `"low"`; anything else is a `400`.

Each node claims normal work first. Low-priority work gets only the queue space
left over, and may hold at most `GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT` of the
node's workers, counting both queued and running workflows:

| `GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT` | With 4 workers |
| --- | --- |
| `50` (default) | at most 2 low-priority workflows at a time; normal work always has the other 2, and all 4 when there is no backlog |
| `1` to `99` | the share, rounded down, but at least 1 |
| `0` | low-priority work is paused and stays where it is |
| `100` | no cap: low-priority work just goes after normal work |

So a backlog whose states are slow, or stuck waiting on a downstream system, can
never take more than its share of the workers. Priority is fixed for a
workflow's life: children inherit it, and a signal, retry or restore keeps it.
The Executors page lists due low-priority work on its own line ("N low-priority
workflows waiting"), so a backlog does not show as overdue. Search can filter by
priority, and low-priority rows carry a "Low" badge.

Know the limits. The cap is on concurrency, not rate: two low-priority workers
still call a downstream system as fast as their states finish. It is per node,
so `50` on three 4-worker nodes allows 6. And the backlog shares the node's CPU,
memory and database connections. A backlog heavy enough to strain those belongs
on its own nodes: run a second deployment with a different
`GFLOW_ENGINE_EXECUTOR_GROUP` (registering the same workflow types) and create
the backlog in that group.

## Building your own Workflow and running it

refer to the example application:  https://github.com/RealZimboGuy/gopherflow-examples

The package documentation (`go doc github.com/RealZimboGuy/gopherflow/pkg/gopherflow`,
or [pkg.go.dev](https://pkg.go.dev/github.com/RealZimboGuy/gopherflow/pkg/gopherflow))
starts with a "Which tool for which job" list and has compiled examples of the
common patterns: waiting for a signal, reopening a finished workflow, fan-out and
fan-in, and repairs. `go doc github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core`
lists the rules a state method must follow.

### Specific details

    go get github.com/RealZimboGuy/gopherflow@v1.15.3

a struct that extends the base 
```go
type GetIpWorkflow struct {
    core.BaseWorkflow
}
```
the workflow interface must be fully implemented

```go
type Workflow interface {
    StateTransitions() map[string][]string // map of state name -> list of next state names
    InitialState() string // where to start
    Description() string
    Setup(wf *domain.Workflow)
    GetWorkflowData() *domain.Workflow
    GetStateVariables() map[string]string
    GetAllStates() []models.WorkflowState 
    GetRetryConfig() models.RetryConfig
}

```
### Here is the example for the GetIpWorkflow

This lives in your own module — say `workflows/getip_workflow.go`. Workflows are
ordinary Go types in your code; GopherFlow never needs them to live anywhere
particular.

```go
package workflows

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// State names are yours to choose. They only need to agree between
// StateTransitions and GetAllStates.
var (
	StateStart     = "Start"
	StateGetIpData = "StateGetIpData"
	StateFinish    = "Finish"
)

const VAR_IP = "ip"

type GetIpWorkflow struct {
	core.BaseWorkflow
}

func (m *GetIpWorkflow) Setup(wf *domain.Workflow) {
	m.BaseWorkflow.Setup(wf)
}

func (m *GetIpWorkflow) GetWorkflowData() *domain.Workflow {
	return m.WorkflowState
}

func (m *GetIpWorkflow) GetStateVariables() map[string]string {
	return m.StateVariables
}

func (m *GetIpWorkflow) InitialState() string {
	return StateStart
}

func (m *GetIpWorkflow) Description() string {
	return "Fetches the public IP address and stores it in a state variable"
}

func (m *GetIpWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{
		MaxRetryCount:    10,
		RetryIntervalMin: time.Second * 10,
		RetryIntervalMax: time.Minute * 60,
	}
}

func (m *GetIpWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{
		StateStart:     {StateGetIpData},
		StateGetIpData: {StateFinish},
	}
}

func (m *GetIpWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{
		{Name: StateStart, StateType: models.StateStart},
		{Name: StateGetIpData, StateType: models.StateNormal},
		{Name: StateFinish, StateType: models.StateEnd},
	}
}

// Each state is a method named after the state, returning the next state.
func (m *GetIpWorkflow) Start(ctx context.Context) (*models.NextState, error) {
	// Use the InfoContext form: the engine puts worker and workflow ids into
	// the context and the logger writes them out with each line.
	slog.InfoContext(ctx, "Starting workflow")

	return &models.NextState{
		Name:      StateGetIpData,
		ActionLog: "using ifconfig.io to return the public IP address",
	}, nil
}

func (m *GetIpWorkflow) StateGetIpData(ctx context.Context) (*models.NextState, error) {
	resp, err := http.Get("http://ifconfig.io")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	ipBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	m.StateVariables[VAR_IP] = string(ipBytes)

	return &models.NextState{
		Name: StateFinish,
	}, nil
}
```

### Main function

Register each workflow type by name and start the engine. Replace
`example.com/myapp` with your own module path.

```go
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"

	"example.com/myapp/workflows"
)

func main() {
	// Cancel on Ctrl-C or SIGTERM so a deploy stops the node gracefully
	// (see "Stopping a node").
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Use your own logger setup, or this default one built on slog.
	gopherflow.SetupLogger(slog.LevelInfo)

	// Register every workflow type by name.
	workflowRegistry := map[string]func() core.Workflow{
		"GetIpWorkflow": func() core.Workflow {
			// Inject your own dependencies here.
			return &workflows.GetIpWorkflow{}
		},
	}

	app := gopherflow.Setup(workflowRegistry)

	if err := app.Run(ctx); err != nil {
		slog.Error("Engine exited with error", "error", err)
	}
}
```

### Starting a workflow from Go

`app.StartWorkflow` creates a workflow the same way `POST /api/workflows` does,
without going over HTTP, and wakes the engine so it runs straight away. It is
idempotent on the external id: calling it again with the same `ExternalID`
returns the existing workflow's id and creates nothing.

```go
id, err := app.StartWorkflow(ctx, models.CreateWorkflowRequest{
	ExternalID:    "order-1234",
	ExecutorGroup: "default",
	WorkflowType:  "GetIpWorkflow",
	BusinessKey:   "order-1234",
	StateVars:     map[string]string{"customer": "42"},
	// Optional: NextActivation (a time) or NextActivationOffset ("2 hours", "1 day").
	// Optional: Priority "low" for backlog work (see "Low-priority work").
})
var invalid *gopherflow.InvalidCreateError
if errors.As(err, &invalid) {
	// a missing field, an unknown workflow type, an unreadable offset or an unknown priority
}
```

Call it any time after `gopherflow.Setup`; the workflow runs once `app.Run` is
running.

### Reading a workflow from Go

`app.GetWorkflow(ctx, id)` and `app.GetWorkflowByExternalID(ctx, externalID)`
return what `GET /api/workflows/{id}` returns: status, current state, state
variables (as a map) and timestamps. An archived workflow is still found, with
`Archived` set; by external id, a live workflow wins over an archived one.

```go
wf, err := app.GetWorkflowByExternalID(ctx, "order-1234")
if errors.Is(err, gopherflow.ErrWorkflowNotFound) {
	// no such workflow
}
fmt.Println(wf.Status, wf.State, wf.StateVars["customer"])
```

### Managing workflows from Go

Everything the REST API does to a workflow is also a method on the `App`; both
run the same code, so the rules, the action log entries and the errors match.

| REST | Go |
|---|---|
| `POST /api/workflows` | `app.StartWorkflow(ctx, req)` |
| `GET /api/workflows/{id}`, `GET /api/workflowByExternalId/{id}` | `app.GetWorkflow(ctx, id)`, `app.GetWorkflowByExternalID(ctx, ext)` |
| `POST /api/workflows/{id}/state` | `app.ChangeState(ctx, id, req)`, `app.ChangeStateByExternalID(ctx, ext, req)` |
| `POST /api/workflows/{id}/statevars` | `app.SetStateVariables(ctx, id, vars)` |
| `POST /api/workflows/{id}/signal` | `app.Signal(ctx, id, req)`, `app.SignalByExternalID(ctx, ext, req)` |
| `POST /api/workflows/{id}/restore` | `app.Restore(ctx, id)` |
| `createAndWait`, `stateAndWait` | the call above, then `app.WaitForState(ctx, id, states, poll)` |
| `POST /api/workflows/search` | `app.SearchWorkflows(ctx, req)` |
| `GET /api/actions/byWorkflowId/{id}` | `app.GetActions(ctx, id)` |
| `GET /api/definitions`, `/api/definitions/{name}` | `app.ListDefinitions(ctx)`, `app.GetDefinition(ctx, name)` |
| `GET /api/executors` | `app.ListExecutors(ctx)` |

```go
// Move a workflow on by hand, only if it is still waiting for approval.
wf, err := app.ChangeState(ctx, id, models.ChangeStateRequest{
	State:      "Ship",
	FromStates: []string{"AwaitApproval"},
	StateVars:  map[string]string{"approvedBy": "ops"},
})
switch {
case errors.Is(err, gopherflow.ErrWorkflowRunning): // SCHEDULED or EXECUTING: try again
case errors.Is(err, gopherflow.ErrWorkflowBusy):    // changed while locking: try again
case errors.As(err, new(*gopherflow.InvalidRequestError)): // unknown state, FromStates mismatch
}

// Wait up to 30 seconds for it to finish.
wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
defer cancel()
wf, err = app.WaitForState(wctx, id, []string{"Done"}, time.Second)
```

A state change works on a workflow in any status except running, so it also
reopens a `FINISHED`, `FAILED` or `ERROR` workflow. The target state must be a
state of the workflow's type (the API answers 400 otherwise, which it did not
before 1.14). The action log names the user in the context
(`core.CtxKeyUsername`), or `system`.

### Signals

A signal hands a waiting workflow some data, and optionally a new state,
from outside: an approval, a webhook, a payment confirmation. Send one with
`POST /api/workflows/{id}/signal` (admin; `{id}` may be the numeric or the
external id) or from Go:

```go
// or app.SignalByExternalID(ctx, "order-1234", ...)
signalID, err := app.Signal(ctx, workflowID, models.SignalRequest{
	Name:    "approve",
	Payload: map[string]string{"approved": "yes", "approver": "dana"},
	State:   "", // optional: a state of the workflow to move to
})
```

At the start of the workflow's next run the engine:

- merges each pending signal's `payload` into the state variables, oldest
  first, so a later signal wins over an earlier one;
- sets the state variable `lastSignal` to the last signal's name;
- moves the workflow to the last non-empty `state` given;
- writes a `SIGNAL` entry per signal to the workflow's history, naming the
  payload's keys but not its values (those are in the state variables).

A waiting workflow is made due at once. A signal sent while the workflow is
running is not lost: it is delivered as soon as that run ends, even if the
run scheduled the next one hours away. So a state that waits for a signal can
use a long offset as a safety net:

```go
func (w *OrderWorkflow) AwaitApproval(ctx context.Context) (*models.NextState, error) {
	if w.StateVariables["approved"] == "yes" {
		return &models.NextState{Name: "Ship"}, nil
	}
	return &models.NextState{Name: "AwaitApproval", NextExecutionOffset: "1 day"}, nil
}
```

#### Signalling a workflow that has ended

A signal to a `FINISHED` or `FAILED` workflow reopens it: it runs again with a
fresh retry count. What happens next is up to the workflow's own states, which
suits a payment that succeeded and later gets a chargeback:

```go
// Paid is an end state; Reverse is reached only by a signal.
_, err := app.SignalByExternalID(ctx, "payment-42", models.SignalRequest{
	Name:    "reversal",
	State:   "Reverse",
	Payload: map[string]string{"reason": "chargeback"},
})
```

Without a `State`, the payload is merged and the workflow carries on from where
it stopped: a `FINISHED` one ends again in its end state, a `FAILED` one retries
the state that failed. A signal that arrives while the final run is still going
reopens the workflow as soon as that run ends. An `ERROR` workflow (a panic or
a bad transition) is not reopened; fix it with a manual state change. An
archived workflow must be restored first.

The API answers 400 for a signal without a name or with a state the workflow
does not have, 404 for an unknown workflow and 409 for one in `ERROR`. From Go
these are an `*gopherflow.InvalidSignalError`, `gopherflow.ErrWorkflowNotFound`
and `gopherflow.ErrWorkflowEnded`.

### Example: Spawning Children

In your parent workflow state transition:

```go
func (w *MyParentWorkflow) SpawnChildren(ctx context.Context) (*models.NextState, error) {
    // Create child workflow requests.
    // Signature: CreateChildWorkflowRequest(workflowType, businessKey, stateVars).
    // The child's initial state is taken from the child workflow's own InitialState();
    // the engine assigns an externalId automatically.
    childRequests := []models.ChildWorkflowRequest{
        gopherflow.CreateChildWorkflowRequest(
            "MyChildWorkflow",
            fmt.Sprintf("child-%d", w.WorkflowState.ID),
            map[string]string{"input": "value"},
        ),
    }

    return &models.NextState{
        Name:           "WaitForChildren",
        ChildWorkflows: childRequests,
    }, nil
}
```

A child is created in its parent's executor group and with its parent's
priority.

### Example: Waiting for Children

`WaitForChildren(onDone, onFailed, recheck)` on the embedded `core.BaseWorkflow`
does the fan-in for you. While any child is still running it keeps the parent
in its current state and runs it again after `recheck`. When every child has
ended it moves to `onFailed` if any child ended `FAILED` or `ERROR` (and
`onFailed` is not empty), otherwise to `onDone`.

```go
func (w *MyParentWorkflow) WaitForChildren(ctx context.Context) (*models.NextState, error) {
    return w.BaseWorkflow.WaitForChildren("Finish", "HandleFailure", "10 minutes"), nil
}
```

The waiting state must list itself, `onDone` and `onFailed` in
`StateTransitions` (for example `"WaitForChildren": {"WaitForChildren", "Finish", "HandleFailure"}`).

The engine wakes the parent as soon as a child ends (`FINISHED`, `FAILED` or
`ERROR`), including a child that ends while the parent is still running, so
`recheck` is only a safety net and children do not need a state that sets
`WakeParent`. `ChildrenStatus()` returns the counts (total, active, finished,
failed and the failed ids) if you want to decide for yourself.
