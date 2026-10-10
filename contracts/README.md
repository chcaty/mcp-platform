# Service contracts

This directory contains the language-neutral contracts between independently deployable services.

```text
openapi/     Console → Manager management HTTP API (YAML)
jsonschema/  Portable JSON documents and wire envelopes (JSON)
```

The platform has two roles: a single-node **Manager** (control plane plus its
in-process execution plane) and a horizontally scalable, stateless **Gateway**
(MCP data plane). Boundaries and their authoritative formats:

| Boundary | Format |
| --- | --- |
| Console → Manager | OpenAPI 3.1 (`openapi/manager/v1/openapi.yaml`) |
| Client / Console / Manager → Gateway | MCP Streamable HTTP |
| Gateway → Manager route snapshots | HTTP polling + JSON Schema (`jsonschema/gateway-snapshot/v1`) |
| User repository `mcp.yaml` | YAML + JSON Schema (`jsonschema/mcp-manifest/v1`) |
| Manager tool-publication state | JSON + JSON Schema (`jsonschema/tool-publication/v1`) |

There is no service-to-service RPC: the Manager owns execution in-process and
the Gateway consumes route snapshots over HTTP, so this directory carries no
protobuf definitions or generated gRPC bindings.

Rules:

- Contract paths include a major version. Breaking changes require a new versioned directory.
- OpenAPI is the only source of truth for the Manager HTTP API and generated Console clients.
- OpenAPI definitions use YAML for readable, domain-split HTTP API specifications.
- JSON Schema definitions use JSON so validators and implementations in any language can load them directly.
- JSON Schema is the only portable definition of user-authored manifests and control-plane documents. YAML may be their authoring representation.
- Generated clients are replaceable build artifacts; they must not import service implementation source.
- JSON persistence documents and Go structs are internal implementation details, not service contracts.
  The Gateway snapshot envelope's language-neutral JSON Schema is authoritative;
  `packages/go-contracts` is its Go representation, constructor, and runtime guard.

The formats intentionally differ by contract type; converting JSON Schema to
YAML would add a parser dependency without changing its semantics. Directory,
versioning, and validation conventions are shared instead.

Run the OpenAPI linter and every JSON Schema guard with:

```sh
npm run contracts:check
```

The same command regenerates the Console's Manager API types into a temporary
directory and fails when the committed generated file has drifted from OpenAPI.
