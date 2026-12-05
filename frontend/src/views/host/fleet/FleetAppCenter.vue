<template>
    <el-dialog v-model="visible" title="跨服务器应用管理" width="min(1150px, 96vw)" append-to-body :close-on-click-modal="false" @open="initialize">
        <el-tabs v-model="tab">
            <el-tab-pane label="已安装应用" name="installed">
                <div class="filters">
                    <el-select v-model="group" clearable placeholder="全部分组" :disabled="busy" @change="reset">
                        <el-option v-for="item in groups" :key="item" :label="item" :value="item" />
                    </el-select>
                    <el-input v-model="query" placeholder="应用实例名称" clearable :disabled="busy" @keyup.enter="reset" />
                    <el-button :disabled="busy" @click="reset">查询</el-button>
                    <el-button :disabled="busy || cursors.length < 2" @click="previousNodes">上一组节点</el-button>
                    <el-button :disabled="busy || !nextAfter" @click="nextNodes">下一组节点</el-button>
                </div>
                <p class="hint">每组最多 8 台节点，每台每页 20 个应用。选择每台节点的一个实例执行批量操作。</p>
                <div class="filters">
                    <el-button :disabled="busy || appPage <= 1" @click="appPage--; load()">上一页应用</el-button>
                    <el-button :disabled="busy || !hasMoreApps" @click="appPage++; load()">下一页应用</el-button>
                    <span>应用页 {{ appPage }} · 已选 {{ selection.length }} 个实例</span>
                </div>
                <el-table :data="nodes" row-key="nodeId" max-height="180">
                    <el-table-column prop="name" label="节点" />
                    <el-table-column prop="state" label="查询状态" />
                    <el-table-column prop="total" label="应用数量" />
                    <el-table-column prop="code" label="说明" />
                </el-table>
                <el-table ref="table" :data="rows" :row-key="rowKey" max-height="42vh" v-loading="busy" @selection-change="onSelection">
                    <el-table-column type="selection" width="45" />
                    <el-table-column prop="nodeName" label="节点" min-width="130" />
                    <el-table-column prop="app.name" label="实例" min-width="140" />
                    <el-table-column prop="app.appKey" label="应用" min-width="100" />
                    <el-table-column prop="app.version" label="版本" min-width="110" />
                    <el-table-column prop="app.status" label="状态" min-width="105" />
                    <el-table-column prop="app.httpPort" label="端口" width="90" />
                </el-table>
                <div class="filters">
                    <el-select v-model="operation" :disabled="busy">
                        <el-option v-for="item in operations" :key="item.value" :label="item.label" :value="item.value" />
                    </el-select>
                    <el-input v-if="operation === 'upgrade'" v-model="upgradeVersion" placeholder="目标版本" :disabled="busy" />
                    <el-button :disabled="busy || !selection.length" @click="operate(true)">预检查</el-button>
                    <el-button type="primary" :disabled="busy || !selection.length" @click="operate(false)">执行</el-button>
                </div>
                <p class="hint">升级默认先备份；卸载不会主动删除数据库、备份或镜像。各节点原生 Agent 仍执行其依赖检查。</p>
            </el-tab-pane>
            <el-tab-pane label="批量安装" name="install">
                <p class="hint">请在多服务器管理页选择目标节点后打开本窗口。各节点必须已有对应应用商店版本。</p>
                <el-form label-width="110px" :disabled="busy">
                    <el-form-item label="应用标识"><el-input v-model="install.key" placeholder="例如 nginx、redis" /></el-form-item>
                    <el-form-item label="版本"><el-input v-model="install.version" placeholder="应用商店中的准确版本" /></el-form-item>
                    <el-form-item label="实例名称"><el-input v-model="install.name" /></el-form-item>
                    <el-form-item label="公共参数"><el-input v-model="install.params" type="textarea" :rows="5" placeholder="原生应用 params JSON 对象，不需要填写 appDetailId" /></el-form-item>
                    <el-form-item label="允许外部端口"><el-switch v-model="install.allowPort" /></el-form-item>
                    <el-form-item v-for="node in installNodes" :key="node.id" :label="node.displayName || node.name">
                        <el-input v-model="overrides[node.id]" type="textarea" :rows="3" placeholder="此节点完整 params JSON；留空使用公共参数" />
                    </el-form-item>
                </el-form>
                <div class="filters">
                    <span>目标 {{ installNodes.length }} 台</span>
                    <el-button :disabled="busy || !installNodes.length" @click="installApps(true)">预检查</el-button>
                    <el-button type="primary" :disabled="busy || !installNodes.length" @click="installApps(false)">安装</el-button>
                </div>
                <p class="hint">预检查解析各节点应用版本 ID，不保证端口、依赖和资源足够。完整安装参数仍由原生 Agent 校验。</p>
            </el-tab-pane>
        </el-tabs>
        <el-alert v-if="error" :title="error" type="warning" :closable="false" />
        <el-table v-if="results.length" :data="results" row-key="nodeId" max-height="240">
            <el-table-column label="目标节点"><template #default="{row}">{{ resultNames[row.nodeId] || row.nodeId }}</template></el-table-column>
            <el-table-column prop="state" label="结果" width="130" />
            <el-table-column prop="code" label="说明" />
            <el-table-column label="任务" width="125">
                <template #default="{row}">
                    <el-button v-if="row.taskId && ['submitted','started','unknown'].includes(row.state)" link :disabled="busy" @click="reconcile(row)">核对任务</el-button>
                </template>
            </el-table-column>
        </el-table>
        <template #footer><el-button :disabled="busy" @click="visible = false">关闭</el-button></template>
    </el-dialog>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue';
