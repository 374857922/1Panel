<template>
    <el-dialog v-model="visible" title="多服务器备份策略中心" width="min(1180px, 96vw)" append-to-body @open="reset" :close-on-click-modal="false">
        <div class="filters">
            <el-tag v-if="target">单节点：{{ target.displayName || target.name }}</el-tag>
            <el-select v-else v-model="group" clearable placeholder="全部分组" :disabled="busy" @change="reset">
                <el-option v-for="item in groups" :key="item" :label="item" :value="item" />
            </el-select>
            <el-input v-model="query" clearable placeholder="策略名称" :disabled="busy" @keyup.enter="reset" />
            <el-button :disabled="busy" @click="reset">查询 / 刷新</el-button>
            <el-button :disabled="busy || cursors.length <= 1" @click="previousNodes">上一组节点</el-button>
            <el-button :disabled="busy || !nextAfter" @click="nextNodes">下一组节点</el-button>
        </div>
        <p class="hint">每组最多 8 台节点。按原生计划任务分页，每台每页 50 条，仅展示备份类任务；支持直接启停、编辑调度与保留参数（带表达式与备份账号前置校验）及确认删除，高级参数可进入节点原生计划任务页面。</p>
        <div class="filters">
            <el-button :disabled="busy || page <= 1" @click="page--; load()">上一页策略</el-button>
            <el-button :disabled="busy || !nodes.some(n => n.nativeTotal > page * 50)" @click="page++; load()">下一页策略</el-button>
            <span>原生任务页 {{ page }} · 当前页备份策略 {{ rows.length }} 项</span>
        </div>
        <el-alert v-if="error" :title="error" type="warning" :closable="false" />
        <el-table :data="nodes" row-key="nodeId" max-height="170">
            <el-table-column label="节点"><template #default="{row}">{{ row.displayName || row.name }}</template></el-table-column>
            <el-table-column prop="state" label="读取状态" />
            <el-table-column label="原生任务总数"><template #default="{row}">{{ row.state === 'online' ? row.nativeTotal : '—' }}</template></el-table-column>
            <el-table-column prop="code" label="说明" />
            <el-table-column label="管理" width="135"><template #default="{row}"><el-button link type="primary" :disabled="busy || row.state !== 'online'" @click="openNative(row)">计划任务管理</el-button></template></el-table-column>
        </el-table>
        <el-table :data="rows" :row-key="rowKey" v-loading="busy" max-height="40vh" empty-text="当前原生任务页没有备份策略">
            <el-table-column prop="nodeName" label="节点" min-width="120" />
            <el-table-column prop="policy.name" label="策略" min-width="140" />
            <el-table-column label="类型" min-width="85"><template #default="{row}">{{ typeLabel(row.policy.type) }}</template></el-table-column>
            <el-table-column prop="policy.spec" label="调度表达式" min-width="120" />
            <el-table-column prop="policy.status" label="状态" min-width="80" />
            <el-table-column prop="policy.retainCopies" label="保留份数" width="85" />
            <el-table-column label="备份账户" min-width="115" show-overflow-tooltip><template #default="{row}">{{ row.policy.sourceAccounts?.join('、') || '—' }}</template></el-table-column>
            <el-table-column label="最近执行" min-width="150"><template #default="{row}">{{ row.policy.lastRecordTime || '—' }}<br/>{{ row.policy.lastRecordStatus || '—' }}</template></el-table-column>
            <el-table-column label="操作" width="225" fixed="right">
                <template #default="{row}">
                    <el-button link type="primary" :disabled="busy || mutating" @click="openRuns(row)">历史</el-button>
                    <el-button link type="primary" :disabled="busy || mutating" @click="toggleStatus(row)">{{ row.policy.status === 'Enable' ? '停用' : '启用' }}</el-button>
                    <el-button link type="primary" :disabled="busy || mutating" @click="openEdit(row)">编辑</el-button>
                    <el-button link type="danger" :disabled="busy || mutating" @click="openDelete(row)">删除</el-button>
                </template>
            </el-table-column>
        </el-table>
        <el-dialog v-model="historyVisible" append-to-body width="min(760px, 95vw)" :title="history ? history.nodeName + ' / ' + history.policy.name : '执行历史'">
            <div class="filters">
                <el-select v-model="days" :disabled="historyBusy" @change="historyPage = 1; loadRuns()">
                    <el-option :value="7" label="最近 7 天" /><el-option :value="30" label="最近 30 天" /><el-option :value="90" label="最近 90 天" />
                </el-select>
                <el-button :disabled="historyBusy" @click="loadRuns">刷新</el-button>
            </div>
            <el-alert v-if="historyError" :title="historyError" type="warning" :closable="false" />
            <el-table :data="runs" v-loading="historyBusy" max-height="45vh" row-key="id">
                <el-table-column prop="startTime" label="执行时间" min-width="150" />
                <el-table-column prop="status" label="结果" />
                <el-table-column prop="interval" label="耗时（秒）" />
            </el-table>
            <el-pagination v-model:current-page="historyPage" :page-size="20" :total="historyTotal" layout="prev, pager, next, total" :disabled="historyBusy" @current-change="loadRuns" />
        </el-dialog>
        <el-dialog v-model="editVisible" append-to-body width="min(520px, 95vw)" :title="editing ? '编辑备份策略 · ' + editing.nodeName + ' / ' + editing.policy.name : '编辑备份策略'">
            <el-form label-width="110px">
                <el-form-item label="Cron 表达式">
                    <el-input v-model="editForm.spec" placeholder="例如 0 2 * * *" :disabled="mutating" />
                </el-form-item>
                <el-form-item label="保留份数">
                    <el-input-number v-model="editForm.retainCopies" :min="1" :max="1000" :disabled="mutating" />
                </el-form-item>
                <el-form-item label="失败重试次数">
                    <el-input-number v-model="editForm.retryTimes" :min="0" :max="5" :disabled="mutating" />
                </el-form-item>
                <el-form-item label="超时时间（秒）">
                    <el-input-number v-model="editForm.timeout" :min="60" :max="86400" :step="60" :disabled="mutating" />
                </el-form-item>
            </el-form>
            <p class="hint">提交前将自动核对节点策略身份、原生 Cron 表达式合法性与已绑定的备份账号有效性，不会修改或暴露加密凭据。</p>
            <template #footer>
                <el-button :disabled="mutating" @click="editVisible = false">取消</el-button>
                <el-button type="primary" :loading="mutating" @click="submitEdit">校验并保存</el-button>
            </template>
        </el-dialog>
        <el-dialog v-model="deleteVisible" append-to-body width="min(480px, 95vw)" title="确认删除备份策略">
            <p v-if="deleting">即将删除节点 <strong>{{ deleting.nodeName }}</strong> 上的备份策略 <strong>{{ deleting.policy.name }}</strong>（{{ typeLabel(deleting.policy.type) }}）。此操作不可撤销。</p>
            <div class="delete-options">
                <el-checkbox v-model="deleteForm.cleanData" :disabled="mutating">同时清理本地备份记录及数据</el-checkbox>
                <el-checkbox v-model="deleteForm.cleanRemoteData" :disabled="mutating">同时清理远端存储备份数据</el-checkbox>
            </div>
            <template #footer>
                <el-button :disabled="mutating" @click="deleteVisible = false">取消</el-button>
                <el-button type="danger" :loading="mutating" @click="submitDelete">确认删除</el-button>
            </template>
        </el-dialog>
        <template #footer><el-button @click="visible=false">关闭</el-button></template>
    </el-dialog>
