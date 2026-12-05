<template>
    <div>
        <el-popover
            v-model:visible="popoverVisible"
            placement="right-end"
            :show-arrow="false"
            :offset="0"
            :width="200"
            trigger="click"
            @before-enter="showPopover"
            popper-class="custom-popover-dropdown"
        >
            <template #reference>
                <div class="el-dropdown-link" v-if="!menuStore.isCollapse">
                    <el-badge is-dot :value="taskCount" :show-zero="false" :offset="[5, 5]">
                        <el-button link>
                            <SvgIcon class="icon" iconName="p-pcm" />
                            <span class="ellipsis-text">{{ loadCurrentName() }}</span>
                        </el-button>
                    </el-badge>
                </div>
                <div v-else class="el-dropdown-link">
                    <el-badge is-dot :value="taskCount" :show-zero="false" :offset="[-5, 5]">
                        <SvgIcon class="icon" iconName="p-pcm" />
                    </el-badge>
                </div>
            </template>
            <div class="dropdown-menu" v-loading="loading || switchingNode">
                <div class="dropdown-item" @click="openTask">
                    <SvgIcon class="icon" iconName="p-renwuzhongxin1" />
                    {{ $t('menu.msgCenter') }}
                    <el-tag class="msg-tag" v-if="taskCount !== 0" size="small" round>{{ taskCount }}</el-tag>
                </div>
                <el-divider v-if="showNodes()" class="divider" />
                <div class="dropdown-item" @click="openNodeDashboard" v-if="isXpackOrEE">
                    <SvgIcon class="icon" iconName="p-gailan1" />
                    {{ $t('xpack.node.multiOverview') }}
                </div>
                <el-divider v-if="isXpackOrEE" class="divider" />

                <div v-if="showNodes()">
                    <el-scrollbar max-height="288px" :noresize="true">
                        <div
                            class="dropdown-item"
                            @click="changeNode(item.name)"
                            :disabled="item.status !== 'Healthy'"
                            v-for="item in visibleNodeOptions"
                            :key="item.name"
                        >
                            <SvgIcon class="icon" iconName="p-zhuji" />
                            <span class="node-name">{{ displayNodeName(item) }}</span>
                            <el-tooltip
                                v-if="item.status !== 'Healthy' || !item.isBound"
                                :content="item.isBound ? $t('xpack.node.nodeUnhealthy') : $t('xpack.node.nodeUnbind')"
                                placement="right"
                            >
                                <el-icon class="icon-status" type="danger">
                                    <Warning />
                                </el-icon>
                            </el-tooltip>
                        </div>
                    </el-scrollbar>
                    <div v-if="showMoreNodes" class="dropdown-item more-node-button" @click.stop="openNodeDrawer">
                        <span class="more-node-label">{{ $t('tabs.more') }}</span>
                        <span class="more-node-count">+{{ nodeOptions.length - defaultNodeLimit }}</span>
                        <el-icon class="more-node-arrow">
                            <ArrowRight />
                        </el-icon>
                    </div>
                </div>
            </div>
        </el-popover>
        <NodeDrawer
            v-model="nodeDrawerVisible"
            :nodes="nodeOptions"
            :master-alias="globalStore.getMasterAlias()"
            @change="changeNode"
            @favorite-change="handleFavoriteChange"
        />
        <UserInfo ref="userInfoRef" :currentUser="currentUser" @search="loadCurrentUser()" />
    </div>
</template>

<script setup lang="ts">
import { MenuStore, TabsStore } from '@/store';
import { countExecutingTask } from '@/api/modules/log';
import { MsgError, MsgSuccess } from '@/utils/message';
import i18n from '@/lang';
import { getAgentSettingInfo } from '@/api/modules/setting';
import { computed, onMounted, onUnmounted, ref, nextTick } from 'vue';
import type { Setting } from '@/api/interface/setting';
import { clearOperateNodeOverride } from '@/utils/operate-node';
import bus from '@/global/bus';
import { isFleetDestination, matchesFleetSelection } from '@/utils/fleet-navigation';
import { fleetPageSwitching } from '@/utils/fleet-switch-state';
import { fleetNodeDetail, fleetHealth } from '@/api/modules/fleet';
import { clearPageStateCache } from '@/utils/page-state-cache';
import { logOutApi } from '@/api/modules/auth';
import { submitSAML2Navigation } from '@/utils/saml2';
import router from '@/routers';
import { loadProductProFromDB } from '@/utils/xpack';
import { routerToNameWithQuery } from '@/utils/router';
import { changeToLocal, listNodes, setDefaultNodeInfo } from '@/utils/node';
import { Login } from '@/api/interface/auth';
import { syncAuthInfo } from '@/utils/rbac';
import UserInfo from './user-info/index.vue';
import NodeDrawer from './node-drawer/index.vue';
import { useGlobalStore } from '@/composables/useGlobalStore';