import { fleetAppInventory, fleetBatchNative, fleetReconcileNativeTask, type FleetAppNode, type FleetAppSummary, type FleetNode, type FleetBatchOperationResult, type FleetNativeAction } from '@/api/modules/fleet';
const props = defineProps<{ groups: string[]; targets: FleetNode[] }>();
const visible = defineModel<boolean>({ required: true });
type Row = { nodeId: string; nodeName: string; app: FleetAppSummary };
const tab = ref('installed');
const busy = ref(false);
const error = ref('');
const group = ref('');
const query = ref('');
const appliedQuery = ref('');
const cursors = ref(['']);
const nextAfter = ref('');
const appPage = ref(1);
const nodes = ref<FleetAppNode[]>([]);
const rows = computed<Row[]>(() => nodes.value.flatMap(n => n.apps.map(app => ({ nodeId: n.nodeId, nodeName: n.name, app }))));
const hasMoreApps = computed(() => nodes.value.some(n => n.total > appPage.value * 20));
const selection = ref<Row[]>([]);
const table = ref<{ clearSelection: () => void }>();
const operation = ref('start');
const upgradeVersion = ref('');
const operations = [{value:'start',label:'启动'},{value:'stop',label:'停止'},{value:'restart',label:'重启'},{value:'rebuild',label:'重建'},{value:'upgrade',label:'升级'},{value:'delete',label:'卸载'},{value:'sync',label:'同步状态'}];
const installNodes = ref<FleetNode[]>([]);
const install = ref({key:'',version:'',name:'',params:'{}',allowPort:false});
const overrides = ref<Record<string,string>>({});
const results = ref<FleetBatchOperationResult[]>([]);
const resultNames = ref<Record<string,string>>({});
function rowKey(row: Row) { return row.nodeId + ':' + row.app.id; }
function onSelection(value: Row[]) { selection.value = value; }
async function load() {
    if (busy.value) return;
    busy.value = true; error.value = ''; table.value?.clearSelection(); selection.value = [];
    try {
        const page = (await fleetAppInventory({after:cursors.value.at(-1),group:group.value,page:appPage.value,q:appliedQuery.value})).data;
        nodes.value = page.nodes; nextAfter.value = page.nextAfter || '';
    } catch { nodes.value = []; nextAfter.value = ''; error.value = '读取应用清单失败。'; }
    finally { busy.value = false; }
}
function reset() { if (busy.value) return; appliedQuery.value = query.value.trim(); cursors.value = ['']; appPage.value = 1; return load(); }
function previousNodes() { if (busy.value || cursors.value.length < 2) return; cursors.value.pop(); appPage.value = 1; return load(); }
function nextNodes() { if (busy.value || !nextAfter.value) return; cursors.value.push(nextAfter.value); appPage.value = 1; return load(); }
function initialize() {
    if (busy.value) return;
    installNodes.value = props.targets.slice();
    overrides.value = Object.fromEntries(installNodes.value.map(n => [n.id,'']));
    install.value = {key:'',version:'',name:'',params:'{}',allowPort:false}; results.value = [];
    tab.value = 'installed'; void reset();
}
async function dispatch(action: FleetNativeAction, targets: Array<{nodeId:string;body:object}>, names: Record<string,string>, dryRun: boolean) {
    if (busy.value || !targets.length) return;
    busy.value = true; error.value = ''; results.value = []; resultNames.value = names;
    try {
        const preview = (await fleetBatchNative(action,targets,true,false)).data;
        results.value = preview;
        if (dryRun || preview.length !== targets.length || preview.some(r => r.state !== 'ready')) return;
        if (!window.confirm('已完成预检查。确认在 ' + targets.length + ' 台服务器执行 ' + (action === 'app.install' ? '安装' : operation.value) + '？')) return;
        try { results.value = (await fleetBatchNative(action,targets,false,true)).data; }
        catch { results.value = targets.map(t => ({nodeId:t.nodeId,state:'unknown',code:'REQUEST_UNCONFIRMED'})); }
    } catch { error.value = '预检查失败，未提交实际操作。'; }
    finally { busy.value = false; }
}
function operate(dryRun:boolean) {
    if (new Set(selection.value.map(r => r.nodeId)).size !== selection.value.length) { error.value = '每台节点只能选择一个实例。'; return; }
    if (operation.value === 'upgrade' && !upgradeVersion.value.trim()) { error.value = '请输入目标版本。'; return; }
    const targets = selection.value.map(r => ({nodeId:r.nodeId,body:{
        installId:r.app.id, operate:operation.value, expectedName:r.app.name, expectedAppKey:r.app.appKey,
        expectedVersion:r.app.version, ...(operation.value === 'upgrade' ? {targetVersion:upgradeVersion.value.trim(),backup:true,pullImage:true} : {}),
        forceDelete:false,deleteBackup:false,deleteImage:false,deleteDB:false,
    }}));
    return dispatch('app.operate',targets,Object.fromEntries(selection.value.map(r => [r.nodeId,r.nodeName])),dryRun);
}
function installApps(dryRun:boolean) {
    try {
        if (!install.value.key.trim() || !install.value.version.trim() || !install.value.name.trim()) throw Error();
        const targets = installNodes.value.map(n => {
            const params = JSON.parse(overrides.value[n.id] || install.value.params);
            if (!params || typeof params !== 'object' || Array.isArray(params)) throw Error();
            return {nodeId:n.id,body:{appKey:install.value.key.trim(),version:install.value.version.trim(),name:install.value.name.trim(),params,allowPort:install.value.allowPort}};
        });
        return dispatch('app.install',targets,Object.fromEntries(installNodes.value.map(n => [n.id,n.displayName || n.name])),dryRun);
    } catch { error.value = '请填写应用标识、版本、实例名称和有效参数 JSON。'; }
}
async function reconcile(row:FleetBatchOperationResult) {
    if (busy.value || !row.operationId) return;
    busy.value = true; error.value = '';
    try {
        const next = (await fleetReconcileNativeTask(row.nodeId,row.operationId)).data;
        results.value = results.value.map(r => r.operationId === row.operationId ? next : r);
    } catch { error.value = '任务核对失败，不会重新执行原操作。'; }
    finally { busy.value = false; }
}
</script>
<style scoped>
.filters { display:flex; flex-wrap:wrap; align-items:center; gap:10px; margin:10px 0; }
.filters :deep(.el-select), .filters :deep(.el-input) { width:190px; }
.hint { color:var(--el-text-color-secondary); margin:10px 0; }
</style>
