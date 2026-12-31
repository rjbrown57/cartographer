# Shared knowledge base

Use this path when Cartographer serves multiple people or automation clients. A shared deployment should configure persistent storage, TLS or a trusted ingress, administrator access, and namespace-level reader and writer grants.

## Recommended setup order

1. Deploy Cartographer with persistent storage.
2. Configure the bootstrap administrator token and TLS at the ingress or gRPC listener.
3. Open the web UI and create the first administrator on the bootstrap screen.
4. Create users and assign namespace reader or writer grants.
5. Create service principals for automation and issue credentials only to the clients that need them.
6. Establish regular database exports and test restores.

Start with [authentication and access](../operate/authentication-and-access.md), then choose [Docker Compose or Kubernetes deployment](../operate/deployment.md).

## Shared-data principles

- Notes are isolated by namespace.
- Reads require matching reader or writer grants by default; writers can also mutate. Grant the built-in Anonymous owner reader access to intentionally publish specific namespaces. The global public-read opt-out bypasses namespace visibility completely.
- Personal API keys inherit the user's current permissions.
- Service credentials are shown once and are stored as hashes.
- Backups include database records and templates, but not configuration files, environment variables, or browser sessions.
