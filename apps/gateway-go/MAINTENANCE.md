# Gateway maintenance and convergence

## Capability discovery

Tools, resources and prompts consume `nextCursor` until completion, including an
empty page with a cursor. Each collection is bounded to 100 pages, 10,000 received
items, 8 MiB of result JSON and 10 seconds in total. Duplicate names (or resource
URIs) retain the first descriptor. A cursor cycle or later-page failure rejects
the collection instead of publishing a partial catalog. An unsupported first
request for an unadvertised capability remains tolerated.

## Tasks and retention

Tasks V2 clients may subscribe with `subscriptions/listen` and
`notifications.taskIds`. The Gateway checks every task using the same signed ID,
owner, endpoint and ACL path as `tasks/get` before acknowledging the stream. It
then polls the owning MCP replica and sends a complete `notifications/tasks`
snapshot when the state changes. A stream has at most eight task IDs, a Gateway
process has at most 64 task streams, and downstream polling respects a minimum
two-second interval and longer `pollIntervalMs` hints. Idle streams receive SSE
keepalives. They close after two minutes, on shutdown, or when a new policy
generation replaces the pinned one. Clients use `tasks/get` after reconnecting
to recover changes missed while disconnected. Mixed filters acknowledge only
task IDs; other notification types need a separate listen stream.

