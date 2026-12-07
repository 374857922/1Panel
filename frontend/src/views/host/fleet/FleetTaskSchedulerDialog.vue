<template>
    <el-dialog v-model="visible" title="持久化分布式任务调度" append-to-body width="min(1100px, 96vw)" @open="refresh">
        <el-alert title="任务写入 Core 数据库后由后台执行，关闭浏览器不影响执行。支持 Docker、引用式 Compose、应用和备份任务；结果未知不会自动重放。" type="info" :closable="false" />
        <el-collapse>
            <el-collapse-item title="新建跨节点容器任务">
                <el-button :disabled="busy || !!pending" @click="loadInventory(true)">读取容器清单</el-button>
                <el-button v-if="inventoryAfter" :disabled="busy || !!pending" @click="loadInventory(false)">更多节点</el-button>
                <el-table :data="inventory" :row-key="row => row.nodeId + ':' + row.container.id" max-height="220" @selection-change="selectRows">
                    <el-table-column type="selection" reserve-selection :selectable="() => !pending && !busy" />
                    <el-table-column prop="nodeName" label="节点" />
                    <el-table-column label="容器"><template #default="{ row }">{{ row.container.names.join(', ') }}</template></el-table-column>
                    <el-table-column label="状态"><template #default="{ row }">{{ row.container.state }}</template></el-table-column>
                </el-table>
                <div class="toolbar">
                    <el-select v-model="action" :disabled="busy || !!pending" style="width:130px">
                        <el-option label="启动" value="start" /><el-option label="停止" value="stop" /><el-option label="重启" value="restart" />
                    </el-select>
                    <el-date-picker v-model="runAt" type="datetime" placeholder="立即执行 / 指定首次时间" :disabled="busy || !!pending" />
                    <el-select v-model="intervalSeconds" style="width:160px" :disabled="busy || !!pending">
                        <el-option label="仅执行一次" :value="0" /><el-option label="每 5 分钟" :value="300" /><el-option label="每小时" :value="3600" /><el-option label="每 6 小时" :value="21600" /><el-option label="每 24 小时" :value="86400" /><el-option label="每 7 天" :value="604800" /><el-option label="Cron (UTC)" :value="-1" />
                    </el-select>
                    <el-input v-if="intervalSeconds === -1" v-model="dockerCron" placeholder="0 18 * * * (UTC)" :disabled="busy || !!pending" style="width:200px" />
                    <el-button type="primary" :disabled="busy || (!pending && (!selected.length || selected.length > 50))" @click="submit">{{ pending ? '重试同一请求' : '确认加入队列' }}</el-button>
                </div>
                <p v-if="pending">请求 ID：{{ pending.requestId }}。上次响应未确认，请重试同一请求，不要重新创建。</p>
            </el-collapse-item>
            <el-collapse-item title="原生业务任务（引用式）">
                <el-alert title="只允许节点资源引用，不可粘贴密码、应用参数或 Compose YAML。顺序执行仅在前一个任务确认成功后释放下一任务。" type="warning" :closable="false" />
                <div class="toolbar">
                    <el-select v-model="nativeAction" style="width:220px" :disabled="busy || !!pending">
                        <el-option v-for="op in nativeActions" :key="op" :label="op" :value="op" />
                    </el-select>
                    <el-date-picker v-model="nativeAt" type="datetime" placeholder="指定执行时间" :disabled="busy || !!pending" />
                    <el-input-number v-model="nativePriority" :min="-5" :max="5" :disabled="busy || !!pending || nativeInterval !== 0" />
                    <el-checkbox v-model="sequential" :disabled="busy || !!pending || nativeInterval !== 0">顺序执行 / 失败暂停</el-checkbox>
                    <el-select v-if="nativeAction === 'backup.create'" v-model="nativeInterval" style="width:150px" :disabled="busy || !!pending">
                        <el-option label="仅执行一次" :value="0" /><el-option label="每天备份" :value="86400" /><el-option label="每周备份" :value="604800" /><el-option label="Cron (UTC)" :value="-1" />
                    </el-select>
                    <el-input v-if="nativeInterval === -1" v-model="nativeCron" placeholder="0 18 * * * (UTC)" :disabled="busy || !!pending" style="width:200px" />
                </div>
                <p>目标 JSON 数组（每节点一项；关闭顺序模式后可用 after:[0,1] 指定前置目标下标）：</p>
                <el-input v-model="nativeTargets" type="textarea" :rows="5" :placeholder="nativeExample" :disabled="busy || !!pending" />
                <el-button type="primary" :disabled="busy || !!pending || !nativeTargets.trim()" @click="submitNative">确认提交原生任务</el-button>
            </el-collapse-item>
        </el-collapse>
        <el-alert v-if="pending" :title="'未确认请求 ' + pending.requestId" type="warning" :closable="false" />
        <el-button v-if="pending" :disabled="busy" @click="sendPending">重试同一请求</el-button>
        <el-collapse>
            <el-collapse-item title="周期任务策略">
                <p>停止策略只阻止后续触发；已生成任务需要分别取消。错过超过一小时的周期不会补跑，原任务未确认时跳过重叠触发。</p>
                <el-table :data="policies" row-key="id" max-height="220">
                    <el-table-column prop="id" label="策略 ID" min-width="125" show-overflow-tooltip />
                    <el-table-column prop="action" label="操作" width="90" />
                    <el-table-column prop="targetCount" label="目标数" width="85" />
                    <el-table-column label="调度周期" min-width="135"><template #default="{ row }">{{ row.cron ? row.cron + ' UTC' : row.intervalSeconds / 60 + ' 分钟' }}</template></el-table-column>
                    <el-table-column prop="state" label="状态" width="100" />
                    <el-table-column label="下次触发" min-width="160"><template #default="{ row }">{{ new Date(row.nextAt).toLocaleString() }}</template></el-table-column>
                    <el-table-column prop="lastCode" label="最近结果" min-width="150" show-overflow-tooltip />
                    <el-table-column label="管理" width="90"><template #default="{ row }"><el-button v-if="row.state === 'active'" link type="danger" :disabled="busy" @click="stopPolicy(row)">停止</el-button></template></el-table-column>
                </el-table>
                <el-button v-if="morePolicies" :disabled="busy" @click="loadMorePolicies">更多策略</el-button>
            </el-collapse-item>
        </el-collapse>
        <div class="toolbar">
            <el-select v-model="filter" :disabled="busy" style="width:155px" @change="refresh">
                <el-option v-for="s in states" :key="s" :label="s || '全部状态'" :value="s" />
            </el-select>
            <el-button :disabled="busy" @click="refresh">刷新</el-button>
        </div>
        <el-alert v-if="error" :title="error" type="warning" :closable="false" />
        <el-table v-loading="busy" :data="tasks" row-key="id" max-height="48vh">
            <el-table-column prop="nodeId" label="节点 UUID" min-width="150" show-overflow-tooltip />
            <el-table-column prop="containerId" label="容器 ID" min-width="140" show-overflow-tooltip />
            <el-table-column prop="action" label="操作" min-width="140" />
            <el-table-column prop="priority" label="优先级" width="85" />
            <el-table-column prop="dependsOn" label="前置任务" min-width="130" show-overflow-tooltip />
            <el-table-column prop="state" label="任务状态" width="120" />
            <el-table-column label="升级进度" min-width="180">
                <template #default="{ row }">
                    <el-progress v-if="row.totalBytes" :percentage="Math.min(100, Math.floor((row.acknowledgedBytes || 0) * 100 / row.totalBytes))" :status="row.state === 'confirmed' ? 'success' : undefined" />
                    <span v-if="row.phase">{{ row.phase }}</span>
                    <span v-if="row.totalBytes"> · {{ ((row.acknowledgedBytes || 0)/1048576).toFixed(1) }} / {{ (row.totalBytes/1048576).toFixed(1) }} MiB</span>
                </template>
            </el-table-column>
            <el-table-column prop="attempts" label="认领次数" width="100" />
            <el-table-column label="计划时间" min-width="170"><template #default="{ row }">{{ new Date(row.runAt).toLocaleString() }}</template></el-table-column>
            <el-table-column prop="code" label="结果代码" min-width="145" show-overflow-tooltip />
            <el-table-column label="管理" width="145">
                <template #default="{ row }">
                    <el-button v-if="row.action === 'release.install' || row.action === 'release.distribute'" link type="primary" :disabled="busy" @click="showEvents(row.id)">事件</el-button>
                    <el-button v-if="['queued','claimed'].includes(row.state)" link type="danger" :disabled="busy" @click="cancel(row)">取消</el-button>
                    <el-button v-if="row.state === 'unknown' && !row.acknowledged" link type="warning" :disabled="busy" @click="ack(row)">核查后解除阻塞</el-button>
                </template>
            </el-table-column>
        </el-table>
        <el-button v-if="more" :disabled="busy" @click="loadMore">加载更早记录</el-button>
        <el-dialog v-model="eventsVisible" append-to-body title="升级任务持久化事件" width="min(760px,95vw)">
            <p>{{ eventTask }}</p>
            <el-button :disabled="eventsBusy" @click="loadEvents(false)">刷新事件</el-button>
            <el-alert v-if="eventsError" title="事件读取失败，请刷新" type="error" :closable="false" />
            <el-table :data="events" v-loading="eventsBusy" max-height="420"><el-table-column prop="action" label="事件" min-width="150" /><el-table-column prop="outcome" label="状态" min-width="110" /><el-table-column prop="actor" label="操作者" /><el-table-column label="记录时间" min-width="165"><template #default="{row}">{{ new Date(row.createdAt).toLocaleString() }}</template></el-table-column></el-table>
            <p>仅显示主控实际观察到的阶段，节点停机期间未观测到的阶段不会补造。</p>
            <el-button v-if="eventsMore" :disabled="eventsBusy" @click="loadEvents(true)">更早事件</el-button>
        </el-dialog>
    </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch, onBeforeUnmount } from 'vue';
