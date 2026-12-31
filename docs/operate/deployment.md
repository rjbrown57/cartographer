# Deployment

Cartographer is distributed as a single binary and container image. Persist the BoltDB data volume when running outside a disposable development environment.

## Docker Compose

The repository's root Compose file is the quickest general-purpose setup:

```bash
export CARTOGRAPHER_ADMIN_TOKEN="<choose a strong bootstrap secret>"
docker-compose up -d
docker-compose down
```

The web UI is available on port `8081` and gRPC on port `8080` in the default setup. Mount a different configuration directory when deploying your own notes and settings. To bootstrap local accounts and service principals, provide `CARTOGRAPHER_ADMIN_TOKEN` in the Compose environment (or configure the bootstrap token in YAML). Then create an administrator and provision scoped service credentials before running CLI or explorer reads and mutations; see [authentication and access](authentication-and-access.md).

For a local HTTPS stack with persistent state, use the [local knowledge base](../getting-started/local.md) workflow.

## Kubernetes

The Helm chart is in `charts/cartographer/`:

```bash
helm install cartographer ./charts/cartographer \
  --namespace cartographer --create-namespace
```

Configure persistent storage, ingress, resource limits, and secrets through the chart values. The chart's `values.yaml` is the authoritative list of deployment settings.
