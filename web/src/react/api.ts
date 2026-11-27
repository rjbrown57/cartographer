import type { NoteData } from '../shared/types.js';

export type NotesResponse = { response?: { notes?: NoteData[] } };
export type NamespaceResponse = { response?: { msg?: string[] } };
export type AccessUser = { id: string; username: string; name: string; email?: string; admin: boolean; passwordExpiresAt?: string };
export type AdminSession = { admin: boolean; configured: boolean; bootstrap: boolean; user?: AccessUser; writerNamespaces: string[]; writerPatterns: string[]; canCreateNamespace: boolean; canManageTemplates: boolean };
export const EmptyAdminSession: AdminSession = { admin: false, configured: false, bootstrap: false, writerNamespaces: [], writerPatterns: [], canCreateNamespace: false, canManageTemplates: false };

// CanWriteNamespace mirrors the server's full regular-expression grant matching for controls.
export function CanWriteNamespace(session: AdminSession, namespace: string): boolean {
  if (session.admin || session.writerNamespaces.includes(namespace)) return true;
  return (session.writerPatterns || []).some(pattern => {
    try { return new RegExp(`^(?:${pattern})$`).test(namespace); }
    catch { return false; }
  });
}

// RequestJSON makes same-origin API requests and reports HTTP failures.
export async function RequestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (init?.method && !['GET', 'HEAD'].includes(init.method.toUpperCase())) headers.set('X-Cartographer-Request', '1');
  const response = await fetch(path, { credentials: 'same-origin', ...init, headers });
  if (!response.ok) {
    throw new Error(`Request failed (${response.status})`);
  }
  return response.json() as Promise<T>;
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
