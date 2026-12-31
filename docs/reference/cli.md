# CLI reference

The main commands are:

```text
cartographer serve       Start the web and gRPC services
cartographer client      Run client operations against a server
cartographer mcp         Start the MCP server over stdio
cartographer test        Run test-data helpers
cartographer version     Print the version
```

Use `--help` on any command for the current flags. Frequently used operations include `client add`, `client get`, `client delete`, `client ping`, and `client access` for service principals, credentials, and namespace grants. Use `client access user grant`, `client access service grant`, or `client access anonymous grant` and the corresponding `revoke` commands. User and service grants accept `--role reader|writer` (writer is the legacy default); Anonymous is reader only.

The generated Cobra help is the authoritative CLI surface; examples in this documentation should be checked whenever command flags change.
