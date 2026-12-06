<template>
    <div
        :class="classObj"
        class="app-wrapper relative"
        v-loading="loading || fleetPageSwitching"
        :element-loading-text="loadingText"
        fullscreen
    >
        <div v-if="classObj.mobile && classObj.openSidebar" class="drawer-bg" @click="handleClickOutside" />
        <el-affix v-if="!classObj.mobile" :offset="classObj.openMenuTabs ? 8 : 15" class="affix">
            <el-tooltip :content="menuStore.isCollapse ? $t('commons.button.expand') : $t('commons.button.collapse')">
                <el-button
                    size="small"
                    circle
                    :style="{ 'margin-left': menuStore.isCollapse ? '63px' : '168px', position: 'absolute' }"
                    :icon="menuStore.isCollapse ? 'ArrowRight' : 'ArrowLeft'"
                    plain
                    @click="handleCollapse()"
                ></el-button>
            </el-tooltip>
        </el-affix>
        <div class="app-sidebar" v-if="!isFullScreen">
            <Sidebar @menu-click="handleMenuClick" :menu-router="!classObj.openMenuTabs" @open-task="openTask" />
        </div>

        <el-watermark
            v-if="isXpackOrEE && watermarkShow && watermark"
            :content="loadContent()"
            :font="{
                fontSize: watermark.fontSize,
                color: isDarkTheme ? watermark.darkColor : watermark.lightColor,
                textBaseline: 'top',
            }"
            :rotate="watermark.rotate"
            :gap="[watermark.gap, watermark.gap]"
        >
            <div class="main-container">
                <mobile-header v-if="classObj.mobile" />
                <Tabs v-if="classObj.openMenuTabs" />
                <app-main :key="currentNode" :keep-alive="classObj.openMenuTabs ? tabsStore.keepAliveTabs : null" class="app-main" />
                <Footer class="app-footer" v-if="!isFullScreen" />
            </div>
        </el-watermark>
        <div class="main-container" v-else>
            <mobile-header v-if="classObj.mobile" />
            <Tabs v-if="classObj.openMenuTabs && !fleetPageSwitching" />
            <div v-if="!fleetPageSwitching && !isXpackOrEE && globalStore.isAdmin && currentNode !== 'local'" class="fleet-node-banner">
                <div class="fleet-banner-info">
                    <el-tag type="warning" size="small" effect="light">远程节点</el-tag>
                    <span class="fleet-node-name">{{ currentNode }}</span>
                    <span v-if="currentNodeAddr" class="fleet-address">{{ currentNodeAddr }}</span>
                    <span class="fleet-banner-divider">·</span>
                    <span class="fleet-banner-hint">当前原生管理操作面向此节点</span>
                </div>
                <div class="fleet-banner-actions">
                    <el-button size="small" @click="openFleetOverview">节点管理</el-button>
                    <el-button size="small" type="primary" plain @click="returnFleetCore">返回主控</el-button>
                </div>
            </div>
            <app-main v-if="!fleetPageSwitching" :key="currentNode" :keep-alive="classObj.openMenuTabs ? tabsStore.keepAliveTabs : null" class="app-main" />
            <Footer class="app-footer" v-if="!isFullScreen" />
        </div>
        <TaskList ref="taskListRef" />
        <TerminalHost />
        <TerminalDock />
    </div>
</template>

<script setup lang="ts">
import { prunePanelCache } from '@/utils/panel-cache';
import { fleetPageSwitching } from '@/utils/fleet-switch-state';
import { onMounted, computed, ref, watch, onBeforeUnmount, nextTick } from 'vue';
import { Sidebar, Footer, AppMain, MobileHeader, Tabs } from './components';
import TerminalHost from '@/components/terminal/host.vue';
import TerminalDock from '@/components/terminal/dock/index.vue';
import useResize from './hooks/useResize';
import { MenuStore, TabsStore } from '@/store';
import { getSystemAvailable } from '@/api/modules/setting';
import { openMenu, routerToName } from '@/utils/router';
import { loadMasterProductProFromDB, loadProductProFromDB } from '@/utils/xpack';
import { useTheme } from '@/global/use-theme';
import TaskList from '@/components/task-list/index.vue';
import bus from '@/global/bus';
import i18n from '@/lang';
import { useGlobalStore } from '@/composables/useGlobalStore';

