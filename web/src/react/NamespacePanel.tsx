import React, { useEffect, useLayoutEffect, useState } from 'react';
import { Alert, Box, Button, Checkbox, Chip, FormControl, FormLabel, Input, Sheet, Stack, Typography } from '@mui/joy';
import { RequestJSON } from './api.js';
import type { AccessState, Grant, Permission } from './accessState.js';

const namespacePattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
type Owner = { type: Grant['ownerType']; id: string; label: string; admin?: boolean };
type PermissionRow = { id: string; label: string; owner: Owner; namespace: string; role: Permission };

const ownerKey = (owner: Owner) => `${owner.type}:${owner.id}`;

function Accounts(state: AccessState): Owner[] {
  return [
    { type: 'anonymous', id: 'anonymous', label: 'Anonymous (public)' },
    ...(state.users || []).map(user => ({ type: 'user' as const, id: user.id, label: `@${user.username}`, admin: user.admin })),
    ...(state.services || []).map(service => ({ type: 'service' as const, id: service.id, label: `${service.name} (service account)` })),
  ];
}

function PermissionFor(state: AccessState, owner: Owner, namespace: string): Permission {
  if (owner.admin) return 'writer';
  const grants = state.grants.filter(grant => grant.ownerType === owner.type && grant.ownerId === owner.id && grant.namespace === namespace);
  return grants.some(grant => !grant.role || grant.role === 'writer') ? 'writer' : grants.some(grant => grant.role === 'reader') ? 'reader' : 'none';
}

// Both perspectives edit exactly the same grants. Admin permissions are implicit
// and Anonymous can only be a reader.
function PermissionTable({ rows, heading, changes, busy, onChange }: {
  rows: PermissionRow[]; heading: string; changes: Map<string, Permission>; busy: boolean;
  onChange: (row: PermissionRow, role: Permission) => void;
}): React.JSX.Element {
  return <Box component="table" sx={{ width: '100%', borderCollapse: 'collapse', '& th, & td': { textAlign: 'left', p: 1, borderBottom: '1px solid', borderColor: 'divider', overflowWrap: 'anywhere' } }}>
    <thead><tr><th scope="col">{heading}</th><th scope="col">Reader</th><th scope="col">Writer</th></tr></thead>
    <tbody>{rows.map(row => {
      const role = changes.get(row.id) ?? row.role;
      return <tr key={row.id}>
        <th scope="row"><Typography level="body-sm">{row.label}{row.owner.admin && <Chip size="sm" sx={{ ml: 0.5 }}>Admin</Chip>}</Typography></th>
        <td><Checkbox checked={role !== 'none'} disabled={busy || row.owner.admin || role === 'writer'} slotProps={{ input: { 'aria-label': `Reader access to ${row.label}` } }} onChange={event => onChange(row, event.target.checked ? 'reader' : 'none')} /></td>
        <td>{row.owner.type !== 'anonymous'
          ? <Checkbox checked={role === 'writer'} disabled={busy || row.owner.admin} slotProps={{ input: { 'aria-label': `Writer access to ${row.label}` } }} onChange={event => onChange(row, event.target.checked ? 'writer' : 'reader')} />
          : <Typography level="body-xs">Not allowed</Typography>}</td>
      </tr>;
    })}</tbody>
  </Box>;
}

