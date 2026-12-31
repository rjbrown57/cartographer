import React, { useEffect, useRef, useState } from 'react';
import { Alert, Box, Button, Sheet, Stack, Typography } from '@mui/joy';
import { invalidateCache, setPrivateReadMode } from '../components/cache.js';
import { AccessPanel } from './AccessPanel.js';
import { AuthenticationLostEvent, GetAdminSession, RequestJSON, ReadPermissionChangedEvent, SessionChangedEvent, SessionStorageKey, type AdminSession } from './api.js';
import { JoyShell } from './JoyShell.js';

// The data views only mount after a current session or explicit public-read policy
// is confirmed. Unmounting clears rendered notes, dialogs and editor state.
export function ReadGate({ children, showSignOut = false }: { children: React.ReactNode; showSignOut?: boolean }): React.JSX.Element {
  const [session, setSession] = useState<AdminSession | null>(null);
  const [error, setError] = useState('');
  const [showLogin, setShowLogin] = useState(false);
  const generation = useRef(0);
  const current = useRef<AdminSession | null>(null);

  function Accept(next: AdminSession): void {
    const previous = current.current;
    if (previous?.user?.id !== next.user?.id) invalidateCache();
    setPrivateReadMode(next.readAuthRequired !== false);
    current.current = next;
    if (next.user) setShowLogin(false);
    setSession(next);
    setError('');
  }

  async function Refresh(): Promise<void> {
    const sequence = ++generation.current;
    try {
      const next = await GetAdminSession();
      if (sequence === generation.current) Accept(next);
    } catch {
      if (sequence !== generation.current) return;
      invalidateCache();
      current.current = null;
      setSession(null);
      setError('Unable to check access. Try again.');
    }
  }

  function Lock(): void {
    ++generation.current;
    invalidateCache();
    if (current.current?.readAuthRequired !== false) {
      if (!current.current?.user && current.current?.anonymousReadAvailable) setShowLogin(true);
      current.current = null;
      setSession(null);
    }
    void Refresh();
  }

  useEffect(() => {
    void Refresh();
    const changed = (event: Event) => {
      ++generation.current;
      Accept((event as CustomEvent<AdminSession>).detail);
    };
    const storage = (event: StorageEvent) => { if (event.key === SessionStorageKey) Lock(); };
    const visible = () => { if (document.visibilityState === 'visible') void Refresh(); };
    window.addEventListener(SessionChangedEvent, changed);
    window.addEventListener(AuthenticationLostEvent, Lock);
    const permissions = () => void Refresh();
    window.addEventListener(ReadPermissionChangedEvent, permissions);
    window.addEventListener('storage', storage);
    window.addEventListener('focus', visible);
    window.addEventListener('pageshow', visible);
    document.addEventListener('visibilitychange', visible);
    const timer = window.setInterval(Refresh, 30_000);
    return () => {
      ++generation.current;
      window.clearInterval(timer);
      window.removeEventListener(SessionChangedEvent, changed);
      window.removeEventListener(AuthenticationLostEvent, Lock);
      window.removeEventListener(ReadPermissionChangedEvent, permissions);
      window.removeEventListener('storage', storage);
      window.removeEventListener('focus', visible);
      window.removeEventListener('pageshow', visible);
      document.removeEventListener('visibilitychange', visible);
    };
  }, []);

  if (!session || (!session.user && ((session.readAuthRequired !== false && !session.anonymousReadAvailable) || showLogin))) {
    return <JoyShell><Box sx={{ minHeight: '100vh', display: 'grid', placeItems: 'center', p: 2 }}>
      <Sheet variant="outlined" sx={{ width: '100%', maxWidth: 440, borderRadius: 'lg', p: 3 }}>
        <Typography level="h2"><i className="bi bi-compass" /> Cartographer</Typography>
        {session ? <><AccessPanel session={session} onSessionChange={Accept} onNamespaceChange={() => {}} />{session.anonymousReadAvailable && <Button component="a" href="/" variant="plain" sx={{ mt: 1 }}>Browse public namespaces</Button>}</> :
          error ? <Stack spacing={1} sx={{ mt: 2 }}><Alert color="danger">{error}</Alert><Button onClick={() => void Refresh()}>Retry</Button></Stack> :
            <Typography level="body-sm" sx={{ mt: 2 }}>Checking access…</Typography>}
      </Sheet>
    </Box></JoyShell>;
  }

  // A changed namespace grant or administrator role invalidates all rendered
  // private data, including an open note, its editor autocomplete and dialogs.
  const scope = JSON.stringify(session.admin ? [session.user?.id, true] : [session.user?.id, false, session.readerNamespaces || [], session.publicReaderNamespaces || [], session.writerNamespaces]);
  return <React.Fragment key={session.readAuthRequired !== false ? scope : 'public'}>
    {showSignOut && !session.user && <JoyShell><Box sx={{ display: "flex", justifyContent: "flex-end", p: 0.5 }}><Button size="sm" variant="plain" onClick={() => setShowLogin(true)}>Sign in</Button></Box></JoyShell>}
    {showSignOut && session.user && <JoyShell><Box sx={{ display: 'flex', justifyContent: 'flex-end', p: 0.5 }}><Button size="sm" variant="plain" onClick={() => {
      void RequestJSON<AdminSession>('/v1/access/session', { method: 'DELETE' }).catch(() => setError('Unable to sign out.'));
    }}>Sign out</Button>{error && <Alert color="danger">{error}</Alert>}</Box></JoyShell>}
    {children}
  </React.Fragment>;
}
