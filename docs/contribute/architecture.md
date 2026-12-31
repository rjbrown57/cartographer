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

## Authentication providers

![Authentication flow from HTTP and gRPC through the shared credential provider chain, local principal resolver and namespace authorization](assets/authentication-flow.svg)

`pkg/types/authn/` defines three transport-independent contracts:

- **Provider** verifies a credential and returns a verified `Identity` bound to a stable internal user or service ID. It cannot supply an administrator role or namespace grants.
- **PrincipalResolver** resolves the current local account/service and its administrator role into a `Principal`. It rejects inactive or missing identities.
- **Authenticator** exposes the composed verification and principal resolution operation to both transports. The shared `Chain` only tries another provider when the first explicitly reports that it does not handle the credential. Invalid, expired, revoked or unverifiable credentials and provider errors fail closed.

`pkg/types/ui/local_authenticator.go` implements the local credential provider and principal resolver over the existing access store. `newAuthenticator` is the composition point: the server constructs the chain once and the HTTP router reuses it from the gRPC authorizer. Neither the provider nor the resolver depends on Gin or gRPC. Request handlers still decide which authenticated principal types may perform operations; for example, personal bearer keys cannot mutate gRPC data and service keys cannot mutate HTTP data.

The initial bootstrap token and private in-memory gRPC transport identity remain separate server-controlled flows, not public identity providers. Anonymous access remains a namespace authorization policy and cannot be returned by a public provider. Public-read and gRPC authentication opt-outs retain their existing meanings.

To add an identity source, implement `authn.Provider` and register it at the composition point. For an external identity, establish a trusted binding to an internal Cartographer account (for example, an OIDC issuer/subject pair), never an email or unverified claim. The existing local resolver determines the current role; namespace authorization, revocation of local accounts/grants, and data handling remain unchanged. Provider-specific login redirects, credential verification, and identity bindings would be implemented by that feature; no external provider is enabled by this refactor.

The diagram is maintained as [Graphviz source](assets/authentication-flow.dot); regenerate it with:

```bash
dot -Tsvg docs/contribute/assets/authentication-flow.dot -o docs/contribute/assets/authentication-flow.svg
```
