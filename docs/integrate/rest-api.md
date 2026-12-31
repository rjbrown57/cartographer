# REST API

Cartographer exposes its HTTP API under `/v1/`. A running instance serves interactive Swagger UI at `/docs/` and the generated document at `/docs/doc.json`.

Common operations include `GET /v1/get` for queries, `POST /v1/notes` for live notes, `GET /v1/get/namespaces` for namespaces, the admin template endpoints, and the admin export/import endpoints.

Namespace reads require a browser session or bearer key (personal or service) with a matching reader or writer grant, unless the namespace was published via an Anonymous reader grant. Namespace listings are filtered to the caller’s access. HTTP mutations retain the existing user/namespace authorization checks. Use the generated Swagger reference for request and response schemas. See [authentication and access](../operate/authentication-and-access.md) for session and bearer-key behavior.
