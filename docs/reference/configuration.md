# Configuration reference

The example configuration is the best complete working sample and is stored in `example/exampleConfig.yaml`. Configuration is loaded by `cartographer serve -c <path>`.

At a high level, configuration defines notes and URL-backed resources, namespaces and source data, web and gRPC listener settings, web authentication and gRPC service authentication, TLS certificate and key paths, and automatic tagging.

Keep deployment secrets outside committed YAML when possible. See [configuration](../operate/configuration.md) for operational guidance and [deployment](../operate/deployment.md) for container and Helm settings.
