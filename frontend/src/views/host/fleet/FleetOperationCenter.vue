<template>
    <el-dialog v-model="visible" title="多服务器运维任务中心" width="min(1120px, 96vw)" append-to-body @open="reset" :close-on-click-modal="false">
        <div class="filters">
            <el-select v-model="state" clearable placeholder="全部状态" :disabled="busy" @change="reset">
                <el-option v-for="item in states" :key="item.value" :value="item.value" :label="item.label" />
            </el-select>
            <el-select v-model="resourceType" clearable placeholder="全部类型" :disabled="busy" @change="reset">
                <el-option v-for="item in resources" :key="item.value" :value="item.value" :label="item.label" />
            </el-select>
            <el-input v-model="nodeId" clearable placeholder="节点 UUID（可选）" :disabled="busy" @keyup.enter="reset" @clear="reset" />
            <el-button :disabled="busy" @click="reset">查询 / 刷新</el-button>
            <el-button type="primary" @click="schedulerVisible = true">持久化任务调度</el-button>
        </div>
        <p class="hint">操作记录来自 Core 数据库，刷新浏览器后仍可查看。结果未知不代表失败；核对任务只查询原有任务，不重新执行部署、恢复或升级。</p>
        <el-alert v-if="error" :title="error" type="warning" :closable="false" />
        <el-table v-loading="busy" :data="items" row-key="id" max-height="58vh" empty-text="没有匹配的运维记录">
            <el-table-column label="时间" min-width="155">
                <template #default="{ row }">{{ timeLabel(row.createdAt) }}</template>
            </el-table-column>
            <el-table-column label="服务器" min-width="140" show-overflow-tooltip>
                <template #default="{ row }">{{ row.nodeDisplayName || row.nodeName || row.nodeId }}</template>
            </el-table-column>
            <el-table-column label="操作" min-width="145">
                <template #default="{ row }">{{ row.resourceType || 'container' }} / {{ row.action }}</template>
            </el-table-column>
            <el-table-column prop="actor" label="操作人" min-width="90" />
            <el-table-column label="状态" width="110">
                <template #default="{ row }">
                    <el-tag :type="row.state === 'confirmed' ? 'success' : row.state === 'rejected' ? 'danger' : 'warning'">{{ stateLabel(row.state) }}</el-tag>
                </template>
            </el-table-column>
            <el-table-column label="传输进度" min-width="150">
                <template #default="{ row }">
                    <template v-if="row.resourceType === 'file' && row.totalBytes !== undefined && row.acknowledgedBytes !== undefined">
                        <el-progress :percentage="filePercentage(row)" />
                        <small>{{ byteLabel(row.acknowledgedBytes) }} / {{ byteLabel(row.totalBytes) }}</small>
                        <small v-if="row.state !== 'confirmed' && row.acknowledgedBytes === row.totalBytes"> · 未确认校验</small>
                    </template>
                    <span v-else>—</span>
                </template>
            </el-table-column>
            <el-table-column label="操作" width="165">
                <template #default="{ row }">
                    <el-button v-if="row.resourceType === 'file' && row.state === 'queued' && row.resourceId" link type="danger" :disabled="busy" @click="cancelCopy(row)">取消排队</el-button>
                    <el-button v-if="row.resourceType === 'file' && row.state === 'unknown' && row.resourceId" link type="primary" :disabled="busy" @click="resumeCopy(row)">恢复传输</el-button>
                    <el-button v-if="canReconcile(row)" link type="primary" :disabled="busy" @click="reconcile(row)">核对任务</el-button>
                    <el-button v-if="hasTask(row) && row.nodeName" link :disabled="busy" @click="openLog(row)">原生日志</el-button>
                </template>
            </el-table-column>
            <el-table-column type="expand">
                <template #default="{ row }">
                    <el-descriptions :column="1" border>
                        <el-descriptions-item label="操作 ID">{{ row.id }}</el-descriptions-item>
                        <el-descriptions-item label="节点 UUID">{{ row.nodeId }}</el-descriptions-item>
                        <el-descriptions-item label="资源 / 任务 ID">{{ row.resourceId || row.containerId || '—' }}</el-descriptions-item>
                        <el-descriptions-item label="结束时间">{{ timeLabel(row.finishedAt) }}</el-descriptions-item>
                    </el-descriptions>
                </template>
            </el-table-column>
        </el-table>
        <template #footer>
            <el-button :disabled="busy" @click="visible = false">关闭</el-button>
            <el-button v-if="before" :loading="busy" @click="load(false)">加载更早记录</el-button>
        </template>
        <TaskLog ref="taskLog" width="75%" />
    </el-dialog>
    <FleetTaskSchedulerDialog v-model="schedulerVisible" />
</template>
<script setup lang="ts">
import { ref, watch, onBeforeUnmount } from 'vue';
import TaskLog from '@/components/log/task/index.vue';
import { fleetOperationPage, fleetReconcileNativeTask, fleetNodeDetail, fleetCancelFileJob, fleetResumeFileJob, fleetFileJob, type FleetOperationRow } from '@/api/modules/fleet';

