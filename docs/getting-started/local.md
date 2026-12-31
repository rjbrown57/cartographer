# Local knowledge base

This path is for a personal Cartographer instance running on your workstation. The `local/` directory provides a Docker Compose stack with persistent data, a local HTTPS proxy, and MCP helpers.

## Requirements

- Docker Desktop with Docker Compose
- `make`
- The Cartographer repository if you want to use the included Makefile and local binary

## Start the local stack

From the repository root:

```bash
make -C local resolve-deps
make -C local deps
make -C local docker-up
```

Open [https://cartographer.localhost](https://cartographer.localhost). The local example opts out of read and gRPC authentication for a trusted workstation only. The stack uses the published Cartographer image, mounts `local/config` for configuration, and persists the database under `local/data`.

Useful commands:

```bash
make -C local docker-logs
make -C local docker-down
make -C local status
```

## Connect MCP clients

The local stack exposes gRPC on `127.0.0.1:18080`. Generate a client configuration with:

```bash
make -C local mcp-config
```

The Cartographer MCP command can list namespaces, search notes, fetch notes, and add notes. See [MCP integration](../integrate/mcp.md) for the general command and tool behavior.

## Local backups

Use the local Makefile backup and restore commands for workstation data:

```bash
make -C local backup
make -C local list-backups
make -C local restore
```

For the HTTP archive format and administrator workflow, see [backup and restore](../operate/backups-and-restore.md).
