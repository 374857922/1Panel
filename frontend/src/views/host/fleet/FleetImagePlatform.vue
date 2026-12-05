<template>
    <el-dialog v-model="visible" title="多节点镜像架构预检查（本地镜像）" width="min(920px, 96vw)" append-to-body :close-on-click-modal="false" @open="reset">
        <el-alert type="info" :closable="false" title="仅查询各目标 Docker Engine 已存在的镜像；不拉取、不启动、不联网查询仓库。架构匹配不代表应用一定能够运行。" />
        <p>已选 {{ pinned.length }} 台节点（最多 50 台）</p>
        <el-input v-model="input" type="textarea" :rows="4" placeholder="每行一个镜像，例如 nginx:1.28、mysql:8.4（最多 32 个）" :disabled="busy" />
        <el-alert v-if="error" :title="error" type="warning" :closable="false" />
        <el-table :data="rows" v-loading="busy" max-height="50vh" :row-key="row=>row.nodeId+':'+row.image">
            <el-table-column prop="name" label="节点" min-width="120" />
            <el-table-column prop="engine" label="Docker 平台" min-width="110" />
            <el-table-column prop="image" label="镜像" min-width="150" show-overflow-tooltip />
            <el-table-column prop="platform" label="镜像平台" min-width="120" />
            <el-table-column prop="state" label="结果" min-width="130" />
        </el-table>
        <template #footer><el-button @click="visible=false">关闭</el-button><el-button type="primary" :disabled="busy || !pinned.length || !input.trim()" @click="check">检查</el-button></template>
    </el-dialog>
</template>
<script setup lang="ts">
import {computed,ref,watch} from 'vue';
import {fleetImagePlatformCheck,type FleetImagePlatformReport,type FleetNode} from '@/api/modules/fleet';
const visible=defineModel<boolean>({required:true});
const props=defineProps<{targets:FleetNode[]}>();
const pinned=ref<{id:string;name:string}[]>([]),input=ref(''),busy=ref(false),error=ref(''),reports=ref<FleetImagePlatformReport[]>([]);
let generation=0;
const labels:Record<string,string>={match:'架构匹配',mismatch:'架构不匹配',not_local:'未缓存 / 仓库未知',unknown:'未知',variant_unverified:'CPU 变体待验证'};
const rows=computed(()=>reports.value.flatMap(r=>{
    const name=pinned.value.find(n=>n.id===r.nodeId)?.name||r.nodeId;
    if(!r.report)return [{nodeId:r.nodeId,name,engine:'—',image:'—',platform:'—',state:r.code||'不可用'}];
    return r.report.images.map(i=>({nodeId:r.nodeId,name,engine:r.report!.engineOS+'/'+r.report!.engineArch,image:i.image,platform:[i.os,i.arch,i.variant].filter(Boolean).join('/')||'—',state:labels[i.state]||i.state}));
}));
function reset(){generation++;pinned.value=props.targets.map(n=>({id:n.id,name:n.displayName||n.name}));reports.value=[];error.value='';busy.value=false;}
async function check(){
    const images=[...new Set(input.value.split(/\r?\n/).map(s=>s.trim()).filter(Boolean))];
    if(!images.length||images.length>32||pinned.value.length>50||images.some(s=>s.length>255||/\s/.test(s))){error.value='请输入 1–32 个有效镜像引用，每行一个。';return;}
    const token=++generation;busy.value=true;error.value='';reports.value=[];
    try{const result=await fleetImagePlatformCheck(pinned.value.map(n=>n.id),images);if(token===generation)reports.value=result.data||[];}
    catch{if(token===generation)error.value='检查失败，请确认节点原生 Agent 已升级且 Docker 可访问。';}
    finally{if(token===generation)busy.value=false;}
}
watch(visible,v=>{if(!v){generation++;busy.value=false;}});
</script>
