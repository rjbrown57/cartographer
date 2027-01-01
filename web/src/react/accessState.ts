import type { AccessUser } from './api.js';

export type Grant = { ownerType: 'user' | 'service' | 'anonymous'; ownerId: string; namespace: string; role?: "reader" | "writer" };
export type Key = { id: string; ownerType: string; ownerId: string; name: string; createdAt: string; expiresAt?: string };
export type Service = { id: string; name: string; createdAt: string; disabled?: boolean };
export type Audit = { id: string; time: string; actorName: string; operation: string; namespace?: string; target?: string };
export type AccessState = { users?: AccessUser[]; services?: Service[]; grants: Grant[]; keys: Key[]; namespaces?: Record<string, { name: string; creatorId: string }>; audit?: Audit[] };
export type Permission = "none" | "reader" | "writer";
export const emptyState: AccessState = { grants: [], keys: [] };
