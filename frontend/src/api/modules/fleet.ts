import http from '@/api';

export interface FleetNode {
    id: string;
    invitationId: string;
    name: string;
    displayName: string;
    endpoint: string;
    state: 'pending' | 'approved' | 'disabled' | 'revoked' | string;
    connectivity: 'online' | 'stale' | 'unreachable' | 'unconfigured' | 'unknown' | string;
    group: string;
    remark: string;
    csrFingerprint: string;
    createdAt: string;
    updatedAt: string;
    approvedBy?: string;
    approvedAt?: string;
    revokedBy?: string;
    revokedAt?: string;
    lastProbeAt?: string;
    lastSeenAt?: string;
    probeLatencyMs: number;
}

export interface FleetNodeQuery {
    after?: string;
    limit?: number;
    state?: string;
    group?: string;
    q?: string;
    connectivity?: string;
}

export interface FleetNodeSummary {
    total: number;
    pending: number;
    approved: number;
    disabled: number;
    revoked: number;
    online: number;
    stale: number;
    unreachable: number;
    unconfigured: number;
    unknown: number;
}

export interface FleetInvitation {
    id: string;
    name: string;
    endpoint: string;
    createdBy: string;
    createdAt: string;
    expiresAt: string;
    consumedAt?: string;
    revokedAt?: string;
}

export interface FleetCertificate {
    certificate: string;
    ca: string;
    controlPlaneId: string;
    fingerprint: string;
    notAfter: string;
}

export interface FleetContainer {
    id: string;
    names: string[];
    image: string;
    state: string;
    status: string;
}
export type FleetAction = 'start' | 'stop' | 'restart';
export interface FleetOperation {
    id: string;
    nodeId: string;
    containerId: string;
    actor: string;
    action: string;
    state: string;
    createdAt: string;
}
export interface FleetHealth {
    nodeId: string;
    connectivity: string;
    lastProbeAt?: string;
    lastSeenAt?: string;
    latencyMs: number;
    health?: {
        hostname: string;
        cpus: number;
        arch: string;
        capabilities?: string[];
        resources?: {
            cpuPercent?: number;
            memoryTotal: number;
            memoryAvailable: number;
            rootDiskTotal: number;
            rootDiskFree: number;
        };
    };
}

const prefix = '/core/fleet';
const cfg = { headers: { CurrentNode: 'local' }, errorMessageMode: 'manual' as const };
const nodePath = (id: string) => prefix + '/nodes/' + encodeURIComponent(id);

export const fleetSummary = () => http.get<FleetNodeSummary>(prefix + '/summary', {}, cfg);
export const fleetGroups = () => http.get<string[]>(prefix + '/groups', {}, cfg);
export const fleetNodes = (params: FleetNodeQuery = {}) =>
    http.get<FleetNode[]>(prefix + '/nodes', { limit: 50, ...params }, cfg);
export const fleetNodeDetail = (id: string) => http.get<FleetNode>(nodePath(id), {}, cfg);
export const fleetHealth = (id: string) => http.get<FleetHealth>(nodePath(id) + '/health', {}, cfg);
export const fleetCertificate = (id: string) => http.get<FleetCertificate>(nodePath(id) + '/certificate', {}, cfg);
export const fleetInvitations = (after = '') =>
    http.get<FleetInvitation[]>(prefix + '/enrollments', { limit: 50, after }, cfg);
export const fleetRevokeInvitation = (id: string) =>
    http.postWithConfig<void>(prefix + '/enrollments/' + encodeURIComponent(id) + '/revoke', {}, cfg);
export const fleetContainers = (id: string) => http.get<FleetContainer[]>(nodePath(id) + '/docker/containers', {}, cfg);
export const fleetOperations = (id: string) => http.get<FleetOperation[]>(nodePath(id) + '/operations', {}, cfg);
export const fleetDelete = (id: string) => http.delete<void>(nodePath(id), {}, cfg);
export const fleetPatch = (id: string, body: object) => http.patch<void>(nodePath(id), body, cfg);
export const fleetPost = <T>(id: string, action: string, body: object = {}) =>
    http.postWithConfig<T>(nodePath(id) + '/' + action, body, { ...cfg, timeout: 45000 });
export const fleetInvite = (name: string, endpoint: string) =>
    http.postWithConfig<{ invitation: FleetInvitation; token: string }>(
        prefix + '/enrollments',
        { name, endpoint, expiresInSeconds: 600 },
        cfg,
    );
export const fleetConsume = (token: string, csr: string) =>
    http.postWithConfig<FleetNode>(prefix + '/enrollments/consume', { token, csr }, cfg);

export type FleetBatchAction = 'enable' | 'disable' | 'revoke' | 'group';
export interface FleetBatchResult {
    id: string;
    state: 'confirmed' | 'rejected' | 'unknown' | 'not_attempted';
    code?: string;
}
export const fleetBatch = (ids: string[], action: FleetBatchAction, group?: string) =>
    http.postWithConfig<FleetBatchResult[]>(prefix + '/batch', { ids, action, ...(action === 'group' ? { group } : {}) }, { ...cfg, timeout: 45000 });