const currentUser = ref<Login.AuthInfo>();
const { globalStore, currentNode, currentNodeAddr, defaultNetwork, entrance, isEnterprise, isXpackOrEE, isAdmin } =
    useGlobalStore();
const menuStore = MenuStore();
const nodes = ref<Setting.NodeItem[]>([]);
const nodeOptions = ref<Setting.NodeItem[]>([]);
const loading = ref();
const switchingNode = ref(false);
const popoverVisible = ref(false);
const nodeDrawerVisible = ref(false);
const userInfoRef = ref();
const props = defineProps({
    version: String,
});

const defaultNodeLimit = 8;

const emit = defineEmits(['openTask', 'nodeSwitching', 'userChange']);
bus.on('refreshTask', () => {
    checkTask();
});

const loadCurrentName = () => {
    if (currentNode.value) {
        if (currentNode.value === 'local') {
            return globalStore.getMasterAlias();
        }
        return nodes.value.find(item => item.name === currentNode.value)?.displayName || currentNode.value;
    }
    return globalStore.getMasterAlias();
};

const visibleNodeOptions = computed(() => {
    return nodeOptions.value.slice(0, defaultNodeLimit);
});
const showMoreNodes = computed(() => {
    return nodeOptions.value.length > defaultNodeLimit;
});

const showPopover = async () => {
    await loadNodes();
};

const displayNodeName = (item) => {
    return item.name === 'local' ? globalStore.getMasterAlias() : item.displayName || item.name;
};

const openNodeDrawer = () => {
    nodeDrawerVisible.value = true;
    popoverVisible.value = false;
};

const handleFavoriteChange = async () => {
    await loadNodes();
};

const loadNodes = async () => {
    loading.value = true;
    if (!isXpackOrEE.value && !isAdmin.value) {
        changeToLocal();
        loading.value = false;
        return;
    }
    await listNodes('all')
        .then(async (res) => {
            if (!res?.length && !isXpackOrEE.value) {
                // A failed selector request must not retarget a remote page to local.
                nodes.value = currentNode.value !== 'local' ? [localNodeOption()] : [];
                nodeOptions.value = nodes.value;
                return;
            }
            nodes.value = res || [];
            if (nodes.value.length === 0) {
                setDefaultNodeInfo();
            }
            nodeOptions.value = nodes.value || [];
            if (isXpackOrEE.value && currentNode.value && currentNode.value !== "local") {
                const activeNode = nodes.value.find((item) => item.name === currentNode.value);
                if (!activeNode || !activeNode.isBound || activeNode.status !== "Healthy") {
                    await changeNode("local");
                }
            }
        })
        .catch(() => {
            if (isXpackOrEE.value) setDefaultNodeInfo();
        })
        .finally(() => { loading.value = false; });
};
const localNodeOption = (): Setting.NodeItem => ({
    id: 'local', name: 'local', addr: '127.0.0.1', status: 'Healthy',
    version: '', isXpack: false, isBound: true,
});