const {
    globalStore,
    currentNode,
    currentNodeAddr,
    entrance,
    isDarkTheme,
    isFullScreen,
    isLoading,
    isMobile,
    isXpackOrEE,
    loadingText: globalLoadingText,
    openMenuTabs,
    watermark,
    watermarkShow,
} = useGlobalStore();
const { switchTheme } = useTheme();

useResize();

const taskListRef = ref();
const openTask = () => {
    taskListRef.value?.acceptParams();
    if (isMobile.value) {
        menuStore.setCollapse();
    }
};
const openFleetOverview = () => { void routerToName('FleetManagement'); };
const returnFleetCore = async () => {
    // Fullscreen unmounts the node selector. Restore it before dispatch.
    if (isFullScreen.value) {
        isFullScreen.value = false;
        await nextTick();
    }
    bus.emit('fleet:open-node', { name: 'local', route: 'FleetManagement' });
};
const openFleetTasks = (target: { name: string; id: string }) => {
    if (isXpackOrEE.value || !globalStore.isAdmin || !target?.name || !target?.id) return;
    taskListRef.value?.acceptParams(target.name, target.id);
};
const menuStore = MenuStore();

const tabsStore = TabsStore();

const loading = ref(false);
const loadingText = computed(() =>
    globalLoadingText.value ? i18n.global.t(`commons.loadingText.${globalLoadingText.value}`) : '',
);

let timer: NodeJS.Timer | null = null;
let cacheCleanupTimer: ReturnType<typeof setInterval> | undefined;

const classObj = computed(() => {
    return {
        fullScreen: isFullScreen.value,
        hideSidebar: menuStore.isCollapse,
        openSidebar: !menuStore.isCollapse,
        mobile: isMobile.value,
        openMenuTabs: openMenuTabs.value,
        withoutAnimation: menuStore.withoutAnimation,
    };
});
const handleClickOutside = () => {
    menuStore.closeSidebar(false);
};

const handleCollapse = () => {
    menuStore.setCollapse();
};

const loadContent = () => {
    if (!watermark.value) {
        return '';
    }

    let itemName = watermark.value.content.replaceAll(
        '${nodeName}',
        currentNode.value === 'local' ? globalStore.getMasterAlias() : currentNode.value,
    );
    itemName = itemName.replaceAll('${nodeAddr}', currentNodeAddr.value || '127.0.0.1');
    return itemName;
};

watch(
    () => isLoading.value,
    () => {
        if (isLoading.value) {
            loadStatus();
        } else {
            loading.value = isLoading.value;
        }
    },
);
const handleMenuClick = async (path) => {
    await openMenu(path);
};

const toLogin = () => {
    let baseUrl = window.location.origin;
    let newUrl = '';
    if (entrance.value) {
        newUrl = baseUrl + '/' + entrance.value;
    } else {
        newUrl = baseUrl + '/login';
    }
    window.open(newUrl, '_self');
};

