# Explorers

Explorers are external-source adapters. They discover a complete authoritative snapshot and use the shared runner to reconcile it into one Cartographer namespace.

The runner-compatible interface is:

```go
type Explorer interface {
    SourceID() string
    Namespace() string
    Discover(context.Context) ([]*proto.Note, error)
}
```

`Discover` must return the complete desired snapshot, honor cancellation, use stable IDs, and return source failures as errors. It must not call Cartographer Add or Delete directly.

The runner validates ownership annotations, applies additions and updates, and removes stale notes owned by the same source. A failed discovery or validation must not be represented as an empty successful snapshot.

Existing examples are in `explorer/basic` and `explorer/k8s`. See [the contributor explorer guide](../contribute/explorers.md) for implementation details.

## Authenticate explorer reads and writes

Both built-in explorers accept the same service credential and TLS options as the Cartographer CLI. Create a service principal, issue its credential, and grant writer access to the namespace it reconciles (which includes reading its current snapshot). See [authentication and access](../operate/authentication-and-access.md).

Supply the credential in the explorer's `CARTOGRAPHER_SERVICE_TOKEN` environment variable. For a TLS-enabled gRPC listener:

```bash
# Provide CARTOGRAPHER_SERVICE_TOKEN from your secret manager.
./basic_explorer --address cartographer.example.com --port 8080 --tls \
  --namespace default --url https://restcountries.com/v3.1/name/deutschland
./k8s_explorer --address cartographer.example.com --port 8080 --tls \
  --namespace default
```

A nonempty `--token` flag overrides the environment value. `--tls-server-name` sets the certificate verification name, and `--tls-insecure-skip-verify` is reserved for local development. Without a service credential, discovery still runs but reconciliation cannot mutate a server with default auth settings; private snapshot reads also require authorization. `task test-basic-explorer` also reads `CARTOGRAPHER_SERVICE_TOKEN` from its environment.