// Both the native selector and Fleet shortcuts enter this same switch flow.
// Destinations are existing 1Panel routes, not a new set of remote APIs.
const switchCommunityNode = async (command: string, destination: string, nodeId?: string) => {
    if (!isAdmin.value) return;
    let address = '127.0.0.1';
    if (command !== 'local') {
        // The Fleet list is paginated independently of the legacy sidebar list.
        // A shortcut carries its immutable UUID and cannot select a different
        // node with a reused display or registration name.
        if (nodeId) {
            const [detail, health] = await Promise.all([fleetNodeDetail(nodeId), fleetHealth(nodeId)]);
            if (!matchesFleetSelection(command, nodeId, detail.data, health.data)) {
                MsgError(i18n.global.t('xpack.node.nodeUnhealthyHelper'));
                return;
            }
            address = detail.data.endpoint;
        } else {
            const fresh = await listNodes('all');
            nodes.value = fresh.length ? fresh : [localNodeOption()];
            nodeOptions.value = nodes.value;
            const item = fresh.find(item => item.name === command);
            if (!item || !item.isBound || item.status !== 'Healthy') {
                MsgError(i18n.global.t('xpack.node.nodeUnhealthyHelper'));
                return;
            }
            address = item.addr;
            nodeId = String(item.id);
        }
    }
    if (command !== 'local' && !nodeId) return;
    const target = await getAgentSettingInfo(command, command === 'local' ? undefined : nodeId);
    const expected = command === 'local' ? target : await getAgentSettingInfo('local');
    if (!target?.data?.systemVersion || target.data.systemVersion !== expected?.data?.systemVersion) {
        MsgError(i18n.global.t('setting.versionNotSame'));
        return;
    }
    const previous = { node: currentNode.value, id: globalStore.currentFleetNodeID, address: currentNodeAddr.value, network: defaultNetwork.value };
    const nextID = command === 'local' ? '' : nodeId;
    const changed = previous.node !== command || previous.id !== nextID;
    fleetPageSwitching.value = true;
    try {
        // Wait for old route and kept-alive instances to unmount while the
        // previous node is still selected. Never render the old page on a new node.
        await nextTick();
        clearOperateNodeOverride();
        if (changed) {
            clearPageStateCache();
            localStorage.removeItem('dashboardCache');
            localStorage.removeItem('upgradeChecked');
        }
        currentNode.value = command;
        globalStore.currentFleetNodeID = nextID || '';
        currentNodeAddr.value = address;
        defaultNetwork.value = target.data.defaultNetwork;
        const failure = await router.push({ name: destination, query: { t: Date.now() } });
        if (failure || router.currentRoute.value.name !== destination) {
            throw new Error('Fleet destination navigation failed');
        }
        const tabs = TabsStore();
        if (changed) tabs.removeAllTabs();
        if (!router.currentRoute.value.meta.ignoreTab) {
            tabs.addTab(router.currentRoute.value);
            tabs.activeTabPath = router.currentRoute.value.path;
        }
        globalStore.isProductPro = false;
        globalStore.productProExpires = 0;
        loadProductProFromDB();
    } catch (error) {
        currentNode.value = previous.node;
        globalStore.currentFleetNodeID = previous.id;
        currentNodeAddr.value = previous.address;
        defaultNetwork.value = previous.network;
        throw error;
    } finally {
        fleetPageSwitching.value = false;
    }
};

const changeNode = async (command: string, destination = 'home', forceNavigate = false, nodeId?: string) => {
    if (switchingNode.value || (isXpackOrEE.value && currentNode.value === command && !forceNavigate)) return;
    if (!isFleetDestination(destination, command) || !router.hasRoute(destination)) return;
    switchingNode.value = true;
    emit('nodeSwitching', true);
    try {
        if (!isXpackOrEE.value) {
            await switchCommunityNode(command, destination, nodeId);
            return;
        }
        for (const item of nodes.value) {
            if (item.name == command) {
                if (command == 'local') {
                    if (isEnterprise.value) {
                        await loadCurrentUser('local');
                    }
                    await loadGlobalSetting('local');
                    if (!isEnterprise.value && !item.isXpack) {
                        globalStore.isProductPro = false;
                        globalStore.productProExpires = 0;
                    }
                    clearOperateNodeOverride();
                    currentNode.value = 'local';
                    currentNodeAddr.value = item.addr;
                    localStorage.removeItem('dashboardCache');
                    localStorage.removeItem('upgradeChecked');
                    loadProductProFromDB();
                    await routerToNameWithQuery(destination, { t: Date.now(), uncached: 'true' });
                    return;
                }
                if (!item.isBound) {
                    MsgError(i18n.global.t('xpack.node.nodeUnbindHelper'));
                    return;
                }
                if (item.status !== 'Healthy') {
                    MsgError(i18n.global.t('xpack.node.nodeUnhealthyHelper'));
                    return;
                }
                const remoteSettings = await getAgentSettingInfo(command);
                const expectedVersion = isXpackOrEE.value ? props.version : (await getAgentSettingInfo('local'))?.data?.systemVersion;
                if (!remoteSettings?.data?.systemVersion || !expectedVersion || expectedVersion !== remoteSettings.data.systemVersion) {
                    MsgError(i18n.global.t('setting.versionNotSame'));
                    return;
                }
                localStorage.removeItem('dashboardCache');
                localStorage.removeItem('upgradeChecked');
                if (!isEnterprise.value && !item.isXpack) {
                    globalStore.isProductPro = false;
                    globalStore.productProExpires = 0;
                }
                clearOperateNodeOverride();
                defaultNetwork.value = remoteSettings.data.defaultNetwork;
                currentNode.value = command;
                currentNodeAddr.value = item.addr;
                if (isEnterprise.value) {
                    await loadCurrentUser(command);
                }
                loadProductProFromDB();
                await routerToNameWithQuery(destination, { t: Date.now(), uncached: 'true' });
                return;
            }
        }
        MsgError(i18n.global.t('xpack.node.nodeUnhealthyHelper'));
    } catch {
        MsgError(i18n.global.t('xpack.node.nodeUnhealthyHelper'));
    } finally {
        switchingNode.value = false;
        emit('nodeSwitching', false);
    }
};

