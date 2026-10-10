# Gateway maintenance and convergence

## Capability discovery

Tools, resources and prompts consume `nextCursor` until completion, including an
empty page with a cursor. Each collection is bounded to 100 pages, 10,000 received
items, 8 MiB of result JSON and 10 seconds in total. Duplicate names (or resource
URIs) retain the first descriptor. A cursor cycle or later-page failure rejects
the collection instead of publishing a partial catalog. An unsupported first
request for an unadvertised capability remains tolerated.

## Tasks and retention

Admission task counts refresh independently of route revisions every two seconds
with 20% jitter. Local task writes request a coalesced refresh with a 100 ms
minimum debounce. Count failures preserve the previous values. Per-refresh work
has a three-second deadline. These counts are eventually consistent observations,
not a global hard task quota; concurrent Gateways may still admit against the
same observed capacity.

Task retention runs at startup and every 30 seconds with jitter. Each database
statement deletes at most 500 expired rows with `FOR UPDATE SKIP LOCKED`, and one
maintenance iteration has at most eight batches and a three-second budget. A full
batch budget schedules the next bounded pass within about one second. Reads
continue filtering expired rows regardless of cleanup progress. Memory retention
also limits deleted rows and checks cancellation during its scan.

Learned-resource ownership writes remain synchronous, in deduplicated multi-row
upsert batches, so another Gateway can read ownership after a successful write.
Transient schema initialization errors are retried after a one-second backoff.
Learned-resource pruning has its own cancellable worker and does not run in the
tool-response write path. It uses the same bounded SQL batch strategy, normally
once per minute with positive jitter, and accelerates while a backlog remains.
Both maintenance workers stop before their stores close. An expiry backlog is
logged when first detected; failures are logged without extending read validity.

## Routing and control diagnostics

`GATEWAY_RECONNECT_INTERVAL_MS` drives independent reconciliation (default
15 seconds). Unchanged healthy routes skip discovery; disconnected routes and
failed replicas retry without needing another control revision. Up to four
routes reconcile concurrently, each with the connection timeout plus 30 seconds
for capability discovery. The registry serializes only same-route mutations;
shutdown still gates all route mutation.

The authenticated `/internal/control-status` endpoint retains `revision` for
compatibility and adds `desiredRevision`, `appliedRevision`, `applying`,
`lastSuccessfulContact`, per-route status/error, task-load age/error, and task
cleanup backlog/error. Loading an on-disk LKG is not a successful Manager contact.
The metrics endpoint adds `mcp_gateway_task_load_stale` and, after a successful
refresh, `mcp_gateway_task_load_age_seconds`.

The first readiness success requires a completed snapshot reconciliation. Applied
means its route changes were attempted and its policy document was installed; it
does not assert that every downstream is connected or every Gateway replica has
applied the revision. SSE waits at most 10 seconds for headers and 45 seconds
between received lines; a stale stream is canceled and uses existing polling
fallback/retry. Time spent applying a snapshot does not consume the idle budget.

### Remaining consistency boundary

Registry reconciliation remains in-place. Existing requests may observe routes
from different reconciliation moments, and publication/ACL state is not an atomic
transaction with all downstream connections. The new document and authenticator
are published together after reconciliation, but this does not provide global
snapshot atomicity or rollback of partially reconciled routes after cancellation.
A full immutable routing generation design and the maximum permitted age of LKG
authorization are separate policy/architecture work. This change does not alter
anonymous access, simulated identity, authentication modes, or LKG serving policy.

## Verification

Run `go test ./...`, `go test -race ./...`, `go vet ./...` and
`go build ./cmd/gateway` in this module. The optional real PostgreSQL test uses only
`GATEWAY_TEST_POSTGRES_DSN`; point it at a disposable database. It creates and drops
a unique test schema and covers actual bulk SQL, transient initialization failure,
concurrent upserts, expiry deletion, and cross-instance read-after-write.