const loadStatus = async () => {
    loading.value = isLoading.value;
    if (loading.value) {
        timer = setInterval(async () => {
            await getSystemAvailable()
                .then((res) => {
                    if (res) {
                        toLogin();
                        clearInterval(Number(timer));
                        timer = null;
                    }
                })
                .catch(() => {
                    toLogin();
                    clearInterval(Number(timer));
                    timer = null;
                });
        }, 1000 * 10);
    }
};
onBeforeUnmount(() => {
    bus.off('fleet:open-tasks');
    clearInterval(cacheCleanupTimer);
    clearInterval(Number(timer));
    timer = null;
});
onMounted(() => {
    bus.on('fleet:open-tasks', openFleetTasks);
    cacheCleanupTimer = setInterval(() => prunePanelCache(), 300000);
    if (openMenuTabs.value && !tabsStore.activeTabPath) {
        handleMenuClick('/');
    }

    loadStatus();
    loadProductProFromDB();
    loadMasterProductProFromDB();
    isFullScreen.value = false;

    const mqList = window.matchMedia('(prefers-color-scheme: dark)');
    if (mqList.addEventListener) {
        mqList.addEventListener('change', () => {
            switchTheme();
        });
    } else if (mqList.addListener) {
        mqList.addListener(() => {
            switchTheme();
        });
    }
});
</script>

<style scoped lang="scss">
.app-wrapper {
    position: relative;
    width: 100%;
}

.drawer-bg {
    background-color: #000;
    opacity: 0.3;
    width: 100%;
    top: 0;
    height: 100%;
    position: absolute;
    z-index: 999;
}

.main-container {
    display: flex;
    flex-direction: column;
    position: relative;
    height: 100vh;
    height: 100dvh;
    min-width: 0;
    transition: margin-left 0.3s;
    margin-left: var(--panel-menu-width);
    background-color: var(--panel-main-bg-color-9);
    overflow-x: hidden;
}
.fleet-node-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 10px;
    padding: 8px 20px;
    font-size: 13px;
    line-height: 20px;
    background: var(--el-color-warning-light-9);
    color: var(--el-text-color-primary);
    border-bottom: 1px solid var(--el-color-warning-light-5);
}
.fleet-banner-info,
.fleet-banner-actions {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    min-width: 0;
}
.fleet-node-name {
    font-size: 13px;
    font-weight: 600;
    color: var(--el-text-color-primary);
}
.fleet-address {
    font-size: 12px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    padding: 1px 6px;
    border-radius: 4px;
    background: var(--el-fill-color-blank);
    border: 1px solid var(--el-border-color-lighter);
    color: var(--el-text-color-secondary);
    overflow-wrap: anywhere;
}
.fleet-banner-divider {
    color: var(--el-text-color-placeholder);
}
.fleet-banner-hint {
    font-size: 13px;
    color: var(--el-text-color-regular);
}
.fleet-banner-actions :deep(.el-button) {
    margin: 0;
}
.app-main {
    padding: 7px 20px;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: auto;
}
.app-sidebar {
    z-index: 2;
    transition: width 0.3s;
    width: var(--panel-menu-width) !important;
    position: fixed;
    font-size: 0px;
    top: 0;
    bottom: 0;
    left: 0;
    overflow: hidden;
    .affix {
        z-index: 5;
    }
}

.hideSidebar {
    .main-container {
        margin-left: var(--panel-menu-hide-width);
    }
    .app-sidebar {
        width: var(--panel-menu-hide-width) !important;
    }
    .fixed-header {
        width: calc(100% - var(--panel-menu-hide-width));
    }
}

.fullScreen {
    .main-container {
        margin-left: 0px;
    }
}
// for mobile response 适配移动端
.mobile {
    .main-container {
        margin-left: 0px;
    }
    .app-sidebar {
        transition: transform 0.3s;
        width: var(--panel-menu-width) !important;
        background: #ffffff;
        z-index: 9999;
    }
    .app-footer {
        display: block;
        text-align: center;
    }
    &.openSidebar {
        position: fixed;
        top: 0;
    }
    &.hideSidebar {
        .app-sidebar {
            pointer-events: none;
            transition-duration: 0.3s;
            transform: translate3d(calc(0px - var(--panel-menu-width)), 0, 0);
        }
    }
}

.withoutAnimation {
    .main-container,
    .sidebar-container {
        transition: none;
    }
}

@media (max-width: 767px) {
    .app-main {
        padding-right: 12px;
        padding-left: 12px;
    }
}
</style>