import FleetTaskSchedulerDialog from './FleetTaskSchedulerDialog.vue';
const schedulerVisible = ref(false);
const visible = defineModel<boolean>({ required: true });
const items = ref<FleetOperationRow[]>([]);
const busy = ref(false);
const error = ref('');
const before = ref('');
const state = ref('');
const resourceType = ref('');
const nodeId = ref('');
const taskLog = ref<InstanceType<typeof TaskLog>>();
const states = [
    {value: 'queued', label: '排队中'}, {value: 'started', label: '已记录意图 / 执行中'}, {value: 'submitted', label: '已提交'},
    {value: 'confirmed', label: '已确认'}, {value: 'rejected', label: '失败 / 拒绝'},
    {value: 'unknown', label: '结果未知'},
];
const resources = [
    {value: 'container', label: '容器'}, {value: 'compose', label: 'Compose'},
    {value: 'app', label: '应用'}, {value: 'backup', label: '备份 / 恢复'},
    {value: 'file', label: '文件传输'}, {value: 'agent', label: '节点升级'}, {value: 'network', label: '网络变更'},
];
function stateLabel(value: string) { return states.find(s => s.value === value)?.label || value; }
function timeLabel(value?: string) { return value ? new Date(value).toLocaleString() : '—'; }
function hasTask(row: FleetOperationRow) {
    return ['compose','app','backup'].includes(row.resourceType || '') && !!row.resourceId &&
        /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(row.resourceId);
}
function canReconcile(row: FleetOperationRow) { return hasTask(row) && ['submitted','started','unknown'].includes(row.state); }
async function load(resetPage: boolean) {
    if (busy.value) return;
    if (!resetPage && !before.value) return;
    busy.value = true; error.value = '';
    try {
        const page = (await fleetOperationPage({ nodeId: nodeId.value.trim(), state: state.value, resourceType: resourceType.value, before: resetPage ? '' : before.value })).data;
        items.value = resetPage ? page.items : [...items.value, ...page.items];
        before.value = page.nextBefore || '';
    } catch {
        if (resetPage) { items.value = []; before.value = ''; }
        error.value = '读取运维记录失败，请检查筛选条件或网络连接。';
    } finally { busy.value = false; }
}
function reset() { return load(true); }
function filePercentage(row: FleetOperationRow) {
    const total = row.totalBytes ?? 0;
    return total > 0 ? Math.min(100, Math.floor(100 * (row.acknowledgedBytes ?? 0) / total)) : (row.state === 'confirmed' ? 100 : 0);
}
function byteLabel(bytes: number) { return (bytes / 1048576).toFixed(1) + ' MiB'; }
// Refresh only the visible first page. Preserve manually loaded history.
let refreshTimer: ReturnType<typeof setInterval> | undefined;
function stopRefresh() { if (refreshTimer !== undefined) clearInterval(refreshTimer); refreshTimer = undefined; }
watch(visible, open => {
    stopRefresh();
    if (open) refreshTimer = setInterval(() => {
        if (!busy.value && items.value.length <= 50) void load(true);
    }, 3000);
}, { immediate: true });
onBeforeUnmount(stopRefresh);
async function reconcile(row: FleetOperationRow) {
    if (busy.value || !canReconcile(row)) return;
    busy.value = true; error.value = '';
    try {
        const next = (await fleetReconcileNativeTask(row.nodeId, row.id)).data;
        if (next.state === 'confirmed' || next.state === 'rejected') {
            items.value = items.value.map(item => item.id === row.id ? {...item, state: next.state} : item);
        } else { error.value = '原生任务仍在执行或未找到记录，不能确认结果。'; }
    } catch { error.value = '无法核对原生任务；不会自动重试原操作。'; }
    finally { busy.value = false; }
    if (!error.value) await load(true);
}
async function cancelCopy(row: FleetOperationRow) {
    if (busy.value || row.state !== 'queued' || !row.resourceId) return;
    busy.value = true; error.value = '';
    try { await fleetCancelFileJob(row.resourceId); }
    catch { error.value = '无法取消，任务可能已经开始执行。'; }
    finally { busy.value = false; }
    if (!error.value) await load(true);
}
async function resumeCopy(row: FleetOperationRow) {
    if (busy.value || row.state !== 'unknown' || !row.resourceId) return;
    busy.value = true; error.value = '';
    try {
        const job = (await fleetFileJob(row.resourceId)).data;
        if (job.overwrite || job.size === 0 || job.state !== 'unknown') {
            error.value = '仅支持不覆盖同名文件、非空且结果未知的持久化传输恢复。'; return;
        }
        await ElMessageBox.confirm('确认恢复原文件传输？将核验源文件哈希与目标临时文件，不覆盖已存在的不同文件。', '恢复传输', {type:'warning'});
        await fleetResumeFileJob(row.resourceId);
    } catch(e) { if (e !== 'cancel' && e !== 'close') error.value = '恢复失败，可能是原节点身份、任务状态或源文件检查点已不可用。'; }
    finally { busy.value = false; }
    if (!error.value) await load(true);
}
async function openLog(row: FleetOperationRow) {
    if (busy.value || !hasTask(row)) return;
    busy.value = true; error.value = '';
    try {
        const node = (await fleetNodeDetail(row.nodeId)).data;
        if (node.id !== row.nodeId || node.name !== row.nodeName || node.state !== 'approved' || node.connectivity !== 'online') {
            error.value = '原节点已不可用，不能读取任务日志。'; return;
        }
        taskLog.value?.openWithTaskID(row.resourceId!, canReconcile(row), node.name, node.id);
    } catch { error.value = '原节点不可用，不能读取日志。'; }
    finally { busy.value = false; }
}
</script>
<style scoped>
.filters { display:flex; gap:12px; flex-wrap:wrap; align-items:center; }
.filters :deep(.el-select), .filters :deep(.el-input) { width:200px; }
.hint { color:var(--el-text-color-secondary); margin:12px 0; }
</style>