</template>
<script setup lang="ts">
import { computed, reactive, ref, watch, onBeforeUnmount } from 'vue';
import { ElMessageBox } from 'element-plus';
import {
    fleetBackupInventory,
    fleetBackupRuns,
    fleetBackupPolicyStatus,
    fleetBackupPolicyUpdate,
    fleetBackupPolicyDelete,
    type FleetBackupNode,
    type FleetBackupPolicy,
    type FleetBackupRun,
    type FleetNode,
} from '@/api/modules/fleet';
import { MsgError, MsgSuccess } from '@/utils/message';
import bus from '@/global/bus';

const visible = defineModel<boolean>({ required: true });
const props = defineProps<{ groups: string[]; target?: FleetNode }>();
type Row = { nodeId: string; nodeName: string; policy: FleetBackupPolicy };
const group = ref(''), query = ref(''), page = ref(1), cursors = ref(['']), nextAfter = ref('');
const nodes = ref<FleetBackupNode[]>([]), busy = ref(false), mutating = ref(false), error = ref('');
const rows = computed<Row[]>(() => nodes.value.flatMap((n) => n.policies.map((policy) => ({ nodeId: n.nodeId, nodeName: n.displayName || n.name, policy }))));
const rowKey = (row: Row) => row.nodeId + ':' + row.policy.id;
const typeLabel = (type: string) => ({ directory: '目录', app: '应用', website: '网站', database: '数据库', snapshot: '系统快照' } as Record<string, string>)[type] || type;
let generation = 0, historyGeneration = 0;

async function load() {
    if (busy.value) return;
    const token = ++generation;
    busy.value = true;
    error.value = '';
    nodes.value = [];
    nextAfter.value = '';
    try {
        const data = (await fleetBackupInventory({ nodeId: props.target?.id, group: props.target ? '' : group.value, after: props.target ? '' : cursors.value[cursors.value.length - 1], q: query.value.trim(), page: page.value })).data;
        if (token !== generation) return;
        nodes.value = data.nodes || [];
        nextAfter.value = data.nextAfter || '';
    } catch {
        if (token === generation) error.value = '读取备份策略失败，请检查节点连接。';
    } finally {
        if (token === generation) busy.value = false;
    }
}
function reset() { generation++; busy.value = false; page.value = 1; cursors.value = ['']; void load(); }
function previousNodes() { if (cursors.value.length > 1) { cursors.value.pop(); page.value = 1; void load(); } }
function nextNodes() { if (nextAfter.value) { cursors.value.push(nextAfter.value); page.value = 1; void load(); } }
function openNative(node: FleetBackupNode) { bus.emit('fleet:open-node', { name: node.name, nodeId: node.nodeId, route: 'CronjobItem' }); }

