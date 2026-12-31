# MCP integration

Cartographer includes an MCP server over stdio for tools that need to query or update a live Cartographer instance.

Start it against a running gRPC listener:

```bash
./cartographer mcp --address 127.0.0.1 --port 8080
```

The server supports listing namespaces, searching notes, fetching exact notes, and adding notes. For the repository's local HTTPS stack, generate client configuration with:

```bash
make -C local mcp-config
```

## Authenticate MCP reads and writes

MCP connects to Cartographer over gRPC. Use a gRPC service credential for read/write access (a personal API key can read but not mutate over gRPC):

1. Create a service principal:

   ```bash
   cartographer client access service create mcp
   ```

2. Issue a credential for the service and save the secret displayed by the command:

   ```bash
   cartographer client access service key issue <service-id> --name mcp
   ```

3. Grant the service access to the namespaces it needs:

   ```bash
   cartographer client access service grant <service-id> --namespace default
   ```

The access CLI authenticates with the administrator account using its `--web-url`, `--username`, and `--password` flags. Credentials are shown only once, so store the resulting secret securely.

Supply the service credential through the `CARTOGRAPHER_SERVICE_TOKEN` environment variable of the MCP process (recommended, so the secret is not in process arguments or command help):

```bash
# Provide CARTOGRAPHER_SERVICE_TOKEN from your secret manager or MCP host.
./cartographer mcp --address cartographer.example.com --port 8080 --tls
```

A nonempty `--token` flag overrides the environment variable. Enable `--tls` when connecting to a TLS-enabled gRPC listener. Use `--tls-server-name` if the certificate's DNS name differs from the connection address; `--tls-insecure-skip-verify` is for trusted local development only. Reads and searches require a matching reader or writer grant unless the namespace is explicitly public; writes require a matching service writer grant. Namespace listings show only readable collections.

Treat MCP credentials like any other automation credential and grant only the namespaces the client needs.

For a completely local trusted instance, set `cartographer.auth.disableGrpcAuth: true` in the server configuration instead. This permits MCP reads and writes without a credential, but must not be used for a shared or exposed deployment.
