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
        <p class="hint">每组最多 8 台节点。按原生计划任务分页，每台每页 50 条，仅展示备份类任务；空页不代表没有备份策略。修改、创建和删除复用各节点原生计划任务页面。</p>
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
            <el-table-column prop="policy.name" label="策略" min-width="150" />
            <el-table-column label="类型" min-width="90"><template #default="{row}">{{ typeLabel(row.policy.type) }}</template></el-table-column>
            <el-table-column prop="policy.spec" label="调度表达式" min-width="125" />
            <el-table-column prop="policy.status" label="状态" min-width="85" />
            <el-table-column prop="policy.retainCopies" label="保留份数" width="90" />
            <el-table-column label="备份账户" min-width="120" show-overflow-tooltip><template #default="{row}">{{ row.policy.sourceAccounts?.join('、') || '—' }}</template></el-table-column>
            <el-table-column label="最近执行" min-width="155"><template #default="{row}">{{ row.policy.lastRecordTime || '—' }}<br/>{{ row.policy.lastRecordStatus || '—' }}</template></el-table-column>
            <el-table-column label="操作" width="100"><template #default="{row}"><el-button link type="primary" :disabled="busy" @click="openRuns(row)">执行历史</el-button></template></el-table-column>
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
        <template #footer><el-button @click="visible=false">关闭</el-button></template>
    </el-dialog>
</template>
<script setup lang="ts">
import { computed, ref, watch, onBeforeUnmount } from 'vue';
import { fleetBackupInventory, fleetBackupRuns, type FleetBackupNode, type FleetBackupPolicy, type FleetBackupRun, type FleetNode } from '@/api/modules/fleet';
import bus from '@/global/bus';
const visible=defineModel<boolean>({required:true});
const props=defineProps<{ groups: string[]; target?: FleetNode }>();
type Row={nodeId:string;nodeName:string;policy:FleetBackupPolicy};
const group=ref(''),query=ref(''),page=ref(1),cursors=ref(['']),nextAfter=ref('');
const nodes=ref<FleetBackupNode[]>([]),busy=ref(false),error=ref('');
const rows=computed<Row[]>(()=>nodes.value.flatMap(n=>n.policies.map(policy=>({nodeId:n.nodeId,nodeName:n.displayName||n.name,policy}))));
const rowKey=(row:Row)=>row.nodeId+':'+row.policy.id;
const typeLabel=(type:string)=>({directory:'目录',app:'应用',website:'网站',database:'数据库',snapshot:'系统快照'} as Record<string,string>)[type]||type;
let generation=0,historyGeneration=0;
async function load(){
    if(busy.value)return;
    const token=++generation;
    busy.value=true;error.value='';nodes.value=[];nextAfter.value='';
    try{
        const data=(await fleetBackupInventory({nodeId:props.target?.id,group:props.target?'':group.value,after:props.target?'':cursors.value[cursors.value.length-1],q:query.value.trim(),page:page.value})).data;
        if(token!==generation)return;
        nodes.value=data.nodes||[];nextAfter.value=data.nextAfter||'';
    }catch{if(token===generation)error.value='读取备份策略失败，请检查节点连接。';}
    finally{if(token===generation)busy.value=false;}
}
function reset(){generation++;busy.value=false;page.value=1;cursors.value=[''];void load();}
function previousNodes(){if(cursors.value.length>1){cursors.value.pop();page.value=1;void load();}}
function nextNodes(){if(nextAfter.value){cursors.value.push(nextAfter.value);page.value=1;void load();}}
function openNative(node:FleetBackupNode){bus.emit('fleet:open-node',{name:node.name,nodeId:node.nodeId,route:'CronjobItem'});}
const historyVisible=ref(false),historyBusy=ref(false),historyError=ref(''),history=ref<Row>();
const days=ref(30),historyPage=ref(1),historyTotal=ref(0),runs=ref<FleetBackupRun[]>([]);
function openRuns(row:Row){historyGeneration++;historyBusy.value=false;history.value=row;historyPage.value=1;days.value=30;historyVisible.value=true;void loadRuns();}
async function loadRuns(){
    if(!history.value||historyBusy.value)return;
    const token=++historyGeneration, target=history.value;
    historyBusy.value=true;historyError.value='';runs.value=[];historyTotal.value=0;
    try{
        const data=(await fleetBackupRuns(target.nodeId,target.policy,historyPage.value,days.value)).data;
        if(token!==historyGeneration)return;
        runs.value=data.items||[];historyTotal.value=data.total;
    }catch{if(token===historyGeneration)historyError.value='策略可能已修改、删除，或节点不可达。请刷新策略列表。';}
    finally{if(token===historyGeneration)historyBusy.value=false;}
}
watch(visible,open=>{if(!open){generation++;busy.value=false;historyVisible.value=false;}});
watch(historyVisible,open=>{if(!open){historyGeneration++;historyBusy.value=false;}});
onBeforeUnmount(()=>{generation++;historyGeneration++;});
</script>
<style scoped>
.filters{display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin:10px 0;}
.filters :deep(.el-input),.filters :deep(.el-select){width:190px;}
.hint{font-size:12px;color:var(--el-text-color-secondary);line-height:1.6;}
</style>
