import React, { useEffect, useState } from 'react';
import { Alert, Box, Button, Checkbox, Divider, FormControl, FormLabel, Input, Sheet, Stack, Typography } from '@mui/joy';
import { GetAdminSession, RequestJSON, SessionChangedEvent, type AccessUser, type AdminSession } from './api.js';

type Grant = { ownerType: 'user' | 'service' | 'anonymous'; ownerId: string; namespace: string; role?: "reader" | "writer" };
type Key = { id: string; ownerType: string; ownerId: string; name: string; createdAt: string; expiresAt?: string };
type Service = { id: string; name: string; createdAt: string; disabled?: boolean };
type Audit = { id: string; time: string; actorName: string; operation: string; namespace?: string; target?: string };
type AccessState = { users?: AccessUser[]; services?: Service[]; grants: Grant[]; keys: Key[]; namespaces?: Record<string, { name: string; creatorId: string }>; audit?: Audit[] };
type Permission = "none" | "reader" | "writer";
const emptyState: AccessState = { grants: [], keys: [] };
const namespacePattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

// Expiry converts a local date-time field to an optional API timestamp.
function Expiry(value: string): string | undefined { return value ? new Date(value).toISOString() : undefined; }

// AccessPanel owns all browser controls for HTTP accounts, grants, and API keys.
export function AccessPanel({ session, onSessionChange, onNamespaceChange }: { session: AdminSession; onSessionChange: (next: AdminSession) => void; onNamespaceChange: () => void }): React.JSX.Element {
  const [state, setState] = useState<AccessState>(emptyState);
  const [status, setStatus] = useState('');
  const [secret, setSecret] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [bootstrapToken, setBootstrapToken] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [email, setEmail] = useState('');
  const [temporaryUntil, setTemporaryUntil] = useState('');
  const [createAdmin, setCreateAdmin] = useState(false);
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [grantOwner, setGrantOwner] = useState('');
  const [grantChanges, setGrantChanges] = useState<Record<string, Permission>>({});
  const [savingGrants, setSavingGrants] = useState(false);
  const [newNamespace, setNewNamespace] = useState('');
  const [keyName, setKeyName] = useState('');
  const [keyExpiry, setKeyExpiry] = useState('');
  const [resetFor, setResetFor] = useState('');
  const [resetPassword, setResetPassword] = useState('');
  const [resetUntil, setResetUntil] = useState('');
  const [editFor, setEditFor] = useState('');
  const [editName, setEditName] = useState('');
  const [editEmail, setEditEmail] = useState('');
  const [serviceName, setServiceName] = useState('');
  const [serviceKeyName, setServiceKeyName] = useState('');
  const [serviceKeyOwner, setServiceKeyOwner] = useState('');
  const [serviceSecret, setServiceSecret] = useState('');

  // Refresh loads the caller's keys and, for admins, the instance access lists.
  async function Refresh(): Promise<void> {
    if (!session.user) { setState(emptyState); return; }
    try { setState(await RequestJSON<AccessState>('/v1/access/state')); }
    catch { setStatus('Unable to load access settings.'); }
  }

  useEffect(() => { void Refresh(); }, [session.user?.id, session.admin]);

  // Submit handles a protected mutation and reloads the access lists.
  async function Submit(path: string, method: string, payload: unknown, message: string): Promise<boolean> {
    try {
      await RequestJSON(path, { method, headers: { 'Content-Type': 'application/json' }, body: payload === undefined ? undefined : JSON.stringify(payload) });
    } catch { setStatus(`Unable to ${message.toLowerCase()}`); return false; }
    setStatus(message); setSecret('');
    try {
      const next = await GetAdminSession();
      onSessionChange(next);
      window.dispatchEvent(new window.CustomEvent(SessionChangedEvent, { detail: next }));
      if (next.user) await Refresh(); else setState(emptyState);
    } catch { setStatus(`${message} Refresh the page to update access controls.`); }
    return true;
  }

  // Login exchanges a local password for a browser session.
  async function Login(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    try {
      const next = await RequestJSON<AdminSession>('/v1/access/session', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password }) });
      onSessionChange(next); setUsername(''); setPassword(''); setStatus('Signed in.');
    } catch { setStatus('Unable to sign in. Check your username and password.'); }
  }

  // Bootstrap exchanges the configured admin token for the first local admin account.
  async function Bootstrap(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    try {
      const next = await RequestJSON<AdminSession>('/v1/access/bootstrap', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: bootstrapToken, username, name: displayName, email, password }) });
      onSessionChange(next); setBootstrapToken(''); setUsername(''); setDisplayName(''); setPassword(''); setStatus('Administrator created.');
    } catch { setStatus('Unable to create the administrator. Check the token and use a password of at least 12 characters.'); }
  }

  // Logout ends only this browser session.
  async function Logout(): Promise<void> {
    try { const next = await RequestJSON<AdminSession>('/v1/access/session', { method: 'DELETE' }); onSessionChange(next); setState(emptyState); setSecret(''); setStatus('Signed out.'); }
    catch { setStatus('Unable to sign out.'); }
  }

  // ChangePassword replaces the caller's password and ends other sessions.
  async function ChangePassword(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    if (await Submit('/v1/access/password', 'POST', { currentPassword, password: newPassword }, 'Password changed.')) { setCurrentPassword(''); setNewPassword(''); }
  }

  // CreateUser adds a local account with an admin-selected initial password.
  async function CreateUser(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    if (await Submit('/v1/access/users', 'POST', { username, name: displayName, email, password, admin: createAdmin, passwordExpiresAt: Expiry(temporaryUntil) }, 'User created.')) {
      setUsername(''); setDisplayName(''); setEmail(''); setPassword(''); setTemporaryUntil(''); setCreateAdmin(false);
    }
  }

  // EditUser updates a local user's display name and optional email.
  async function EditUser(event: React.FormEvent, user: AccessUser): Promise<void> {
    event.preventDefault();
    if (await Submit(`/v1/access/users/${user.id}`, 'PATCH', { name: editName, email: editEmail, admin: user.admin }, 'User updated.')) setEditFor('');
  }

  function ExistingPermission(name: string): Permission {
    const [ownerType, ownerId] = grantOwner.split(':', 2);
    const grants = state.grants.filter(grant => grant.ownerType === ownerType && grant.ownerId === ownerId && grant.namespace === name);
    return grants.some(grant => !grant.role || grant.role === 'writer') ? 'writer' : grants.some(grant => grant.role === 'reader') ? 'reader' : 'none';
  }

  function ChangePermission(name: string, role: Permission): void {
    setGrantChanges(current => {
      const next = { ...current };
      if (role === ExistingPermission(name)) delete next[name]; else next[name] = role;
      return next;
    });
  }

  // Save only modified rows, atomically, without changing any other grants.
  async function SaveGrants(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    if (savingGrants || !grantOwner || !Object.keys(grantChanges).length) return;
    const [ownerType, ownerId] = grantOwner.split(':', 2);
    setSavingGrants(true);
    try {
      if (await Submit('/v1/access/grants', 'PUT', { ownerType, ownerId, permissions: grantChanges }, 'Namespace permissions saved.')) {
        setGrantChanges({});
        onNamespaceChange();
      }
    } finally { setSavingGrants(false); }
  }

  async function CreateNamespace(): Promise<void> {
    if (await Submit('/v1/admin/namespaces', 'POST', { namespace: newNamespace }, 'Namespace created.')) {
      setNewNamespace('');
      onNamespaceChange();
    }
  }

  // CreateService adds a machine principal managed by the instance administrator.
  async function CreateService(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    if (await Submit('/v1/access/services', 'POST', { name: serviceName }, 'Service created.')) setServiceName('');
  }

  // IssueServiceKey creates a show-once credential for a machine principal.
  async function IssueServiceKey(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    try {
      const result = await RequestJSON<{ secret: string }>(`/v1/access/services/${serviceKeyOwner}/keys`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: serviceKeyName }) });
      setServiceSecret(result.secret); setStatus('Service credential issued. Copy it now; it cannot be shown again.'); setServiceKeyName(''); await Refresh();
    } catch { setStatus('Unable to issue service credential.'); }
  }

  // IssueKey creates a show-once bearer credential for the selected owner.
  async function IssueKey(event: React.FormEvent): Promise<void> {
    event.preventDefault();
    try {
      const result = await RequestJSON<{ secret: string }>('/v1/access/keys', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: keyName, expiresAt: Expiry(keyExpiry) }) });
      setSecret(result.secret); setStatus('API key issued. Copy it now; it cannot be shown again.'); setKeyName(''); setKeyExpiry(''); await Refresh();
    } catch { setStatus('Unable to issue API key.'); }
  }

  const users = state.users || [];
  const services = state.services || [];
  const ownerName = (id: string, type = 'user') => type === 'anonymous' ? "Anonymous (public)" : type === 'service' ? services.find(service => service.id === id)?.name || 'Deleted service' : users.find(user => user.id === id)?.username || 'Deleted user';

  const section = { p: 2, borderRadius: 'md', borderColor: 'divider', '& summary': { cursor: 'pointer', listStyle: 'none', fontWeight: 700, fontSize: '1rem' }, '& summary::-webkit-details-marker': { display: 'none' } } as const;

  return <Stack spacing={2.5} sx={{ pt: 2, maxWidth: 980, mx: 'auto' }}>
    {status && <Alert color={status.startsWith('Unable') ? 'danger' : 'success'}>{status}</Alert>}
    {!session.user && session.bootstrap && <Box component="form" onSubmit={event => void Bootstrap(event)}><Stack spacing={1.5}><Typography level="title-lg">Create first administrator</Typography><Typography level="body-sm">Use the configured admin token once to create a local account.</Typography><FormControl><FormLabel>Admin token</FormLabel><Input type="password" value={bootstrapToken} onChange={event => setBootstrapToken(event.target.value)} required /></FormControl><FormControl><FormLabel>Username</FormLabel><Input value={username} onChange={event => setUsername(event.target.value)} required /></FormControl><FormControl><FormLabel>Name</FormLabel><Input value={displayName} onChange={event => setDisplayName(event.target.value)} /></FormControl><FormControl><FormLabel>Password</FormLabel><Input type="password" value={password} onChange={event => setPassword(event.target.value)} required /></FormControl><Button type="submit">Create administrator</Button></Stack></Box>}
    {!session.user && !session.bootstrap && session.configured && <Box component="form" onSubmit={event => void Login(event)}><Stack spacing={1.5}><Typography level="title-lg">Sign in</Typography><FormControl><FormLabel>Username</FormLabel><Input value={username} onChange={event => setUsername(event.target.value)} required /></FormControl><FormControl><FormLabel>Password</FormLabel><Input type="password" value={password} onChange={event => setPassword(event.target.value)} required /></FormControl><Button type="submit">Sign in</Button></Stack></Box>}
    {!session.configured && <Typography color="neutral">Access is not configured. Set the admin token to create the first administrator.</Typography>}
    {session.user && <>
      <Stack direction="row" alignItems="center" spacing={1}><Box sx={{ flex: 1 }}><Typography level="title-lg">{session.user.name}</Typography><Typography level="body-sm">@{session.user.username}{session.admin ? ' · Instance admin' : ''}</Typography></Box><Button variant="outlined" color="neutral" onClick={() => void Logout()}>Sign out</Button></Stack>
      <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">Password</Typography><Box component="form" sx={{ mt: 2 }} onSubmit={event => void ChangePassword(event)}><Stack spacing={1}><Typography level="title-md">Change password</Typography><Input type="password" placeholder="Current password" aria-label="Current password" value={currentPassword} onChange={event => setCurrentPassword(event.target.value)} required /><Input type="password" placeholder="New password (12+ characters)" aria-label="New password" value={newPassword} onChange={event => setNewPassword(event.target.value)} required /><Button type="submit" sx={{ alignSelf: 'flex-start' }}>Change password</Button></Stack></Box></Sheet>
      <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">API keys</Typography><Stack spacing={2} sx={{ mt: 2 }}>
      {secret && <Alert color="warning"><Stack spacing={1}><Typography level="body-sm">Copy this key now. It will not appear again.</Typography><Box component="code" sx={{ overflowWrap: 'anywhere' }}>{secret}</Box><Button size="sm" onClick={() => void navigator.clipboard.writeText(secret)}>Copy key</Button></Stack></Alert>}
      <Box component="form" onSubmit={event => void IssueKey(event)}><Stack spacing={1}><FormControl><FormLabel>Key name</FormLabel><Input value={keyName} onChange={event => setKeyName(event.target.value)} required /></FormControl><FormControl><FormLabel>Expires (optional)</FormLabel><Input type="datetime-local" value={keyExpiry} onChange={event => setKeyExpiry(event.target.value)} /></FormControl><Button type="submit" sx={{ alignSelf: 'flex-start' }}>Issue key</Button></Stack></Box>
      <Stack spacing={0.75}>{state.keys.map(key => <Sheet key={key.id} variant="outlined" sx={{ p: 1, borderRadius: 'sm' }}><Stack direction="row" alignItems="center" spacing={1}><Box sx={{ flex: 1 }}><Typography level="title-sm">{key.name}</Typography><Typography level="body-xs">{key.ownerId === session.user?.id ? 'Personal' : ownerName(key.ownerId)}{key.expiresAt ? ` · Expires ${new Date(key.expiresAt).toLocaleDateString()}` : ''}</Typography></Box><Button size="sm" color="danger" variant="plain" onClick={() => void Submit(`/v1/access/keys/${key.id}`, 'DELETE', undefined, 'Key revoked.')}>Revoke</Button></Stack></Sheet>)}</Stack>
      </Stack></Sheet>
      <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">Namespace access</Typography><Stack spacing={2} sx={{ mt: 2 }}><Typography level="body-sm">{session.admin ? 'Instance admins can read and write every namespace.' : <>
          Reader: {session.readAuthRequired === false ? 'All namespaces (public reads)' : (session.readerNamespaces || []).join(', ') || 'No explicit reader grants'}<br />
          Writer (includes read): {session.writerNamespaces.join(', ') || 'No writer grants'}
        </>}</Typography>
      {session.admin && <>
        <Typography level="title-lg">Create namespace</Typography>
        <Stack direction="row" spacing={1}><Input aria-label="New namespace" placeholder="Namespace name" value={newNamespace} onChange={event => setNewNamespace(event.target.value)} sx={{ flex: 1 }} /><Button disabled={!namespacePattern.test(newNamespace) || newNamespace === 'cartographer-admin'} onClick={() => void CreateNamespace()}>Create namespace</Button></Stack>
        <Typography level="title-md">Known namespaces</Typography>
        {Object.keys(state.namespaces || {}).sort().map(name => <Sheet key={name} variant="outlined" sx={{ p: 1, borderRadius: 'sm' }}><Stack direction="row" alignItems="center"><Typography sx={{ flex: 1 }}>{name}</Typography><Button size="sm" color="danger" variant="plain" onClick={() => { if (confirm(`Delete namespace ${name}, its permissions and all its notes?`)) void Submit(`/v1/admin/namespaces/${encodeURIComponent(name)}`, 'DELETE', undefined, 'Namespace deleted.').then(ok => { if (ok) { setGrantChanges({}); onNamespaceChange(); } }); }}>Delete namespace</Button></Stack></Sheet>)}
      </>}
      </Stack></Sheet>
      {session.admin && <>
        <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">Service principals</Typography><Stack spacing={2} sx={{ mt: 2 }}>
          {serviceSecret && <Alert color="warning"><Stack spacing={1}><Typography level="body-sm">Copy this credential now. It will not appear again.</Typography><Box component="code" sx={{ overflowWrap: 'anywhere' }}>{serviceSecret}</Box><Button size="sm" onClick={() => void navigator.clipboard.writeText(serviceSecret)}>Copy credential</Button></Stack></Alert>}
          <Box component="form" onSubmit={event => void CreateService(event)}><Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}><Input placeholder="Service name" aria-label="New service name" value={serviceName} onChange={event => setServiceName(event.target.value)} required sx={{ flex: 1 }} /><Button type="submit">Create service</Button></Stack></Box>
          <Box component="form" onSubmit={event => void IssueServiceKey(event)}><Stack spacing={1}><FormControl><FormLabel>Service</FormLabel><select aria-label="Service credential owner" value={serviceKeyOwner} onChange={event => setServiceKeyOwner(event.target.value)} required><option value="">Choose service</option>{services.map(service => <option key={service.id} value={service.id}>{service.name}</option>)}</select></FormControl><Input placeholder="Credential name" aria-label="Service credential name" value={serviceKeyName} onChange={event => setServiceKeyName(event.target.value)} required /><Button type="submit" sx={{ alignSelf: 'flex-start' }}>Issue credential</Button></Stack></Box>
          <Stack spacing={0.75}>{services.map(service => <Sheet key={service.id} variant="outlined" sx={{ p: 1, borderRadius: 'sm' }}><Stack direction="row" alignItems="center"><Typography sx={{ flex: 1 }}>{service.name}</Typography><Button size="sm" color="danger" variant="plain" onClick={() => void Submit(`/v1/access/services/${service.id}`, 'DELETE', undefined, 'Service deleted.')}>Delete</Button></Stack></Sheet>)}</Stack>
        </Stack></Sheet>
        <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">Users</Typography><Stack spacing={2} sx={{ mt: 2 }}>
        <Sheet component="details" variant="soft" sx={{ p: 2, borderRadius: 'sm' }}><Typography component="summary" level="title-md" sx={{ cursor: 'pointer' }}>Create user</Typography><Box component="form" onSubmit={event => void CreateUser(event)} sx={{ mt: 2 }}><Stack spacing={1}><Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}><Input placeholder="Username" aria-label="New username" value={username} onChange={event => setUsername(event.target.value)} required sx={{ flex: 1 }} /><Input placeholder="Name" aria-label="New user name" value={displayName} onChange={event => setDisplayName(event.target.value)} sx={{ flex: 1 }} /></Stack><Input type="email" placeholder="Email (optional)" aria-label="New user email" value={email} onChange={event => setEmail(event.target.value)} /><Input type="password" placeholder="Initial password (12+ characters)" aria-label="Initial password" value={password} onChange={event => setPassword(event.target.value)} required /><FormControl><FormLabel>Password expires (optional)</FormLabel><Input type="datetime-local" value={temporaryUntil} onChange={event => setTemporaryUntil(event.target.value)} /></FormControl><Checkbox label="Instance admin" checked={createAdmin} onChange={event => setCreateAdmin(event.target.checked)} /><Button type="submit" sx={{ alignSelf: 'flex-start' }}>Create user</Button></Stack></Box></Sheet>
        <Divider />
        <Typography level="title-md">Manage users</Typography>
        <Stack spacing={1.5}>{users.map(user => <Sheet key={user.id} variant="outlined" sx={{ p: 2, borderRadius: 'sm' }}><Stack direction={{ xs: 'column', sm: 'row' }} alignItems={{ sm: 'center' }} spacing={1}><Box sx={{ flex: 1 }}><Typography level="title-sm">{user.name} (@{user.username})</Typography><Typography level="body-xs">{user.admin ? 'Instance admin' : 'User'}{user.passwordExpiresAt ? ` · Password expires ${new Date(user.passwordExpiresAt).toLocaleString()}` : ''}</Typography></Box><Button size="sm" variant="outlined" onClick={() => void Submit(`/v1/access/users/${user.id}`, 'PATCH', { name: user.name, email: user.email || '', admin: !user.admin }, user.admin ? 'Admin role removed.' : 'Admin role added.')}>{user.admin ? 'Demote' : 'Promote'}</Button><Button size="sm" variant="outlined" onClick={() => { setEditFor(user.id); setEditName(user.name); setEditEmail(user.email || ""); }}>Edit</Button><Button size="sm" variant="outlined" onClick={() => setResetFor(user.id)}>Reset password</Button><Button size="sm" variant="outlined" onClick={() => { if (confirm(`Revoke all API keys for ${user.username}?`)) void Submit(`/v1/access/users/${user.id}/keys`, 'DELETE', undefined, 'Keys revoked.'); }}>Revoke keys</Button><Button size="sm" color="danger" variant="plain" onClick={() => { if (confirm(`Delete ${user.username}?`)) void Submit(`/v1/access/users/${user.id}`, 'DELETE', undefined, 'User deleted.'); }}>Delete</Button></Stack>{editFor === user.id && <Box component="form" onSubmit={event => void EditUser(event, user)} sx={{ mt: 1 }}><Stack spacing={1}><Input aria-label={`Name for ${user.username}`} value={editName} onChange={event => setEditName(event.target.value)} /><Input type="email" aria-label={`Email for ${user.username}`} value={editEmail} onChange={event => setEditEmail(event.target.value)} /><Button type="submit" size="sm">Save user</Button></Stack></Box>}{resetFor === user.id && <Box component="form" onSubmit={event => { event.preventDefault(); void Submit(`/v1/access/users/${user.id}/password`, 'POST', { password: resetPassword, passwordExpiresAt: Expiry(resetUntil) }, 'Password reset.').then(ok => { if (ok) { setResetFor(''); setResetPassword(''); setResetUntil(''); } }); }} sx={{ mt: 1 }}><Stack spacing={1}><Input type="password" placeholder="New password (12+ characters)" aria-label={`New password for ${user.username}`} value={resetPassword} onChange={event => setResetPassword(event.target.value)} required /><FormControl><FormLabel>Expires (optional)</FormLabel><Input type="datetime-local" value={resetUntil} onChange={event => setResetUntil(event.target.value)} /></FormControl><Button type="submit" size="sm">Save new password</Button></Stack></Box>}</Sheet>)}</Stack>
        </Stack></Sheet>
        <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">Namespace grants</Typography><Stack spacing={2} sx={{ mt: 2 }}>
        <Box component="form" onSubmit={event => void SaveGrants(event)}>
          <Stack spacing={1}>
            <FormControl><FormLabel>User, service or anonymous</FormLabel><select aria-label="Grant owner" value={grantOwner} disabled={savingGrants} onChange={event => { setGrantOwner(event.target.value); setGrantChanges({}); }} required><option value="">Choose owner</option><option value="anonymous:anonymous">Anonymous (public read access)</option><optgroup label="Users">{users.filter(user => !user.admin).map(user => <option key={user.id} value={`user:${user.id}`}>{user.username}</option>)}</optgroup><optgroup label="Services">{services.map(service => <option key={service.id} value={`service:${service.id}`}>{service.name}</option>)}</optgroup></select></FormControl>
            <Typography level="body-sm">Select the namespaces this principal can access. Writer includes read access. Administrators already have full access.</Typography>
            {grantOwner === "anonymous:anonymous" && <Alert color="warning">Checked namespaces become readable without signing in. Anonymous callers cannot write.</Alert>}
            {grantOwner && (Object.keys(state.namespaces || {}).length ? <Box component="table" sx={{ width: '100%', borderCollapse: 'collapse', '& th, & td': { textAlign: 'left', p: 1, borderBottom: '1px solid', borderColor: 'divider' } }}>
              <thead><tr><th>Namespace</th><th>Reader</th>{grantOwner !== 'anonymous:anonymous' && <th>Writer</th>}</tr></thead>
              <tbody>{Object.keys(state.namespaces || {}).sort().map(name => {
                const role = grantChanges[name] ?? ExistingPermission(name);
                return <tr key={name}><td>{name}</td><td><Checkbox slotProps={{ input: { 'aria-label': `Reader access to ${name}` } }} checked={role !== 'none'} disabled={savingGrants || role === 'writer'} onChange={event => ChangePermission(name, event.target.checked ? 'reader' : 'none')} /></td>{grantOwner !== 'anonymous:anonymous' && <td><Checkbox slotProps={{ input: { 'aria-label': `Writer access to ${name}` } }} checked={role === 'writer'} disabled={savingGrants} onChange={event => ChangePermission(name, event.target.checked ? 'writer' : 'reader')} /></td>}</tr>;
              })}</tbody>
            </Box> : <Typography level="body-sm">Create a namespace in Namespace access first.</Typography>)}
            <Button type="submit" disabled={savingGrants || !grantOwner || !Object.keys(grantChanges).length} sx={{ alignSelf: 'flex-start' }}>Save permissions</Button>
          </Stack>
        </Box>
        </Stack></Sheet>
        <Sheet component="details" variant="outlined" sx={section}><Typography component="summary">Recent access activity</Typography><Stack spacing={0.5} sx={{ mt: 1 }}>{(state.audit || []).slice().reverse().map(event => <Typography key={event.id} level="body-sm">{new Date(event.time).toLocaleString()} · {event.actorName} · {event.operation}{event.namespace ? ` · ${event.namespace}` : ''}</Typography>)}</Stack></Sheet>
      </>}
    </>}
  </Stack>;
}
