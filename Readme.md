# Cartographer

![Cartographer](logo/CartoLogo.png)

Cartographer is a knowledge base for development teams. It stores Markdown notes, links, metadata, and structured data in a searchable web application with REST, gRPC, and MCP access.

Start with the documentation for the workflow you need:

- [Run a local knowledge base](docs/getting-started/local.md) for a personal instance, Docker Compose, and MCP access. A daily knowledgebase that can be extended via MCP and [explorers](docs/integrate/explorers.md).
- [Run a shared knowledge base](docs/getting-started/shared.md) for authentication, namespaces, administration, and deployment.
- [Browse the full documentation](docs/index.md).

## Highlights

- Markdown notes with optional URLs, tags, metadata, and structured data.
- Fast search across titles, bodies, URLs, tags, and structured data.
- Namespace-based collections and reusable Markdown templates.
- Browser editing, standalone note pages, and mobile-friendly browsing.
- REST API, gRPC client, and an MCP server for automation and agents.
- A single Go binary with an embedded web UI and BoltDB persistence.

## Development

Contributor documentation lives in [the contributor guide](docs/contribute/development.md). The main local commands are:

```bash
task ts
task test-cartographer
```

The interactive REST reference is served by a running instance at `/docs/`. See [API references](docs/reference/generated-api.md) for details.
