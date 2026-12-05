<template>
    <el-dialog v-model="visible" title="多服务器历史监控" width="min(1080px, 96vw)" append-to-body @open="initialize" destroy-on-close>
        <div class="filters">
            <el-select v-model="ids" multiple collapse-tags :multiple-limit="8" placeholder="选择节点（最多8台）" :disabled="busy">
                <el-option v-for="node in nodes" :key="node.nodeId" :value="node.nodeId" :label="node.name + ' · ' + node.connectivity" />
            </el-select>
            <el-select v-model="hours" :disabled="busy">
                <el-option :value="1" label="最近1小时" /><el-option :value="6" label="最近6小时" /><el-option :value="24" label="最近24小时" />
            </el-select>
            <el-select v-model="metric">
                <el-option value="cpuPercent" label="CPU 使用率" /><el-option value="memoryPercent" label="内存使用率" /><el-option value="rootDiskPercent" label="根分区使用率" />
            </el-select>
            <el-button :disabled="busy || !ids.length" @click="load">查询 / 刷新</el-button>
        </div>
        <p class="hint">使用 Core 已保存的健康采样，每5分钟取样本平均值；没有采样的时间段保留为空，不当作零负载。节点列表来自当前资源总览。</p>
        <el-alert v-if="error" :title="error" type="warning" :closable="false" />
        <div ref="chartEl" v-loading="busy" style="height:390px" />
        <el-table v-if="series" :data="coverage" row-key="nodeId">
            <el-table-column prop="name" label="节点" />
            <el-table-column prop="samples" label="采样次数" />
            <el-table-column prop="buckets" label="有数据的时间段" />
        </el-table>
    </el-dialog>
</template>
<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue';
import echarts from '@/utils/echarts';
import { fleetMetricSeries, type FleetMetricSeries, type FleetMetricBucket, type FleetResourceNode } from '@/api/modules/fleet';
const props = defineProps<{ nodes: FleetResourceNode[] }>();
const visible = defineModel<boolean>({ required: true });
const ids = ref<string[]>([]);
const hours = ref(6);
const metric = ref<'cpuPercent'|'memoryPercent'|'rootDiskPercent'>('cpuPercent');
const series = ref<FleetMetricSeries>();
const busy = ref(false);
const error = ref('');
const chartEl = ref<HTMLElement>();
let chart: ReturnType<typeof echarts.init> | undefined;
let observer: ResizeObserver | undefined;
let revision = 0;
const coverage = computed(() => (series.value?.nodes || []).map(n => ({nodeId:n.nodeId,name:n.name,samples:n.buckets.reduce((s,b)=>s+b.samples,0),buckets:n.buckets.filter(b=>b[metric.value]!=null).length})));
function dispose() { observer?.disconnect(); observer=undefined; chart?.dispose(); chart=undefined; }
async function render() {
    await nextTick();
    if (!visible.value || !chartEl.value || !series.value) return;
    if (!chart) {
        chart = echarts.init(chartEl.value);
        observer = new ResizeObserver(()=>chart?.resize()); observer.observe(chartEl.value);
    }
    const data = series.value;
    const times = Array.from({length: Math.floor((data.to-data.from)/data.step)+1},(_,i)=>data.from+i*data.step);
    chart.setOption({
        tooltip:{trigger:'axis',renderMode:'richText'}, legend:{type:'scroll',top:0},
        grid:{top:55,bottom:55,left:50,right:20}, xAxis:{type:'category',data:times.map(t=>new Date(t*1000).toLocaleString())},
        yAxis:{type:'value',min:0,max:100,axisLabel:{formatter:'{value}%'}}, dataZoom:[{type:'inside'},{type:'slider',height:18}],
        series:data.nodes.map(n=>{
            const byTime=new Map<number,FleetMetricBucket>(n.buckets.map(b=>[b.epoch,b]));
            return {name:n.name+' · '+n.nodeId.slice(0,6),type:'line',showSymbol:false,connectNulls:false,data:times.map(t=>byTime.get(t)?.[metric.value]??null)};
        }),
    },true);
}
async function load() {
    if (busy.value || !ids.value.length) return;
    const token=++revision; busy.value=true; error.value='';
    try {
        const data=(await fleetMetricSeries([...ids.value],hours.value)).data;
        if (token!==revision || !visible.value) return;
        series.value=data; await render();
    } catch { if(token===revision){series.value=undefined;dispose();error.value='历史指标读取失败。';} }
    finally { if(token===revision)busy.value=false; }
}
function initialize() {
    revision++;busy.value=false;dispose();series.value=undefined;error.value='';
    ids.value=props.nodes.slice(0,4).map(n=>n.nodeId);void load();
}
watch(metric,()=>void render());
watch(visible,v=>{if(!v){revision++;busy.value=false;dispose();}});
onBeforeUnmount(()=>{revision++;dispose();});
</script>
<style scoped>
.filters{display:flex;flex-wrap:wrap;align-items:center;gap:10px}
.filters :deep(.el-select){width:220px}
.hint{color:var(--el-text-color-secondary);margin:12px 0}
</style>
