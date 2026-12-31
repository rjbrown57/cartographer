import type { NoteData } from '../shared/types.js';

export type NotesResponse = { response?: { notes?: NoteData[] } };
export type NamespaceResponse = { response?: { msg?: string[] } };
export type AccessUser = { id: string; username: string; name: string; email?: string; admin: boolean; passwordExpiresAt?: string };
export type AdminSession = { readAuthRequired: boolean; anonymousReadAvailable?: boolean; publicReaderNamespaces?: string[]; admin: boolean; configured: boolean; bootstrap: boolean; user?: AccessUser; readerNamespaces?: string[]; writerNamespaces: string[]; canCreateNamespace: boolean; canManageTemplates: boolean };
export const EmptyAdminSession: AdminSession = { readAuthRequired: true, admin: false, configured: false, bootstrap: false, readerNamespaces: [], writerNamespaces: [], canCreateNamespace: false, canManageTemplates: false };

export const SessionChangedEvent = 'cartographer:session-changed';
export const AuthenticationLostEvent = 'cartographer:authentication-lost';
export const ReadPermissionChangedEvent = "cartographer:read-permission-changed";
export const SessionStorageKey = 'cartographer_session_changed';

// RequestJSON makes same-origin API requests and reports HTTP failures.
export async function RequestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (init?.method && !['GET', 'HEAD'].includes(init.method.toUpperCase())) headers.set('X-Cartographer-Request', '1');
  const response = await fetch(path, { credentials: 'same-origin', ...init, headers });
  if (!response.ok) {
    if (response.status === 403 && (path.startsWith('/v1/get?') || path.startsWith('/v1/get/'))) {
      window.dispatchEvent(new window.Event(ReadPermissionChangedEvent));
    }
    if (response.status === 401 && path !== '/v1/access/bootstrap' && !(path === '/v1/access/session' && init?.method === 'POST')) {
      window.dispatchEvent(new window.Event(AuthenticationLostEvent));
    }
    throw new Error(`Request failed (${response.status})`);
  }
  const data = await response.json() as T;
  if ((path === '/v1/access/session' && ['POST', 'DELETE'].includes(init?.method || '')) || path === '/v1/access/bootstrap') {
    window.dispatchEvent(new window.CustomEvent(SessionChangedEvent, { detail: data }));
    try { localStorage.setItem(SessionStorageKey, String(Date.now())); } catch { /* Session is stored in the cookie. */ }
  }
  return data;
}

// GetNotes returns notes from the existing response envelope.
export async function GetNotes(namespace: string, filters: URLSearchParams = new URLSearchParams()): Promise<NoteData[]> {
  const query = new URLSearchParams(filters);
  query.set('namespace', namespace);
  const payload = await RequestJSON<NotesResponse>(`/v1/get?${query}`);
  return payload.response?.notes ?? [];
}

// GetNamespaces returns the names from the existing response envelope.
export async function GetNamespaces(): Promise<string[]> {
  const payload = await RequestJSON<NamespaceResponse>('/v1/get/namespaces');
  return payload.response?.msg ?? [];
}

// GetAdminSession reports the current same-origin user and namespace permissions.
export async function GetAdminSession(): Promise<AdminSession> {
  return RequestJSON<AdminSession>('/v1/admin/session');
}

// GetNamespaceWritePermission asks the server to evaluate the namespace grant against the current explicit grants.
export async function GetNamespaceWritePermission(namespace: string): Promise<boolean> {
  const payload = await RequestJSON<{ canWrite: boolean }>(`/v1/access/can-write?${new URLSearchParams({ namespace })}`);
  return payload.canWrite;
}