Tasks V1 `tasks/list` reads a downstream Session shared by platform identities.
Only a previously registered, unexpired task belonging to the same user,
source, replica and publication scope can be returned. Listing never establishes
ownership or extends expiry, and an empty filtered page retains its continuation
cursor. Publication records use a private scope namespace: existing signed tokens
remain valid, but legacy publication rows without scope proof cannot be reissued
through listing. This enforces the protocol's
[task isolation requirement](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks#task-isolation-and-access-control).

Successfully created downstream tasks retain an independent five-second ownership
write budget, so a disconnected caller can recover its task later. A failed write
is logged without failing the completed downstream operation. Other resource
ownership lookups and resource-link writes follow the HTTP request cancellation,
with their existing two- and five-second upper bounds.

Admission task counts refresh independently of route revisions every two seconds
with 20% jitter. Local task writes request a coalesced refresh with a 100 ms
minimum debounce. Count failures preserve the previous values. Per-refresh work
has a three-second deadline. These counts are eventually consistent observations,
not a global hard task quota; concurrent Gateways may still admit against the
same observed capacity.

A call hands admission's temporary reservation to a replica only when a replica
reservation actually exists. Single-URL calls and calls with spreading disabled
hold the admission slot until completion. Releasing a replica also wakes queued
callers; it does not wait for the next task-count refresh. A closed controller or
canceled caller cannot obtain a new reservation, including when admission mode
is off. Shutdown rejects queued callers rather than randomly granting them as
their channels close.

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

Memory and PostgreSQL resource ownership refreshes both extend existing expiry;
a shorter refresh cannot shorten it. TTL validation happens before duration
conversion, and batch deduplication compares effective TTLs after defaults and
limits are applied. Task results cross the same JSON boundary in both stores:
invalid JSON values return errors, and accepted writes and reads own detached
results. Memory result encoding and copying run outside the store lock.

## Routing and control diagnostics

`GATEWAY_RECONNECT_INTERVAL_MS` drives independent reconciliation (default
15 seconds). Unchanged healthy routes skip discovery; disconnected routes and
failed replicas retry without needing another control revision. Up to four
routes reconcile concurrently, each with the connection timeout plus 30 seconds
for capability discovery. The registry serializes only same-route mutations;
shutdown still gates all route mutation.

Route fan-out uses [errgroup](https://pkg.go.dev/golang.org/x/sync/errgroup) with
an explicit concurrency limit. Snapshot application waits on a cancellable
[semaphore](https://pkg.go.dev/golang.org/x/sync/semaphore); independent reconnect
skips a busy application instead of competing for its publication order. The
module's existing `golang.org/x/sync` version remains unchanged.

The authenticated `/internal/control-status` endpoint retains `revision` for
compatibility and adds `desiredRevision`, `appliedRevision`, `applying`,
`lastSuccessfulContact`, per-route status/error, task-load age/error, and task
cleanup backlog/error. Loading an on-disk LKG is not a successful Manager contact.
The metrics endpoint adds `mcp_gateway_task_load_stale` and, after a successful
refresh, `mcp_gateway_task_load_age_seconds`.

The first readiness success requires a completed snapshot reconciliation. Applied
means every desired route has the requested configuration and the policy document
was installed. A timeout that retains an old configuration cannot be acknowledged;
an applied but unavailable route can. This does not assert that every downstream
is connected or every Gateway replica has applied the revision. SSE waits at most
10 seconds for headers and 45 seconds between received lines; a stale stream is
canceled and uses existing polling
fallback/retry. Time spent applying a snapshot does not consume the idle budget.

### Coherent request generations

Snapshot preparation forks the routing topology and reuses unchanged downstream
sessions through reference-counted ownership. It deep-copies the incoming policy
and prepares its authenticator before atomically publishing one routing/policy
generation. Every MCP and download request captures its generation before body
parsing or authentication, including publications, grants, task routing, admission
probes and pod-release callbacks. A blocked old request can finish against the
old policy/routes while new requests immediately use the new generation. Global
admission reservations and task-load observations remain shared across overlapping
generations, and shared downstream connections are counted once.

Fatal preparation errors, cancellation and shutdown rejection leave the active
generation intact; candidate-only sessions receive bounded independent cleanup.
An unreachable downstream is instead a valid *unavailable route* in a successfully
published policy. It must not block an unrelated ACL revocation or fall back to
an old destination or credentials. Independent reconnect publishes new connection
health under exactly the existing policy identity. Departed-task/orphan side
effects run only after publication. This is per-Gateway request coherence, not a
distributed transaction across Gateways or downstream services.

Retired generations release their sessions after their last request finishes;
unchanged sessions survive while any generation still owns them. Cleanup has a
10-second generation budget (session DELETE at most five seconds), and shutdown
cancels cleanup at its deadline. Remote session deletion is best-effort when a
peer is unavailable; local ownership and HTTP exchanges are still retired.

Each registry view closes mutation admission before canceling its route probes.
The caller's deadline bounds waiting; local ownership release continues once and
can be joined by another close call. Closing an old view does not cancel a shared
connection still owned by another generation. A failed Session reinitialization
can be retried by the next call instead of sending permanently sessionless
requests. Ordinary 503 responses and broken connections never replay a tool call;
task lifecycle operations are not replayed into a new Session.

### Optional authorization age bound

`GATEWAY_AUTHORIZATION_MAX_STALE_MS=0` is the default and preserves indefinite
last-known-good serving, including existing anonymous/debug/simulated identities.
A positive duration explicitly opts into returning 503 for new MCP/download
requests and readiness once the applied policy lacks recent Manager confirmation.
Already admitted requests may finish against their captured generation. Negative,
malformed and overflowing values fail startup rather than disabling the bound.

Confirmation requires the exact applied revision and original validated wire
checksum, distinct from the Gateway's normalized document checksum. The Manager
supplies these in snapshot responses, SSE ping data, and the additive
`X-MCP-Snapshot-Revision` / `X-MCP-Snapshot-Checksum-SHA256` response headers.
An empty ping, unqualified 304, missing/lower Manager revision or same revision
with different content cannot renew the policy. A newer desired revision whose
application failed also prevents old-policy renewal. A fresh new generation does
not authorize a stale request pinned to another policy identity.

Restoring an LKG never resets authorization age: until a live matching confirmation
arrives, an opted-in replica fails readiness and new requests. The file retains
original source-checksum metadata. Older files without that metadata first fetch
a complete snapshot with `since=0`; only a validated same-revision, same-document
response can establish source proof. The default-zero mode remains available
while offline. Legacy Managers with empty pings/unqualified 304s provide no periodic
proof: full matching snapshots can establish freshness, but quiet streams cannot
renew it. Upgrade both sides before enabling a continuous age bound.

Manager SSE pings normally arrive every 30 seconds. Choose an age bound above the
heartbeat interval plus delivery, scheduling and apply budget (for example at
least 60 seconds for ordinary deployments). Shorter values intentionally risk
503s on a healthy quiet stream; there is no hidden minimum override. Polling
fallback uses its configured interval. Control status adds `authorizationStale`,
`authorizationMaxStaleMs` and `appliedPolicyConfirmedAt` so proof age is separate
from mere control contact.

## Startup and shutdown

`NewWithContext` binds initialization to its caller. Audit and task database
connections use `MCP_CONNECT_TIMEOUT_MS` (five seconds when unset in a direct
constructor). An optional audit probe timeout retains the JSONL fallback;
caller cancellation aborts startup. Required task storage still fails startup.
Signals are registered before initialization, and a failed listener or LKG
startup releases already opened resources. A Node permits one startup attempt.

The HTTP listener serves liveness while synchronous LKG route preparation is
still connecting to downstream services. Readiness requires a completed policy;
maintenance and orphan cleanup begin after LKG preparation. A close request can
cancel pending startup rather than wait for its remote connection timeout. The
control client's completion includes synchronous LKG application as well as its
subscription loop, so dependencies remain owned until both have stopped.

Background workers stop on cancellation while HTTP requests retain their grace
period. [http.Server.Shutdown](https://pkg.go.dev/net/http#Server.Shutdown) does
not itself cancel active connections on timeout, so the deadline also closes the
server and cancels request contexts. Control subscription shutdown respects the
same deadline. Retired route generations wait for their final request reference;
shared stores and audit sinks remain owned until this drain completes. A timed-out
`Close` may be retried with a fresh context; completed cleanup is idempotent.

Final dependency cleanup uses `sync.Once` and a completion channel. The registry
releases its ownership before the resource store, task store and audit writer
close, each exactly once. Dependency close methods without context continue in
the owned cleanup goroutine if the caller stops waiting. A later `Close` joins
that same cleanup and returns its retained errors.

The audit writer owns a successfully transferred PostgreSQL pool. Closing it
waits for accepted writes, releases both sinks, and rejects subsequent events.
An initialization failure leaves pool ownership with the composition root,
which closes it before returning the error.

## Internal HTTP and downloads

Snapshot streaming, snapshot polling, learned-resource synchronization and signed
downloads share one same-origin redirect policy. Redirects may change a path,
but cannot change the scheme, host or port, inject URL user information, or
exceed ten requests. Credentials for an internal service are not replayed to
another origin. Invalid database configuration errors omit the original DSN.

Signed download targets preserve escaped paths and queries. Gateway URL user
information, query parameters and fragments are not included in the generated
capability URL. The fetch uses the standard library's
[httputil.ReverseProxy](https://pkg.go.dev/net/http/httputil#ReverseProxy) for
response forwarding, hop-by-hop header removal, trailers and streaming errors.
Only configured downstream credentials and explicit download/conditional
request headers are forwarded; the caller's Authorization and Cookie are not.
Waiting for upstream headers, including redirects, has a 30-second bound;
streaming remains tied to the caller's context rather than a total file timeout.

Download-link rewriting copies only changed JSON branches. With 1,000 ordinary
records and no download links, `BenchmarkExternalizeLinksUnchanged` measured
689,143 B / 4,007 allocations before and 0 B / 0 allocations after on local WSL
linux/amd64 (Go 1.26). The measured walk was about 635 microseconds before and
146 microseconds after; these are function microbenchmarks, not full Gateway
throughput measurements. Reproduce with:

```sh
go test ./internal/download -run '^$' -bench BenchmarkExternalizeLinksUnchanged -benchmem -benchtime=200ms
```

## Verification

Run `go test ./...`, `go test -race ./...`, `go vet ./...` and
`go build ./cmd/gateway` in this module. The optional real PostgreSQL test uses only
`GATEWAY_TEST_POSTGRES_DSN`; point it at a disposable database. It creates and drops
a unique test schema and covers actual bulk SQL, transient initialization failure,
concurrent upserts, expiry deletion, and cross-instance read-after-write.