const historyVisible = ref(false), historyBusy = ref(false), historyError = ref(''), history = ref<Row>();
const days = ref(30), historyPage = ref(1), historyTotal = ref(0), runs = ref<FleetBackupRun[]>([]);
function openRuns(row: Row) { historyGeneration++; historyBusy.value = false; history.value = row; historyPage.value = 1; days.value = 30; historyVisible.value = true; void loadRuns(); }
async function loadRuns() {
    if (!history.value || historyBusy.value) return;
    const token = ++historyGeneration, target = history.value;
    historyBusy.value = true;
    historyError.value = '';
    runs.value = [];
    historyTotal.value = 0;
    try {
        const data = (await fleetBackupRuns(target.nodeId, target.policy, historyPage.value, days.value)).data;
        if (token !== historyGeneration) return;
        runs.value = data.items || [];
        historyTotal.value = data.total;
    } catch {
        if (token === historyGeneration) historyError.value = '策略可能已修改、删除，或节点不可达。请刷新策略列表。';
    } finally {
        if (token === historyGeneration) historyBusy.value = false;
    }
}

async function toggleStatus(row: Row) {
    if (mutating.value) return;
    const nextStatus: 'Enable' | 'Disable' = row.policy.status === 'Enable' ? 'Disable' : 'Enable';
    try {
        await ElMessageBox.confirm(
            `确认${nextStatus === 'Enable' ? '启用' : '停用'}节点 ${row.nodeName} 上的备份策略 ${row.policy.name}？`,
            '切换备份策略状态',
            { confirmButtonText: '确认', cancelButtonText: '取消', type: 'warning' },
        );
    } catch {
        return;
    }
    mutating.value = true;
    try {
        await fleetBackupPolicyStatus(row.nodeId, row.policy, nextStatus);
        MsgSuccess(`备份策略已${nextStatus === 'Enable' ? '启用' : '停用'}。`);
        await load();
    } catch {
        MsgError('更新备份策略状态失败，策略可能已变更或节点不可达。');
    } finally {
        mutating.value = false;
    }
}

const editVisible = ref(false);
const editing = ref<Row>();
const editForm = reactive({ spec: '', retainCopies: 7, retryTimes: 0, timeout: 3600 });
function openEdit(row: Row) {
    editing.value = row;
    editForm.spec = row.policy.spec || '';
    editForm.retainCopies = Math.max(1, row.policy.retainCopies || 1);
    editForm.retryTimes = Math.max(0, row.policy.retryTimes || 0);
    editForm.timeout = Math.max(60, row.policy.timeout || 3600);
    editVisible.value = true;
}
async function submitEdit() {
    if (!editing.value || mutating.value) return;
    mutating.value = true;
    try {
        await fleetBackupPolicyUpdate(editing.value.nodeId, editing.value.policy, {
            spec: editForm.spec.trim(),
            retainCopies: editForm.retainCopies,
            retryTimes: editForm.retryTimes,
            timeout: editForm.timeout,
        });
        MsgSuccess('备份策略已通过校验并更新。');
        editVisible.value = false;
        await load();
    } catch {
        MsgError('保存备份策略失败，请检查 Cron 表达式、目标节点备份账号及策略状态。');
    } finally {
        mutating.value = false;
    }
}

const deleteVisible = ref(false);
const deleting = ref<Row>();
const deleteForm = reactive({ cleanData: false, cleanRemoteData: false });
function openDelete(row: Row) {
    deleting.value = row;
    deleteForm.cleanData = false;
    deleteForm.cleanRemoteData = false;
    deleteVisible.value = true;
}
async function submitDelete() {
    if (!deleting.value || mutating.value) return;
    mutating.value = true;
    try {
        await fleetBackupPolicyDelete(deleting.value.nodeId, deleting.value.policy, {
            cleanData: deleteForm.cleanData,
            cleanRemoteData: deleteForm.cleanRemoteData,
            confirm: true,
        });
        MsgSuccess('备份策略已删除。');
        deleteVisible.value = false;
        await load();
    } catch {
        MsgError('删除备份策略失败，策略可能已变更或节点不可达。');
    } finally {
        mutating.value = false;
    }
}

watch(visible, (open) => {
    if (!open) {
        generation++;
        busy.value = false;
        historyVisible.value = false;
        editVisible.value = false;
        deleteVisible.value = false;
    }
});
watch(historyVisible, (open) => { if (!open) { historyGeneration++; historyBusy.value = false; } });
onBeforeUnmount(() => { generation++; historyGeneration++; });
</script>
<style scoped>
.filters { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; margin: 10px 0; }
.filters :deep(.el-input), .filters :deep(.el-select) { width: 190px; }
.hint { font-size: 12px; color: var(--el-text-color-secondary); line-height: 1.6; }
.delete-options { display: flex; flex-direction: column; gap: 8px; margin-top: 12px; }
</style>
