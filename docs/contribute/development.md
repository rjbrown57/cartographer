# Development

Cartographer is a Go application with React frontends embedded into the binary.

## Common workflows

```bash
task ts
task swagger
go test ./...
task test-cartographer
```

Build the complete release-oriented artifact with `task build`. Run the sample server with `task serve` after building the frontend. The binary embeds the generated frontend assets, so rebuild after frontend changes.

Frontend tests run from `web/` with `npm test`. Go changes should be formatted with `gofmt`. Keep generated protobuf, Swagger, and frontend assets synchronized with their source changes.
