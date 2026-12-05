import http from '@/api';

export interface FleetNode {
    id: string;
    name: string;
    displayName: string;
    endpoint: string;
    state: string;
    connectivity: string;
    group: string;
    remark: string;
    csrFingerprint: string;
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
    connectivity: string;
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
export const fleetNodes = (after = '') => http.get<FleetNode[]>(prefix + '/nodes', { limit: 100, after }, cfg);
export const fleetHealth = (id: string) => http.get<FleetHealth>(nodePath(id) + '/health', {}, cfg);
export const fleetContainers = (id: string) => http.get<FleetContainer[]>(nodePath(id) + '/docker/containers', {}, cfg);
export const fleetOperations = (id: string) => http.get<FleetOperation[]>(nodePath(id) + '/operations', {}, cfg);
export const fleetDelete = (id: string) => http.delete<void>(nodePath(id), {}, cfg);
export const fleetPatch = (id: string, body: object) => http.patch<void>(nodePath(id), body, cfg);
export const fleetPost = <T>(id: string, action: string, body: object = {}) =>
    http.postWithConfig<T>(nodePath(id) + '/' + action, body, { ...cfg, timeout: 45000 });
export const fleetInvite = (name: string, endpoint: string) =>
    http.postWithConfig<{ token: string }>(prefix + '/enrollments', { name, endpoint, expiresInSeconds: 600 }, cfg);
export const fleetConsume = (token: string, csr: string) =>
    http.postWithConfig<FleetNode>(prefix + '/enrollments/consume', { token, csr }, cfg);
