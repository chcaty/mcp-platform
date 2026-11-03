# MCP Conformance Go port

This project-maintained Go implementation ports the required **server-role** scenarios from the [official MCP Conformance repository](https://github.com/modelcontextprotocol/conformance), pinned to commit `c37eec888e1c6ff140af79987a40008548b7cc5f`. It is not an official release or certification.

The repository's protocol acceptance entry point is the pinned official `@modelcontextprotocol/conformance` runner (0.2.0-alpha.12), invoked from the repository root:

```sh
npm run test:mcp
```

This checks selected protocol scenarios against a disposable Gateway fixture. It does not target hosted business services, and passing that selection does not establish every official scenario or a certification. The script owns the selected scenarios and fixture lifecycle; use its report to identify the scope actually exercised.

Manager uses this Go package for read-only capability inventory (`tools-list`, `resources-list`, and `prompts-list`). Its `/conformance` report is a platform diagnostic, not the official runner or a full conformance result. The wider Go ports and CLIs below remain available for targeted testing; fixture scenarios can invoke tools and mutate state. Platform acceptance uses the upstream runner; it does not require recreating its complete execution system in Go.

The pinned registry contains 65 server-role, 48 client-role, and 3 authorization-server-role scenario names. All 116 have Go entry points. Coverage tests compare names against an independently exported upstream registry; the client dispatcher uses its actual typed runner registry and checks upstream version tags. This is scenario coverage, not a claim of result parity with every upstream check branch.

The frozen server catalogs have Go implementations for 2025-11-25 (30/30) and 2026-07-28 (37/37). The 2026 runner uses stateless requests with per-request `_meta`, `Mcp-Method`, `Mcp-Name`, and `MCP-Protocol-Version`; the 2025 runner preserves the stateful initialize path. Raw HTTP/SSE probes cover transport, caching, request validation, subscriptions, and SEP-2322 input-required results. Dedicated Go tests cover each scenario family. Parity against the upstream reference fixture and CLI remains to be established.

For targeted Go-port diagnostics, run against a dedicated fixture server:

```sh
go run ./cmd/mcp-conformance-go -url http://127.0.0.1:3000/mcp -fixtures
```

`-fixtures` enables scenarios that call named diagnostic tools or prompts, request client-side interaction, or mutate server state. Without it, the CLI runs inventory and safe raw-wire probes, so its output is **not a full server conformance run** even though `coverage.complete` reports that every required server scenario has a Go implementation. Use `-protocol-version 2025-11-25` for the previous revision. The 2025-03-26 compatibility path has no frozen catalog in the pinned reference.

The frozen **client-role** catalogs have Go scenario implementations for 2025-11-25 (18/18) and 2026-07-28 (32/32). The 2026 unscored catalog also has Go implementations for all 13 server and 7 client scenarios. `mcp-conformance-client-go` starts Go fixture servers, appends the fixture URL to the client executable, sets the official scenario and protocol-version environment variables, and inspects recorded requests. Use `-requirements 2026-07-28 -extensions` to include the unscored client scenarios in a batch. The reference TypeScript client has passed selected Go fixtures for OAuth metadata discovery, both client-credential methods, WIF, DPoP, DPoP nonce, and enterprise authorization. Full result parity with the pinned official runner remains to be established; the catalog counts describe implemented scenarios, not official certification.

The pinned registry also contains two stateful server scenarios (`server-session-lifecycle` and `server-sse-polling`), three SEP-2640 Skills server scenarios, four Skills client scenarios, two 2025-03-26-only OAuth backcompat scenarios, and three authorization-server-role scenarios outside the frozen requirement catalogs. These have Go entry points. Run the stateful server probes with `-protocol-version 2025-11-25 -fixtures` and Skills server probes with `-extensions`. The client CLI includes all four Skills client scenarios in its `-requirements 2026-07-28 -extensions` batch, or one can be selected with `-scenario sep-2640-client-verify-digest` (the other names are `no-prefetch`, `verify-size`, and `verify-frontmatter`). The backcompat scenarios run with `-protocol-version 2025-03-26` and were exercised against the pinned official TypeScript reference client. Skills frontmatter is parsed by a Go YAML parser. The authorization-server role has its own CLI:

```sh
go run ./cmd/mcp-conformance-auth-server-go -url https://issuer.example -client-id registered-client -port 3001
```

Register `http://127.0.0.1:3001/callback` for that client before running interactive authorization-code or DPoP checks. `-scenario metadata` needs no client registration. The auth-server CLI prints the login URL to stderr and emits JSON checks to stdout; access tokens are never included in its output. The DPoP check supports ES256/384/512, RS256/384/512, PS256/384/512, and EdDSA proofs, including a nonce retry. These are targeted probes against an authorization server; they do not count toward the MCP server/client requirement tiers.

The Go port targets the official conformance registry at the pinned commit. Scenario presence and local fixtures do not establish identical grading on every failure path; compare the Go and upstream runners against the same target before treating results as interchangeable.

The 2026-10-10 review corrected SSE framing, raw response matching, legacy negotiation, unsupported-scenario dispatch, CIMD registration expectations and pre-registration context. OAuth fixtures share the pinned official stateless validation boundary; 20 independently exported upstream samples compare routing, HTTP status, errors and discovery responses. The [historical review and parity gaps](../../docs/changes/mcp-sdk-review-2026-10-10.md) preserve that review's reference-client failures and skips; those historical counts do not describe the current selected official-runner acceptance report.