// NamespacePanel is the single settings entry point for namespace lifecycle and grants.
export function NamespacePanel({ initialOwner, readAuthRequired, onChanged, onEditingChange }: {
  initialOwner: string; readAuthRequired: boolean;
  onChanged: (deleted?: string) => Promise<void>;
  onEditingChange: (dirty: boolean, busy: boolean) => void;
}): React.JSX.Element {
  const [state, setState] = useState<AccessState | null>(null);
  const [view, setView] = useState<'namespace' | 'account'>(initialOwner ? 'account' : 'namespace');
  const [owner, setOwner] = useState(initialOwner);
  const [namespace, setNamespace] = useState('');
  const [search, setSearch] = useState('');
  const [newNamespace, setNewNamespace] = useState('');
  const [changes, setChanges] = useState(new Map<string, Permission>());
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<{ text: string; error?: boolean } | null>(null);
  const dirty = changes.size > 0;

  useLayoutEffect(() => { onEditingChange(dirty, busy); }, [dirty, busy, onEditingChange]);
  useLayoutEffect(() => () => onEditingChange(false, false), [onEditingChange]);

  async function Refresh(): Promise<void> {
    setState(await RequestJSON<AccessState>('/v1/access/state'));
  }

  useEffect(() => {
    let active = true;
    void RequestJSON<AccessState>('/v1/access/state').then(value => { if (active) setState(value); }).catch(() => {
      if (active) setStatus({ text: 'Unable to load namespaces and permissions.', error: true });
    });
    return () => { active = false; };
  }, []);

  function DiscardChanges(): boolean {
    if (busy || (dirty && !confirm('Discard unsaved permission changes?'))) return false;
    setChanges(new Map());
    setStatus(null);
    return true;
  }

  // The server applies a batch for one account atomically. When editing by
  // namespace, independent accounts are saved separately; failed rows stay dirty.
  async function SavePermissions(event: React.FormEvent, rows: PermissionRow[]): Promise<void> {
    event.preventDefault();
    if (busy || !dirty) return;
    const batches = new Map<string, { owner: Owner; permissions: Record<string, Permission>; rows: PermissionRow[] }>();
    for (const row of rows) {
      const role = changes.get(row.id);
      if (!role || row.owner.admin || (row.owner.type === 'anonymous' && role === 'writer')) continue;
      const key = ownerKey(row.owner);
      const batch = batches.get(key) || { owner: row.owner, permissions: Object.create(null) as Record<string, Permission>, rows: [] };
      batch.permissions[row.namespace] = role;
      batch.rows.push(row);
      batches.set(key, batch);
    }
    setBusy(true); setStatus(null);
    const saved: PermissionRow[] = [];
    let failures = 0;
    try {
      for (const batch of batches.values()) {
        try {
          await RequestJSON('/v1/access/grants', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ownerType: batch.owner.type, ownerId: batch.owner.id, permissions: batch.permissions }) });
          saved.push(...batch.rows);
        } catch { failures += batch.rows.length; }
      }
      if (saved.length) {
        // Reflect confirmed mutations even if the subsequent refresh fails.
        setState(current => {
          if (!current) return current;
          const grants = current.grants.filter(grant => !saved.some(row => grant.ownerType === row.owner.type && grant.ownerId === row.owner.id && grant.namespace === row.namespace));
          for (const row of saved) {
            const role = changes.get(row.id);
            if (role && role !== 'none') grants.push({ ownerType: row.owner.type, ownerId: row.owner.id, namespace: row.namespace, role });
          }
          return { ...current, grants };
        });
        setChanges(current => {
          const remaining = new Map(current);
          saved.forEach(row => remaining.delete(row.id));
          return remaining;
        });
      }
      const message = failures ? `${saved.length} saved; ${failures} failed. Unsaved changes can be retried.` : 'Namespace permissions saved.';
      setStatus({ text: message, error: failures > 0 });
      if (saved.length) {
        try { await Promise.all([Refresh(), onChanged()]); }
        catch { setStatus({ text: message + ' Unable to refresh all settings. Reopen Settings to reload.', error: true }); }
      }
    } finally { setBusy(false); }
  }

  async function ChangeNamespace(operation: 'create' | 'delete', name: string): Promise<void> {
    if (busy || !state || dirty) return;
    if (operation === 'delete' && !confirm(`Delete namespace “${name}”, its permissions and all its notes?`)) return;
    setBusy(true); setStatus(null);
    try {
      try {
        if (operation === 'create') await RequestJSON('/v1/admin/namespaces', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ namespace: name }) });
        else await RequestJSON(`/v1/admin/namespaces/${encodeURIComponent(name)}`, { method: 'DELETE' });
      } catch { setStatus({ text: `Unable to ${operation} namespace.`, error: true }); return; }
      setState(current => {
        if (!current) return current;
        const namespaces = operation === 'create' ? { ...current.namespaces, [name]: { name, creatorId: '' } } : { ...current.namespaces };
        if (operation === 'delete') delete namespaces[name];
        return { ...current, namespaces, grants: operation === 'delete' ? current.grants.filter(grant => grant.namespace !== name) : current.grants };
      });
      if (operation === 'create') { setNewNamespace(''); setNamespace(name); setSearch(''); setView('namespace'); }
      else setNamespace('');
      const message = operation === 'create' ? 'Namespace created.' : 'Namespace deleted.';
      setStatus({ text: message });
      try { await Promise.all([Refresh(), onChanged(operation === 'delete' ? name : undefined)]); }
      catch { setStatus({ text: message + ' Unable to refresh all settings. Reopen Settings to reload.', error: true }); }
    } finally { setBusy(false); }
  }

  const names = Object.keys(state?.namespaces || {}).sort();
  const selected = names.includes(namespace) ? namespace : names[0] || '';
  const accounts = state ? Accounts(state) : [];
  const selectedOwner = accounts.find(account => ownerKey(account) === owner && !account.admin);
  const rows: PermissionRow[] = !state ? [] : view === 'namespace'
    ? selected ? accounts.map(account => ({ id: ownerKey(account), label: account.label, owner: account, namespace: selected, role: PermissionFor(state, account, selected) })) : []
    : selectedOwner ? names.map(name => ({ id: name, label: name, owner: selectedOwner, namespace: name, role: PermissionFor(state, selectedOwner, name) })) : [];

  return <Stack spacing={2} sx={{ pt: 2, maxWidth: 980, mx: 'auto' }}>
    {status && <Alert color={status.error ? 'danger' : 'success'}>{status.text}</Alert>}
    <Typography level="title-lg">Namespaces</Typography>
    <Typography level="body-sm">Create collections and manage who can read or write them. Administrators always have full access.</Typography>
    {!state ? <>{!status ? <Typography level="body-sm">Loading namespaces…</Typography> : <Button onClick={() => { setStatus(null); void Refresh().catch(() => setStatus({ text: 'Unable to load namespaces and permissions.', error: true })); }}>Retry</Button>}</> : <>
      <Box component="form" onSubmit={event => { event.preventDefault(); void ChangeNamespace('create', newNamespace); }}>
        <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}>
          <Input aria-label="New namespace" placeholder="Namespace name" value={newNamespace} onChange={event => setNewNamespace(event.target.value)} disabled={busy || dirty} sx={{ flex: 1 }} />
          <Button type="submit" disabled={busy || dirty || !namespacePattern.test(newNamespace) || newNamespace === 'cartographer-admin' || names.includes(newNamespace)}>Create namespace</Button>
        </Stack>
      </Box>
      <Stack direction="row" spacing={1} role="group" aria-label="Permission view">
        <Button aria-pressed={view === 'namespace'} disabled={busy} variant={view === 'namespace' ? 'solid' : 'outlined'} onClick={() => { if (view !== 'namespace' && DiscardChanges()) setView('namespace'); }}>By namespace</Button>
        <Button aria-pressed={view === 'account'} disabled={busy} variant={view === 'account' ? 'solid' : 'outlined'} onClick={() => { if (view !== 'account' && DiscardChanges()) setView('account'); }}>By account</Button>
      </Stack>
      {readAuthRequired === false && <Alert color="warning">Public reads are enabled for all namespaces in server configuration. Reader grants do not restrict public access.</Alert>}
      {view === 'namespace' ? <Stack spacing={1}>
        <Input aria-label="Find namespace" placeholder="Find namespace" value={search} onChange={event => setSearch(event.target.value)} />
        <Sheet variant="outlined" sx={{ maxHeight: 220, overflowY: 'auto', p: 0.5, borderRadius: 'sm' }}>
          {names.filter(name => name.includes(search.toLowerCase())).map(name => <Button key={name} fullWidth variant={selected === name ? 'soft' : 'plain'} color={selected === name ? 'primary' : 'neutral'} aria-pressed={selected === name} disabled={busy} sx={{ justifyContent: 'flex-start', overflowWrap: 'anywhere' }} onClick={() => { if (selected !== name && DiscardChanges()) setNamespace(name); }}>{name}</Button>)}
          {!names.length && <Typography level="body-sm" sx={{ p: 1 }}>No namespaces yet. Create one above.</Typography>}
          {!!names.length && !names.some(name => name.includes(search.toLowerCase())) && <Typography level="body-sm" sx={{ p: 1 }}>No matching namespaces.</Typography>}
        </Sheet>
        {selected && <Stack direction="row" spacing={1} alignItems="center"><Typography level="title-md" sx={{ flex: 1, overflowWrap: 'anywhere' }}>Permissions for {selected}</Typography><Button size="sm" color="danger" variant="outlined" disabled={busy || dirty} onClick={() => void ChangeNamespace('delete', selected)}>Delete namespace</Button></Stack>}
      </Stack> : <FormControl>
        <FormLabel>Account</FormLabel><select aria-label="Grant owner" value={selectedOwner ? owner : ''} disabled={busy} onChange={event => { if (DiscardChanges()) setOwner(event.target.value); }}>
          <option value="">Choose account</option><option value="anonymous:anonymous">Anonymous (public read access)</option>
          <optgroup label="Users">{accounts.filter(account => account.type === 'user' && !account.admin).map(account => <option key={account.id} value={ownerKey(account)}>{account.label}</option>)}</optgroup>
          <optgroup label="Service accounts">{accounts.filter(account => account.type === 'service').map(account => <option key={account.id} value={ownerKey(account)}>{account.label}</option>)}</optgroup>
        </select>
      </FormControl>}
      {rows.length > 0 && <Box component="form" onSubmit={event => void SavePermissions(event, rows)}>
        <Stack spacing={1}>
          <Typography level="body-sm">Writer includes read access. {view === 'namespace' || selectedOwner?.type === 'anonymous' ? 'Anonymous reader access makes a namespace public without signing in.' : 'Uncheck Writer to downgrade to Reader; uncheck Reader to remove access.'}</Typography>
          <PermissionTable rows={rows} heading={view === 'namespace' ? 'Account' : 'Namespace'} changes={changes} busy={busy} onChange={(row, role) => setChanges(current => {
            const next = new Map(current);
            if (role === row.role) next.delete(row.id); else next.set(row.id, role);
            return next;
          })} />
          <Stack direction="row" spacing={1} alignItems="center">
            <Button type="submit" disabled={busy || !dirty}>Save permissions</Button>
            {dirty && <Button variant="plain" color="neutral" disabled={busy} onClick={() => DiscardChanges()}>Discard changes</Button>}
          </Stack>
        </Stack>
      </Box>}
      {view === 'account' && selectedOwner && !names.length && <Typography level="body-sm">Create a namespace above first.</Typography>}
    </>}
  </Stack>;
}
