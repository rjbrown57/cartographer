# Backup and restore

Administrators can export and import the database through the HTTP admin API. Exports include namespaces, notes, templates, database metadata, and empty buckets. They also include persisted access configuration, user password hashes, and API key hashes; protect archives as sensitive data. They do not include configuration files, environment variables, browser sessions, or access logs. Older archives with embedded audit history have that history discarded during import.

## Export

Sign in as an administrator through `POST /v1/access/session`, save the session cookie, then download `/v1/admin/export`:

```bash
curl --fail --silent --show-error \
  -b cartographer.cookies \
  --output cartographer.tar \
  "$CARTOGRAPHER_URL/v1/admin/export"
```

The archive contains a manifest with a format version and SHA-256 checksum plus a logical database snapshot.

## Import

Import requires an explicit mode:

- `replace` restores archive records and removes current database-only records. It invalidates current browser sessions and never restores sessions from the archive. Sign in again after a replace restore.
- `merge` adds archive-only records and preserves current database-only records. Existing persisted access configuration and live sessions are retained if present; imported sessions are always discarded.

```bash
curl --fail-with-body --silent --show-error \
  -b cartographer.cookies \
  -H 'X-Cartographer-Request: 1' \
  -F 'file=@cartographer.tar;type=application/x-tar' \
  "$CARTOGRAPHER_URL/v1/admin/import?mode=merge"
```

Records match by namespace and key. Import preserves whole records and does not rerun automatic tagging. Validation and preparation failures leave the current database unchanged; a successful import commits atomically.

Archives are limited to 256 MiB, with an additional 1 MiB allowed for multipart overhead. Remove local session cookies after completing an administrative operation.
