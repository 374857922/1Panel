import http from '@/api';
import { HostNetwork } from '@/api/interface/host-network';
import { GlobalStore } from '@/store';

function changeNetwork(kind: 'address' | 'routes', remove: boolean, params: HostNetwork.AddressChange | HostNetwork.RouteChange, node: string) {
    const store = GlobalStore();
    if (!store.isXpackOrEE && node !== 'local') {
        if (node !== store.currentNode || !store.currentFleetNodeID) return Promise.reject(new Error('请重新选择远程节点'));
        return http.postWithConfig('/core/fleet/nodes/' + encodeURIComponent(store.currentFleetNodeID) + '/network/change',
            { kind, remove, change: params }, { headers: { CurrentNode: 'local' }, timeout: 180000 });
    }
    return http.post('/hosts/network/' + kind + (remove ? '/del' : ''), params, undefined, { CurrentNode: node });
}

export const getHostNetworkOverview = (node: string, signal?: AbortSignal) =>
    http.get<HostNetwork.Overview>('/hosts/network', {}, { headers: { CurrentNode: node }, signal });
export const addHostNetworkAddress = (params: HostNetwork.AddressChange, node: string) =>
    changeNetwork('address', false, params, node);
export const deleteHostNetworkAddress = (params: HostNetwork.AddressChange, node: string) =>
    changeNetwork('address', true, params, node);
export const addHostNetworkRoute = (params: HostNetwork.RouteChange, node: string) =>
    changeNetwork('routes', false, params, node);
export const deleteHostNetworkRoute = (params: HostNetwork.RouteChange, node: string) =>
    changeNetwork('routes', true, params, node);
export const checkHostNetworkRoute = (params: HostNetwork.Route, node: string, signal?: AbortSignal) =>
    http.postWithConfig<HostNetwork.Reachability>('/hosts/network/routes/check', params, {
        headers: { CurrentNode: node },
        signal,
    });
export const checkHostNetworkRoutes = (routes: HostNetwork.Route[], node: string, signal?: AbortSignal) =>
    http.postWithConfig<HostNetwork.Reachability[]>(
        '/hosts/network/routes/check/batch',
        { routes },
        {
            headers: { CurrentNode: node },
            signal,
            timeout: 120000,
        },
    );