import { ElMessageBox } from 'element-plus';
import {
    fleetReleaseTaskEvents, type FleetReleaseEvent, fleetContainerInventory, fleetEnqueueTasks, fleetScheduledTasks, fleetCancelTask, fleetAcknowledgeTask,
    fleetCreateTaskPolicy, fleetTaskPolicies, fleetStopTaskPolicy, type FleetScheduledPolicy,
    type FleetInventoryContainer, type FleetAction, type FleetScheduledTask, type FleetScheduledRequest,
} from '@/api/modules/fleet';
const visible = defineModel<boolean>({ required: true });
const busy = ref(false);
const error = ref('');
const inventory = ref<FleetInventoryContainer[]>([]);
const inventoryAfter = ref('');
const selected = ref<FleetInventoryContainer[]>([]);
const action = ref<FleetAction>('restart');
const runAt = ref<Date>();
const intervalSeconds = ref(0);
const dockerCron = ref('');
const nativeCron = ref('');
const pending = ref<FleetScheduledRequest & { intervalSeconds?: number; cron?: string }>();
const nativeActions = ['compose.create','compose.deploy','compose.operate','app.install','app.operate','backup.create','backup.restore'];
const nativeAction = ref('compose.operate');
const nativeTargets = ref('');
const nativeAt = ref<Date>();
const sequential = ref(true);
const nativePriority = ref(0);
const nativeInterval = ref(0);
watch(nativeAction, () => { nativeInterval.value = 0; });
const nativeExample = computed(() => JSON.stringify([{ nodeId: '节点UUID', body: ({
    'compose.create': {name:'web',from:'path',path:'/opt/compose/web/docker-compose.yml'},
    'compose.deploy': {name:'web',from:'template',template:1},
    'compose.operate': {name:'web',path:'/opt/compose/web/docker-compose.yml',operation:'restart'},
    'app.install': {name:'redis',appKey:'redis',version:'7.2'},
    'app.operate': {installId:1,operate:'upgrade',expectedName:'redis',expectedAppKey:'redis',expectedVersion:'7.0',targetVersion:'7.2'},
    'backup.create': {type:'app',name:'redis'},
    'backup.restore': {type:'app',name:'redis',file:'app/redis/example.tar.gz',backupRecordID:1,downloadAccountID:1},
} as Record<string, Record<string,unknown>>)[nativeAction.value] }], null, 2));
const policies = ref<FleetScheduledPolicy[]>([]);
const morePolicies = ref(false);
const tasks = ref<FleetScheduledTask[]>([]);
const filter = ref('');
const more = ref(false);
const states = ['', 'queued', 'claimed', 'dispatching', 'confirmed', 'unknown', 'rejected', 'cancelled'];
function selectRows(rows: FleetInventoryContainer[]) { selected.value = rows; }
async function perform(fn: () => Promise<void>) {
    if (busy.value) return;
    busy.value = true; error.value = '';
    try { await fn(); }
    catch { error.value = '操作未确认。请检查主控是否启用 TASK_SCHEDULER、网络和任务状态。'; }
    finally { busy.value = false; }
}
async function read(reset: boolean) {
    const { data } = await fleetScheduledTasks(filter.value, reset ? '' : tasks.value[tasks.value.length - 1]?.id || '');
    tasks.value = reset ? data : [...tasks.value, ...data];
    more.value = data.length === 100;
}
async function readPolicies(reset: boolean) {
    const { data } = await fleetTaskPolicies(reset ? '' : policies.value[policies.value.length - 1]?.id || '');
    policies.value = reset ? data : [...policies.value, ...data];
    morePolicies.value = data.length === 100;
}
const refresh = () => perform(async () => { await read(true); await readPolicies(true); });
const loadMorePolicies = () => perform(() => readPolicies(false));
const loadMore = () => perform(() => read(false));
const loadInventory = (reset: boolean) => perform(async () => {
    const { data } = await fleetContainerInventory(reset ? '' : inventoryAfter.value);
    inventory.value = reset ? data.containers : [...inventory.value, ...data.containers];
    inventoryAfter.value = data.nextAfter || '';
});
async function confirm(message: string) {
    try { await ElMessageBox.confirm(message, '任务调度', { type: 'warning' }); return true; }
    catch { return false; }
}
async function submit() {
    if (!pending.value) {
        if (!selected.value.length || selected.value.length > 50) return;
        if (intervalSeconds.value === -1 && !dockerCron.value.trim()) { error.value = '请输入 UTC Cron 表达式'; return; }
        if (!await confirm('确认提交 ' + selected.value.length + ' 个容器的 ' + action.value + ' 操作？' + (intervalSeconds.value === -1 ? ' Cron UTC: ' + dockerCron.value : intervalSeconds.value ? ' 每 ' + intervalSeconds.value / 60 + ' 分钟重复执行。' : ''))) return;
        pending.value = { requestId: crypto.randomUUID(), action: action.value, targets: selected.value.map(row => ({ nodeId: row.nodeId, containerId: row.container.id })), ...(runAt.value ? { runAt: runAt.value.toISOString() } : {}), ...(intervalSeconds.value === -1 ? { cron: dockerCron.value.trim() } : intervalSeconds.value ? { intervalSeconds: intervalSeconds.value } : {}) };
    }
    await sendPending();
}
async function submitNative() {
    if (pending.value) return;
    if (nativeInterval.value === -1 && !nativeCron.value.trim()) { error.value = '请输入 UTC Cron 表达式'; return; }
    let targets: FleetScheduledRequest['targets'];
    try {
        targets = JSON.parse(nativeTargets.value);
        if (!Array.isArray(targets) || !targets.length || targets.length > 50 || targets.some(t => !t || typeof t.nodeId !== 'string' || !t.body || typeof t.body !== 'object' || Array.isArray(t.body))) throw Error();
    } catch { error.value = '请填写有效的目标 JSON 数组（节点 UUID 和引用 body）。'; return; }
    if (!await confirm('确认执行 ' + nativeAction.value + '，涉及 ' + targets.length + ' 台节点？请核查备份和业务影响。')) return;
    pending.value = { requestId: crypto.randomUUID(), action: nativeAction.value, targets, confirm: true, ...(nativeAt.value ? {runAt:nativeAt.value.toISOString()} : {}), ...(nativeInterval.value === -1 ? {cron:nativeCron.value.trim()} : nativeInterval.value ? {intervalSeconds:nativeInterval.value} : {sequential:sequential.value,priority:nativePriority.value}) };
    await sendPending();
}
async function sendPending() {
    if (!pending.value) return;
    await perform(async () => {
        const request = pending.value!;
        if (request.intervalSeconds || request.cron) await fleetCreateTaskPolicy(request);
        else await fleetEnqueueTasks(request);
        pending.value = undefined;
        await read(true);
        await readPolicies(true);
    });
}
async function stopPolicy(row: FleetScheduledPolicy) {
    if (!await confirm('停止周期策略？已经生成的任务不会自动取消。')) return;
    await perform(async () => { await fleetStopTaskPolicy(row.id); await readPolicies(true); });
}
async function cancel(row: FleetScheduledTask) {
    if (!await confirm('仅取消尚未派发的任务，确认取消？')) return;
    await perform(async () => { await fleetCancelTask(row.id); await read(true); });
}
async function ack(row: FleetScheduledTask) {
    if (!await confirm('确认已核查目标机、确认原操作不再运行？解除阻塞不会重试原操作，也不会标记成功。')) return;
    await perform(async () => { await fleetAcknowledgeTask(row.id); await read(true); });
}
let timer: ReturnType<typeof setInterval> | undefined;
function stop() { if (timer) clearInterval(timer); timer = undefined; }
watch(visible, open => { stop(); if (open) timer = setInterval(() => { if (tasks.value.length <= 100 && policies.value.length <= 100 && !busy.value && !pending.value) void refresh(); }, 5000); });
onBeforeUnmount(stop);

const eventsVisible = ref(false);
const eventsBusy = ref(false);
const eventsError = ref(false);
const eventTask = ref('');
const events = ref<FleetReleaseEvent[]>([]);
const eventsMore = ref(false);
async function loadEvents(append: boolean) {
    if (!eventTask.value || eventsBusy.value) return;
    eventsBusy.value = true; eventsError.value = false;
    const task = eventTask.value;
    try {
        const before = append && events.value.length ? events.value[events.value.length-1].id : 0;
        const { data } = await fleetReleaseTaskEvents(task,before);
        if (eventTask.value !== task) return;
        events.value = append ? [...events.value,...data] : data;
        eventsMore.value = data.length === 100;
    } catch { eventsError.value = true; } finally { eventsBusy.value = false; }
}
async function showEvents(id: string) {
    if (eventsBusy.value) return;
    eventTask.value = id; events.value = []; eventsMore.value = false; eventsVisible.value = true;
    await loadEvents(false);
}
</script>
<style scoped>
.toolbar { display: flex; gap: 10px; flex-wrap: wrap; margin: 12px 0; }
</style>
