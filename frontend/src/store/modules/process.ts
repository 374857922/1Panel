import { bindSearchState } from '@/utils/search-reset';
import { panelCacheKey } from '@/utils/panel-cache';
import { defineStore } from 'pinia';
import { ref, reactive, toRef } from 'vue';
import { MsgError } from '@/utils/message';
import { checkStreamAuth } from '@/utils/stream-auth';
import { getProcessSnapshot } from '@/api/modules/process';
import GlobalStore from '@/store/modules/global';

export interface PsSearch {
    type: 'ps';
    pid: number | undefined;
    username: string;
    name: string;
}

export interface NetSearch {
    type: 'net';
    processID: number | undefined;
    processName: string;
    port: number | undefined;
}

export const ProcessStore = defineStore('ProcessStore', () => {
    let websocket: WebSocket | null = null;
    let pollingTimer: ReturnType<typeof setInterval> | null = null;
    let disconnectTimer: ReturnType<typeof setTimeout> | null = null;
    let initWebSocketToken = 0;
    let connectedNode = '';
    let connectedFleetID = '';
    let snapshotController: AbortController | undefined;
    let snapshotErrorShown = false;
    const useSnapshot = () => !!connectedNode && connectedNode !== 'local' && !GlobalStore().isXpackOrEE;

    let connectionRefCount = 0;

    const isConnected = ref(false);
    const isConnecting = ref(false);

    const psData = ref<any[]>([]);
    const psLoading = ref(false);
    const psSearch = reactive<PsSearch>({
        type: 'ps',
        pid: undefined,
        username: '',
        name: '',
    });

    const netData = ref<any[]>([]);
    const netLoading = ref(false);
    const netSearch = reactive<NetSearch>({
        type: 'net',
        processID: undefined,
        processName: '',
        port: undefined,
    });

    const searchState = bindSearchState(() => panelCacheKey('host/process'), {
        pid: toRef(psSearch, 'pid'),
        name: toRef(psSearch, 'name'),
        username: toRef(psSearch, 'username'),

        processID: toRef(netSearch, 'processID'),
        processName: toRef(netSearch, 'processName'),
        port: toRef(netSearch, 'port'),
    });

    let pendingRequestType: 'ps' | 'net' | null = null;

    let queuedRequestType: 'ps' | 'net' | null = null;

    const isPsFetching = ref(false);
    const isNetFetching = ref(false);

    const activePollingType = ref<'ps' | 'net' | null>(null);

    const isWsOpen = () => {
        return useSnapshot() ? isConnected.value : websocket && websocket.readyState === WebSocket.OPEN;
    };

    const onOpen = () => {
        isConnected.value = true;
        isConnecting.value = false;
    };

    const doSendMessage = (type: 'ps' | 'net') => {
        if (useSnapshot()) {
            void fetchSnapshot(type);
            return;
        }
        pendingRequestType = type;

        if (type === 'ps') {
            isPsFetching.value = true;
            psLoading.value = psData.value.length === 0;

            const searchParams = { ...psSearch };
            if (typeof searchParams.pid === 'string') {
                searchParams.pid = Number(searchParams.pid);
            }
            websocket!.send(JSON.stringify(searchParams));
        } else {
            isNetFetching.value = true;
            netLoading.value = netData.value.length === 0;

            const searchParams = { ...netSearch };
            if (typeof searchParams.processID === 'string') {
                searchParams.processID = Number(searchParams.processID);
            }
            if (typeof searchParams.port === 'string') {
                searchParams.port = Number(searchParams.port);
            }
            websocket!.send(JSON.stringify(searchParams));
        }
    };

    const fetchSnapshot = async (type: 'ps' | 'net') => {
        if (snapshotController) { queuedRequestType = type; return; }
        const node = connectedNode;
        const fleetID = connectedFleetID;
        const controller = new AbortController();
        snapshotController = controller;
        pendingRequestType = type;
        const loading = type === 'ps' ? psLoading : netLoading;
        const fetching = type === 'ps' ? isPsFetching : isNetFetching;
        const rows = type === 'ps' ? psData : netData;
        loading.value = rows.value.length === 0;
        fetching.value = true;
        const params = type === 'ps' ? { ...psSearch, pid: Number(psSearch.pid) || undefined } :
            { ...netSearch, processID: Number(netSearch.processID) || undefined, port: Number(netSearch.port) || undefined };
        try {
            const res = await getProcessSnapshot(params, node, controller.signal, fleetID);
            if (snapshotController === controller && connectedNode === node && connectedFleetID === fleetID && activePollingType.value === type) {
                rows.value = Array.isArray(res.data) ? res.data : [];
                snapshotErrorShown = false;
            }
        } catch {
            if (snapshotController === controller && connectedNode === node && connectedFleetID === fleetID) {
                rows.value = [];
                if (!controller.signal.aborted && !snapshotErrorShown) {
                    snapshotErrorShown = true;
                    MsgError('远程进程数据读取失败，请检查节点连接和 Agent 版本。');
                }
            }
        } finally {
            if (snapshotController === controller) {
                snapshotController = undefined;
                pendingRequestType = null;
                fetching.value = false;
                loading.value = false;
                const queued = queuedRequestType;
                queuedRequestType = null;
                if (queued && activePollingType.value === queued && connectedNode === node && connectedFleetID === fleetID) void fetchSnapshot(queued);
            }
        }
    };

    const onMessage = (event: MessageEvent) => {
        try {
            const data = JSON.parse(event.data);
            const responseType = pendingRequestType;

            if (pendingRequestType === 'ps') {
                isPsFetching.value = false;
            } else if (pendingRequestType === 'net') {
                isNetFetching.value = false;
            }
            pendingRequestType = null;

            if (responseType === activePollingType.value) {
                if (responseType === 'ps') {
                    psData.value = data || [];
                    psLoading.value = false;
                } else if (responseType === 'net') {
                    netData.value = data || [];
                    netLoading.value = false;
                }
            }

            if (queuedRequestType && isWsOpen()) {
                const typeToSend = queuedRequestType;
                queuedRequestType = null;
                doSendMessage(typeToSend);
            }
        } catch (e) {
            console.error('Failed to parse WebSocket message:', e);
        }
    };

    const onError = () => {
        console.error('WebSocket error');
    };

    const onClose = () => {
        isConnected.value = false;
        isConnecting.value = false;
        websocket = null;
    };

    const initWebSocket = async (currentNode: string) => {
        if (websocket || isConnecting.value) {
            return;
        }

        const token = ++initWebSocketToken;
        isConnecting.value = true;

        const href = window.location.href;
        const protocol = href.split('//')[0] === 'http:' ? 'ws' : 'wss';
        const ipLocal = href.split('//')[1].split('/')[0];

        const url = `${protocol}://${ipLocal}/api/v2/process/ws?operateNode=${currentNode}`;
        const authError = await checkStreamAuth(url, currentNode);
        if (token !== initWebSocketToken || connectionRefCount === 0) {
            if (token === initWebSocketToken) {
                isConnecting.value = false;
            }
            return;
        }
        if (authError) {
            MsgError(authError);
            isConnecting.value = false;
            return;
        }
        const socket = new WebSocket(url);
        websocket = socket;
        socket.onopen = () => { if (websocket === socket) onOpen(); };
        socket.onmessage = event => { if (websocket === socket) onMessage(event); };
        socket.onerror = () => { if (websocket === socket) onError(); };
        socket.onclose = () => { if (websocket === socket) onClose(); };
    };

    const closeWebSocket = () => {
        initWebSocketToken++;
        stopPolling();
        snapshotController?.abort();
        snapshotController = undefined;
        snapshotErrorShown = false;
        pendingRequestType = null;
        queuedRequestType = null;
        isPsFetching.value = false;
        isNetFetching.value = false;
        psLoading.value = false;
        netLoading.value = false;

        if (websocket) {
            websocket.close();
            websocket = null;
        }

        isConnected.value = false;
        isConnecting.value = false;
    };

    const connect = (currentNode: string) => {
        if (disconnectTimer) {
            clearTimeout(disconnectTimer);
            disconnectTimer = null;
        }

        const store = GlobalStore();
        const fleetID = !store.isXpackOrEE && currentNode !== 'local' ? store.currentFleetNodeID : '';
        if (connectedNode !== currentNode || connectedFleetID !== fleetID) {
            closeWebSocket();
            psData.value = [];
            netData.value = [];
            connectedNode = currentNode;
            connectedFleetID = fleetID;
        }
        connectionRefCount++;
        if (useSnapshot()) {
            isConnected.value = true;
            return;
        }
        if (!websocket && !isConnecting.value) {
            initWebSocket(currentNode);
        }
    };

    const disconnect = () => {
        connectionRefCount = Math.max(0, connectionRefCount - 1);

        if (connectionRefCount === 0) {
            disconnectTimer = setTimeout(() => {
                if (connectionRefCount === 0) {
                    closeWebSocket();
                    psData.value = [];
                    netData.value = [];
                    connectedNode = '';
                    connectedFleetID = '';
                }
            }, 500);
        }
    };

    const sendPsMessage = () => {
        if (!isWsOpen()) {
            return;
        }

        if (pendingRequestType !== null) {
            queuedRequestType = 'ps';
            return;
        }

        if (isPsFetching.value) {
            return;
        }

        doSendMessage('ps');
    };

    const sendNetMessage = () => {
        if (!isWsOpen()) {
            return;
        }

        if (pendingRequestType !== null) {
            queuedRequestType = 'net';
            return;
        }

        if (isNetFetching.value) {
            return;
        }

        doSendMessage('net');
    };

    const startPolling = (type: 'ps' | 'net', interval = 3000, initialDelay = 0) => {
        stopPolling();
        activePollingType.value = type;

        const node = connectedNode;
        const fleetID = connectedFleetID;
        const sendInitial = () => {
            if (node !== connectedNode || fleetID !== connectedFleetID || activePollingType.value !== type) return;
            if (type === 'ps') {
                sendPsMessage();
            } else {
                sendNetMessage();
            }
        };

        const scheduleInitialFetch = () => {
            if (initialDelay > 0) {
                setTimeout(sendInitial, initialDelay);
            } else {
                sendInitial();
            }
        };

        if (isWsOpen()) {
            scheduleInitialFetch();
        } else {
            const checkConnection = setInterval(() => {
                if (isWsOpen()) {
                    clearInterval(checkConnection);
                    scheduleInitialFetch();
                }
            }, 100);
            setTimeout(() => clearInterval(checkConnection), 5000);
        }

        pollingTimer = setInterval(() => {
            if (type === 'ps') {
                sendPsMessage();
            } else {
                sendNetMessage();
            }
        }, interval);
    };

    const stopPolling = () => {
        if (pollingTimer) {
            clearInterval(pollingTimer);
            pollingTimer = null;
        }
        activePollingType.value = null;
    };

    const updatePsSearch = (params: Partial<Omit<PsSearch, 'type'>>) => {
        Object.assign(psSearch, params);
    };

    const updateNetSearch = (params: Partial<Omit<NetSearch, 'type'>>) => {
        Object.assign(netSearch, params);
    };

    const resetPsSearch = () => {
        psSearch.pid = undefined;
        psSearch.username = '';
        psSearch.name = '';
    };

    const resetNetSearch = () => {
        netSearch.processID = undefined;
        netSearch.processName = '';
        netSearch.port = undefined;
    };

    return {
        restoreSearchState: searchState.restore,
        isConnected,
        isConnecting,
        psData,
        psLoading,
        psSearch,
        netData,
        netLoading,
        netSearch,
        isPsFetching,
        isNetFetching,
        activePollingType,

        isWsOpen,
        connect,
        disconnect,
        initWebSocket,
        closeWebSocket,
        sendPsMessage,
        sendNetMessage,
        startPolling,
        stopPolling,
        updatePsSearch,
        updateNetSearch,
        resetPsSearch,
        resetNetSearch,
    };
});

export default ProcessStore;