const loadGlobalSetting = async (currentNode?: string) => {
    const res = await getAgentSettingInfo(currentNode);
    defaultNetwork.value = res.data.defaultNetwork;
    return res.data;
};

const showNodes = () => {
    return (nodes.value.length > 1 || currentNode.value !== 'local') && (isXpackOrEE.value || isAdmin.value);
};

const taskCount = ref(0);
const checkTask = async () => {
    try {
        const res = await countExecutingTask();
        taskCount.value = res.data;
    } catch (error) {}
};

const openTask = () => {
    emit('openTask');
};

const openNodeDashboard = () => {
    routerToNameWithQuery('NodeDashboard', { uncached: 'true' });
};

const logout = () => {
    popoverVisible.value = false;
    ElMessageBox.confirm(i18n.global.t('commons.msg.sureLogOut'), i18n.global.t('commons.msg.infoTitle'), {
        confirmButtonText: i18n.global.t('commons.button.confirm'),
        cancelButtonText: i18n.global.t('commons.button.cancel'),
        type: 'warning',
    })
        .then(async () => {
            const res = await logOutApi();
            globalStore.setLogStatus(false);
            globalStore.clearAuthInfo();
            if (res.data?.saml2Navigation) {
                try {
                    submitSAML2Navigation(res.data.saml2Navigation);
                    return;
                } catch {}
            }
            router.push({ name: 'entrance', params: { code: entrance.value } });
            MsgSuccess(i18n.global.t('commons.msg.operationSuccess'));
        })
        .catch(() => {});
};

const loadCurrentUser = async (currentNode?: string) => {
    const authInfo = await syncAuthInfo(currentNode);
    if (authInfo) {
        currentUser.value = authInfo;
        emit('userChange', authInfo);
    }
};
const changeUserInfo = () => {
    popoverVisible.value = false;
    loadCurrentUser();
    userInfoRef.value?.openDrawer();
};

defineExpose({ openUserInfo: changeUserInfo, logout });

const openFleetNode = (request: { name: string; route: string; nodeId?: string }) => {
    if (isXpackOrEE.value || !isAdmin.value || !request || !isFleetDestination(request.route, request.name)) return;
    popoverVisible.value = false;
    nodeDrawerVisible.value = false;
    void changeNode(request.name, request.route, true, request.nodeId);
};

onMounted(() => {
    bus.on('fleet:open-node', openFleetNode);
    loadNodes();
    checkTask();
    loadCurrentUser();
});
onUnmounted(() => { bus.off('fleet:open-node'); });
</script>

<style scoped lang="scss">
@use '../index';

.el-dropdown-link {
    display: flex;
    align-items: center;
    box-sizing: border-box;
    border-top: 1px solid var(--panel-footer-border);
    height: 48px;
    .icon {
        margin-left: 25px;
        font-size: 8px;
        margin-right: 7px;
        color: var(--panel-main-bg-color-1);
    }
    &:hover {
        .icon {
            color: var(--el-color-primary);
        }
        .el-button {
            color: var(--el-color-primary);
        }
    }
}
.custom-popover-dropdown {
    padding: 0 !important;
    border: 1px solid #e4e7ed !important;
    box-shadow: 0 2px 8px 0 rgba(0, 0, 0, 0.1) !important;
    background-color: var(--el-menu-item-bg-color);
    .divider {
        display: block;
        height: 1px;
        width: 91%;
        margin: 3px 8px;
        border-top: 1px var(--el-border-color) var(--el-border-style);
    }
}

.dropdown-menu {
    min-width: 120px;
}

.dropdown-item {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 5px 8px;
    cursor: pointer;
    line-height: 26px;
    transition: background 0.3s;
    .icon {
        font-size: 8px;
    }
    .icon-status {
        font-size: 16px;
    }
    .msg-tag {
        margin-top: 3px;
        float: right;
        background-color: transparent;
        color: var(--panel-main-bg-color-1);
    }
    &:hover {
        color: var(--el-color-primary);
        .icon {
            color: var(--el-color-primary);
        }
        .msg-tag {
            color: var(--el-color-primary);
        }
    }
}
.node-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.more-node-button {
    margin: 4px 8px 0;
    padding: 5px 8px 5px 26px;
    border-radius: 4px;
    color: var(--el-color-primary);
    font-size: 12px;
    line-height: 24px;
}
.more-node-label {
    flex: 1;
    min-width: 0;
}
.more-node-count {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 24px;
    height: 18px;
    padding: 0 7px;
    border-radius: 9px;
    color: var(--el-color-primary);
    line-height: 18px;
    font-size: 12px;
    font-weight: 500;
}
.more-node-arrow {
    margin-left: 2px;
    font-size: 12px;
}
.ellipsis-text {
    display: inline-block;
    max-width: 120px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
</style>
