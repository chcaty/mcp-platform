# Contracts golden fixtures

These fixtures were produced by the **TypeScript** implementation, so they pin the
real wire shape the Console and the Node.js Manager emitted. They are now
**frozen goldens**: the TypeScript implementation (and the `export-schema-ddl.ts`
script that generated `schema-ddl.json`) was removed when the platform became
Go-only, so there is nothing left to regenerate them from. Do not hand-edit them:
they are the historical record that existing deployments' databases and stored
documents were created with, and the Go tests assert against exactly these bytes.

## `gateway-snapshot.json`

A `GatewaySnapshot` (`apiVersion` / `kind` / `revision` / `document` /
`checksumSha256`) generated with
`createGatewaySnapshot()` from the removed `packages/contracts/src/gateway-control.ts`.
The document is deliberately fully populated — grants, a claim mapping with a
department block, two servers (one with pods, headers, downstream
authentication, a capability revision and an autoscaling target), and a tool
publication whose binding carries a nested tool descriptor.

Its `checksumSha256` is
`56310be5c4e86ac4ec6b3f43817c2e3f4cd2a470f2f10c28e1517df34388336a`, and
`parseGatewaySnapshot()` accepts the file — both were verified when the fixture
was created.

`checksum_test.go` asserts that Go's `RoutesChecksum` reproduces that value. See
the comment on `TestGoldenSnapshotChecksumMatchesTypeScript` for the current state
of that assertion.

## `schema-ddl.json`

The platform DDL as the Node.js implementation issued it, captured through a
recording database double. Both `packages/go-contracts` and `apps/manager-go`
assert their own schema against it, so a table or index that drifts between the
Go implementation and the shape existing databases already have fails the build.
