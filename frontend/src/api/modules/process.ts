import http from '@/api';
import { Process } from '../interface/process';

export const stopProcess = (req: Process.StopReq, node?: string, fleetNodeId?: string) => {
    return http.post<any>(`/process/stop`, req, undefined,
        node ? { CurrentNode: node, ...(fleetNodeId ? { 'X-Fleet-Node-ID': fleetNodeId } : {}) } : undefined);
};

export const getProcessByID = (pid: number) => {
    return http.get<Process.PsProcessData>(`/process/${pid}`);
};

export const getListeningProcess = () => {
    return http.post<Process.ListeningProcess[]>(`/process/listening`);
};

export const getProcessSnapshot = (req: object, node: string, signal?: AbortSignal, fleetNodeId?: string) =>
    http.postWithConfig<any[]>('/process/snapshot', req, {
        headers: { CurrentNode: node, ...(fleetNodeId ? { 'X-Fleet-Node-ID': fleetNodeId } : {}) },
        signal, timeout: 15000, errorMessageMode: 'manual',
    });
