# Namespaces

Namespaces are collection boundaries. Every note belongs to one namespace, and the web UI uses namespace tabs to switch between collections.

The `default` namespace is used when no namespace is supplied. Explicit namespace names must satisfy Cartographer's namespace validation rules.

Namespaces are durable named collections and the unit of visibility and authorization. Administrators create or delete them; deleting their last note does not remove them. Reader grants allow reads only; writer grants include reads. Administrators can access every namespace. The built-in Anonymous principal can receive reader grants to publish selected collections without requiring sign-in. Grants apply only to explicitly selected namespace names. See [authentication and access](../operate/authentication-and-access.md).
