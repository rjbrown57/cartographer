# Architecture

Cartographer is a single binary composed of:

- Cobra commands in `cmd/` for serving, clients, MCP, and test helpers.
- Gin HTTP routes and embedded assets in `pkg/types/ui/` and `web/`.
- The gRPC server, note operations, caching, search, and archive handling in `pkg/types/server/`.
- Backend interfaces in `pkg/types/backend/` and the BoltDB implementation in `pkg/backends/boltdb/`.
- Protobuf contracts in `proto/cartographer/v1/`.
- External-source adapters under `explorer/`.

The normal write path should be traced through both the HTTP handler and the gRPC/server operation when a change affects every note writer. Persistence changes must preserve the backend interface and BoltDB behavior.

## Request flow

![Request flow from HTTP clients, CLI and MCP tools, and explorers through the Cartographer service to the in-memory read model and BoltDB](assets/request-flow.svg)

The shaded boundary represents the Cartographer server process. Solid arrows trace note requests and storage operations; dotted and dashed arrows show the access-management path and shared authorization state.

- **HTTP:** Gin validates requests, checks reader/writer grants for browser sessions or personal keys (service keys and explicit Anonymous reader grants can also authorize reads), and translates note and template requests into protobuf RPCs over a private in-memory gRPC transport. The internal service identity never traverses the public listener. CLI access-management commands also use the HTTP API.
- **CLI, MCP and explorers:** Note operations call the public gRPC listener through the shared Go client. Explorers discover a source snapshot, compare it with the current notes, and submit additions and deletions. With authentication enabled, unary and streaming interceptors enforce readable namespaces for Get and StreamGet (including anonymous-public grants), and require service writer grants on Add and Delete. Ping remains public.
- **Service and backend:** Add and Delete persist through the backend interface to BoltDB. Only durably acknowledged changes update the namespace cache and Bleve search index. Get and StreamGet use the in-memory read model rather than querying BoltDB on every request. The read model is rebuilt from persisted data at startup.
- **Access and archives:** HTTP and gRPC share one access-state store persisted in the `http_access` bucket. Account and grant changes go directly through HTTP access handlers. Export and import are separate protected HTTP operations that use the server's archive/backend path; restores rebuild the read model.

The diagram is versioned as [Graphviz source](assets/request-flow.dot) and rendered to SVG so it displays in both MkDocs and GitHub without JavaScript. To regenerate it from the repository root:

```bash
dot -Tsvg docs/contribute/assets/request-flow.dot -o docs/contribute/assets/request-flow.svg
```
