# Generated API references

Cartographer maintains generated API descriptions rather than duplicating them in the narrative documentation.

## REST

A running Cartographer instance serves Swagger UI at `/docs/`. The JSON document is available at `/docs/doc.json` and `/docs/swagger.json`.

Regenerate the checked-in Swagger files with:

```bash
task swagger
```

## gRPC

The protobuf source files are in `proto/cartographer/v1/`. Regenerate Go bindings with:

```bash
task buf
```

Use the [REST guide](../integrate/rest-api.md) and [gRPC guide](../integrate/grpc.md) for workflow-oriented examples.
