# Authentication and access

Cartographer separates authentication from authorization and applies permissions on the server even when the UI hides an action.

## Browser and HTTP access

When no public namespaces are granted, the browser presents sign-in or first-administrator bootstrap before loading notes. Administrators create additional local accounts in **Settings → Accounts**. Users authenticate through browser sessions or personal API keys. Personal keys are displayed once when issued and inherit the user's current namespace permissions.

Browser sessions expire 24 hours after sign-in, including sessions issued before the expiry policy was introduced. Logging out revokes the current session immediately. Cookie-authenticated browser mutations use the same-origin session and request-verification protections. API clients send a key with:

```text
Authorization: Bearer <key>
```

## Namespace access

Instance administrators can see all namespaces. Other users and service principals can only read namespaces granted to them or explicitly made public. Personal API keys inherit their owner's access. Service keys may read HTTP and gRPC data; they cannot mutate HTTP data or administer the instance.

In **Settings → Namespaces → By account**, choose a user, service, or **Anonymous (public read access)**, then check Reader or Writer beside each known namespace and select **Save permissions**. Alternatively, select **By namespace** to see and edit all accounts for a single namespace. Select **Manage permissions** beside a user or service account in **Settings → Accounts** to jump to its grants:

| Role | Read notes, tags, search | Write notes |
| --- | --- | --- |
| Reader | Yes | No |
| Writer | Yes | Yes |
| Instance administrator | All namespaces | All namespaces |
| Anonymous | Granted public namespaces only | Never |

Namespaces exist independently of notes. Administrators can create empty namespaces in **Settings → Namespaces** or with the CLI. Saving an administrator's first note or issuing an explicit CLI grant can also provision a namespace. Only administrators can create or delete namespaces when authentication is enabled; users and services must already have Writer permission to add notes. Deleting the last note does not remove the namespace or its grants. Deleting the namespace itself removes its grants and notes.

Permission updates are atomic per account; when editing multiple accounts in the By namespace view, any failed rows remain unsaved for retry. Writer includes Reader. In the checkbox editor, clearing Writer downgrades to Reader; clearing Reader removes access. The CLI's individual Reader and Writer grants are additive, and legacy grants with no role remain Writer grants.

Existing note collections from v2 appear automatically in the list of known namespaces. New explorer namespaces must be explicitly provisioned and granted Writer access. The trusted local gRPC authentication bypass retains dynamic creation behavior.

### Publish selected namespaces

The built-in Anonymous owner has no account, password, key or session. No namespaces are public by default. Give Anonymous a **Reader** grant for a namespace intended for unauthenticated access. Signed-in users and services also inherit these public reads. Anonymous cannot receive writer grants or access instance-wide administration, templates, or metrics. An administrator can revoke the grant at any time.

Keep `cartographer.auth.disableReadAuth: false` to use selective namespace visibility. The global `disableReadAuth: true` setting intentionally makes every data read public, bypassing all reader grants; writes and administrator operations remain protected.

Namespace listings, note ID lookups, search and tag queries, streaming reads, and namespace-labelled metric samples are checked on the server. The browser does not persist note query data when scoped reads are enabled, and removes displayed data on sign-out, authentication failure, or changed grants. Shared templates remain available to authenticated users; administrators and users with write grants may manage them.

Example CLI commands (administrator authentication required):

```bash
cartographer client access user grant <user-id> --namespace documentation --role reader
cartographer client access namespace create team-production
cartographer client access namespace list
cartographer client access service grant <service-id> --namespace team-production --role writer
cartographer client access anonymous grant --namespace public-docs
cartographer client access anonymous revoke --namespace public-docs
cartographer client access user revoke <user-id> --namespace documentation --role reader
```

## gRPC service principals

Create named service principals through the Access UI or CLI, issue a credential, and grant the service reader or writer access to one or more namespaces. Credentials are shown only once and are stored as hashes. Service principals are not administrators by default.

```bash
cartographer client access service create explorer
cartographer client access service key issue <service-id>
cartographer client access service grant <service-id> --namespace production
```

The CLI access commands authenticate with the administrator account using its `--web-url`, `--username`, and `--password` flags, and attempt to revoke their temporary login session when the command completes, including after a failed operation. If logout fails or the process is interrupted, the server-side session expiry still applies. `Add` and `Delete` require a matching service grant. `Get` and `StreamGet` require a service or personal API key with reader or writer permission, unless the namespace is explicitly public. Streams revalidate credentials and current grants before every response and at least every five seconds while idle. Personal keys do not authorize gRPC mutations. `Ping` remains public.
