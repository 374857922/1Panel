<template>
    <DrawerPro v-model="open" size="large" :header="$t('menu.msgCenter')" @close="handleClose">
        <template #content>
            <LayoutContent v-loading="loading" :title="$t('logs.task')">
                <template #leftToolBar>
                    <NodeSelect v-model="targeNode" @change="changeTarget" />
                </template>
                <template #rightToolBar>
                    <el-select
                        v-model="req.status"
                        :placeholder="$t('commons.table.all')"
                        @change="search()"
                        clearable
                        class="p-w-200"
                    >
                        <template #prefix>{{ $t('commons.table.status') }}</template>
                        <el-option :label="$t('commons.table.all')" value=""></el-option>
                        <el-option :label="$t('commons.status.success')" value="Success"></el-option>
                        <el-option :label="$t('commons.status.failed')" value="Failed"></el-option>
                        <el-option :label="$t('logs.taskRunning')" value="Executing"></el-option>
                    </el-select>
                    <TableRefresh @search="search()" />
                    <TableSetting title="task-refresh" @search="!loading && search()" :rate="5" />
                </template>
                <template #main>
                    <el-alert v-if="loadFailed" type="warning" :closable="false" :title="$t('commons.msg.requestTimeout')" />
                    <ComplexTable
                        :cache-pagination="false"
                        :pagination-config="paginationConfig"
                        :data="data"
                        @search="search()"
                        :heightDiff="320"
                    >
                        <el-table-column :label="$t('logs.taskName')" prop="name" min-width="180px">
                            <template #default="{ row }">
                                {{ translateTaskText(row.name) }}
                            </template>
                        </el-table-column>
                        <el-table-column :label="$t('commons.table.status')" prop="status" max-width="80px">
                            <template #default="{ row }">
                                <Status :status="row.status" :msg="row.errorMsg" />
                            </template>
                        </el-table-column>
                        <el-table-column :label="$t('commons.button.log')" prop="log" max-width="80px">
                            <template #default="{ row }">
                                <el-button @click="openTaskLog(row)" :disabled="loading || loadedNode !== targeNode" link type="primary">
                                    {{ $t('website.check') }}
                                </el-button>
                            </template>
                        </el-table-column>
                        <el-table-column
                            width="180px"
                            prop="createdAt"
                            :label="$t('commons.table.date')"
                            :formatter="dateFormat"
                            show-overflow-tooltip
                        />
                    </ComplexTable>
                </template>
            </LayoutContent>

            <TaskLog ref="taskLogRef" width="70%" />
        </template>
    </DrawerPro>
</template>

<script setup lang="ts">
import { readCachedPageSize } from '@/utils/panel-cache';
import TaskLog from '@/components/log/task/index.vue';
import NodeSelect from '@/components/node-select/index.vue';

import { dateFormat } from '@/utils/date';
import { searchTasks } from '@/api/modules/log';
import { reactive, ref } from 'vue';
import { Log } from '@/api/interface/log';
import bus from '@/global/bus';
import { useGlobalStore } from '@/composables/useGlobalStore';
import { translateTaskText } from '@/utils/task';
const { currentNode, currentFleetNodeID, isXpackOrEE } = useGlobalStore();

const open = ref(false);
const handleClose = () => {
    open.value = false;
    latestSearch++;
    data.value = [];
    loadedNode.value = '';
    loading.value = false;
    taskLogRef.value?.handleClose();
};
const loading = ref();
const data = ref<Log.Task[]>([]);
const loadedNode = ref('');
const loadFailed = ref(false);
const paginationConfig = reactive({
    cacheSizeKey: 'task-list-page-size',
    currentPage: 1,
    pageSize: readCachedPageSize('task-list-page-size') || 20,
    total: 0,
    small: true,
});
const taskLogRef = ref();
const req = reactive({
    type: '',
    status: 'Executing',
    page: 1,
    pageSize: 10,
});
const targeNode = ref('local');
const targetFleetID = ref('');

let latestSearch = 0;
const search = async (fallbackToAll = false) => {
    const searchID = ++latestSearch;
    const node = targeNode.value;
    const fleetID = targetFleetID.value;
    loadFailed.value = false;
    bus.emit('refreshTask', true);
    req.page = paginationConfig.currentPage;
    req.pageSize = paginationConfig.pageSize;
    loading.value = true;
    try {
        let res = await searchTasks({ ...req }, node, fleetID);
        if (fallbackToAll && res.data.total === 0 && searchID === latestSearch) {
            req.status = '';
            res = await searchTasks({ ...req }, node, fleetID);
        }
        if (searchID !== latestSearch || node !== targeNode.value) return;
        loadedNode.value = node;
        data.value = res.data.items || [];
        paginationConfig.total = res.data.total;
    } catch (error) {
        if (searchID === latestSearch && node === targeNode.value) {
            data.value = [];
            loadedNode.value = '';
            paginationConfig.total = 0;
            loadFailed.value = true;
        }
    } finally {
        if (searchID === latestSearch) loading.value = false;
    }
};

const resetTarget = () => {
    latestSearch++;
    data.value = [];
    loadedNode.value = '';
    paginationConfig.total = 0;
    paginationConfig.currentPage = 1;
    taskLogRef.value?.handleClose();
};

const changeTarget = (node: string, nodeID?: string) => {
    targetFleetID.value = !isXpackOrEE.value && node !== 'local' ? nodeID || '' : '';
    resetTarget();
    void search();
};

const openTaskLog = (row: Log.Task) => {
    if (loading.value || loadedNode.value !== targeNode.value || !data.value.some(item => item.id === row.id)) return;
    taskLogRef.value.openWithTaskID(row.id, row.status == 'Executing', loadedNode.value, targetFleetID.value);
};

const acceptParams = (node?: string, nodeID?: string) => {
    resetTarget();
    targeNode.value = node || currentNode.value;
    targetFleetID.value = !isXpackOrEE.value && targeNode.value !== 'local'
        ? nodeID || (targeNode.value === currentNode.value ? currentFleetNodeID.value : '') : '';
    req.status = 'Executing';
    open.value = true;
    void search(true);
};

defineExpose({
    acceptParams,
});
</script>
