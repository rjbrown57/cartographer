# Configuration

Cartographer reads YAML configuration from the supplied configuration path. The example configuration in `example/` is a useful starting point for local development, or teams with a small fixed set of URLs to share.

For the complete field shape, see the [configuration reference](../reference/configuration.md). Keep secrets out of committed configuration when possible; use environment variables or a secret manager supplied by the deployment platform.

## Bootstrap administrator

Set the web bootstrap token in YAML or with `CARTOGRAPHER_ADMIN_TOKEN`. On first use, enter the token in **Settings → Accounts** to create the first administrator. The bootstrap token stops authenticating after the first administrator is created.

## gRPC TLS

The gRPC listener accepts certificate and key paths under the server TLS configuration. Clients can use `--tls`; `--tls-insecure-skip-verify` is intended only for local development with self-signed certificates. The HTTP UI uses a private in-process gRPC connection and does not require TLS client configuration or an externally reachable listener.

## Read and gRPC authentication

Namespace data reads require reader or writer grants by default on both HTTP and gRPC. To publish only selected namespaces without sign-in, grant the built-in Anonymous account reader access in Settings → Namespaces. A trusted installation can intentionally make its data public without disabling write authorization:

```yaml
cartographer:
  auth:
    disableReadAuth: true
```

The two instance-wide switches default to `false`:

| Setting | Effect when true |
| --- | --- |
| `disableReadAuth` | Public HTTP and gRPC data reads, bypassing all reader grants; existing write and administrator checks still apply. |
| `disableGrpcAuth` | Bypass all public gRPC authentication and namespace-write authorization; HTTP authentication is unchanged. |

For a completely local, trusted instance, both switches may be enabled. Do not use the gRPC bypass for a shared or exposed deployment: callers can read and mutate any gRPC-accessible data. HTTP account and administrator operations stay protected.

Health and connectivity endpoints (`/healthz`, `/v1/ping`, gRPC `Ping`), the static application shell, and login/bootstrap remain available anonymously. With private reads, Prometheus must supply a personal or service bearer key when scraping `/metrics`; namespace-labelled metrics are filtered by the credential’s readable namespaces. Instance-wide operational metrics are available to authenticated scrapers.
