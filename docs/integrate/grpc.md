# gRPC

The gRPC listener supports note ingestion and retrieval for Cartographer clients and explorers. The protobuf definitions are in `proto/cartographer/v1/`; generated Go bindings are in `pkg/proto/`.

The repository CLI provides common client operations:

```bash
cartographer client ping
cartographer client get --namespace default
cartographer client add -f ./example
cartographer client delete --namespace default --ids <note-id>
```

`get` (including streaming) requires a service or personal API key with reader or writer grant, or an explicitly public namespace; `add` and `delete` require a service credential with a matching namespace grant. `ping` remains public. Set `CARTOGRAPHER_SERVICE_TOKEN` in the command environment; a nonempty `--token` flag overrides it. The same environment variable is read by `task generate`. Use `--tls` when TLS is enabled. Service credentials and namespace grants are described in [authentication and access](../operate/authentication-and-access.md).
