<template>
    <el-dialog v-model="visible" title="根 CA 轮换准备" append-to-body width="min(1050px, 96vw)" @open="refresh">
        <el-alert type="warning" :closable="false" title="仅准备与独立验证；不会切换或退役现有根 CA。请先在主控配置独立候选 CA 目录。" />
        <el-collapse>
            <el-collapse-item title="导入双签名轮换声明">
                <el-form label-width="110px">
                    <el-form-item label="旧 CA 指纹"><el-input v-model="oldFingerprint" placeholder="独立核验 SHA256" :disabled="busy" /></el-form-item>
                    <el-form-item label="新 CA 指纹"><el-input v-model="newFingerprint" placeholder="独立核验 SHA256" :disabled="busy" /></el-form-item>
                    <el-form-item label="过渡声明"><el-input v-model="manifest" type="textarea" :rows="4" placeholder="粘贴 prepare-transition 输出 JSON" :disabled="busy" /></el-form-item>
                    <el-form-item><el-button type="primary" :disabled="busy || !canBegin" @click="begin">建立准备计划</el-button></el-form-item>
                </el-form>
            </el-collapse-item>
        </el-collapse>
        <div class="rollout-toolbar">
            <el-select v-model="selected" placeholder="选择轮换计划" :disabled="busy" @change="refreshNodes">
                <el-option v-for="p in plans" :key="p.id" :value="p.id" :label="p.state + ' · ' + p.newFingerprint.slice(0, 12) + ' · ' + new Date(p.endsAt).toLocaleString()" />
            </el-select>
            <el-button :disabled="busy" @click="refresh">刷新</el-button>
            <el-button type="danger" plain :disabled="busy || activePlan?.state !== 'preparing'" @click="cancelPlan">取消计划</el-button>
        </div>
        <el-alert v-if="error" type="error" :title="error" :closable="false" />
        <div v-if="readiness" class="rollout-summary">
            <el-tag :type="readiness.preparationReady ? 'success' : 'warning'">独立验证 {{ readiness.verified }}/{{ readiness.snapshot }}</el-tag>
            <el-tag>阻塞 {{ readiness.blocked }}</el-tag>
            <el-tag>变更 {{ readiness.changed }}</el-tag>
            <el-tag>新增未纳入 {{ readiness.untracked }}</el-tag>
            <el-tag>过期证明 {{ readiness.stale }}</el-tag>
            <el-tag type="danger">禁止旧 CA 退役</el-tag>
        </div>
        <p v-if="activePlan" class="rollout-help">新 CA 指纹：{{ activePlan.newFingerprint }}<br />验证有效期至 {{ new Date(activePlan.endsAt).toLocaleString() }}。候选证书不会替换生效证书。下载验证包，在可信目标控制台运行 fleet-agent probe-transition（详见 CA_ROLLOUT.md），再点击验证。端口固定 19443。</p>
        <el-table v-loading="busy" :data="nodes" row-key="nodeId" max-height="48vh">
            <el-table-column prop="name" label="节点" min-width="130" />
            <el-table-column prop="endpoint" label="监听地址" min-width="160" />
            <el-table-column prop="state" label="准备状态" min-width="125" />
            <el-table-column label="最近验证" min-width="160">
                <template #default="{ row }">{{ row.verifiedAt ? new Date(row.verifiedAt).toLocaleString() : '—' }}</template>
            </el-table-column>
            <el-table-column label="操作" min-width="205">
                <template #default="{ row }">
                    <el-button link type="primary" :disabled="busy || activePlan?.state !== 'preparing' || row.state === 'blocked'" @click="stage(row)">下载验证包</el-button>
                    <el-button link type="primary" :disabled="busy || activePlan?.state !== 'preparing' || !row.candidateFingerprint" @click="probe(row)">独立验证</el-button>
                </template>
            </el-table-column>
        </el-table>
        <el-button v-if="more" :disabled="busy" @click="loadMore">加载更多</el-button>
    </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue';
import { ElMessageBox } from 'element-plus';
import {
    fleetCARollouts, fleetBeginCARollout, fleetCARolloutNodes, fleetCARolloutReadiness,
    fleetCancelCARollout, fleetStageCARollout, fleetProbeCARollout,
    type FleetCARollout, type FleetCARolloutNode, type FleetCARolloutReadiness,
} from '@/api/modules/fleet';

const visible = defineModel<boolean>({ required: true });
const busy = ref(false);
const error = ref('');
const oldFingerprint = ref('');
const newFingerprint = ref('');
const manifest = ref('');
const selected = ref('');
const plans = ref<FleetCARollout[]>([]);
const nodes = ref<FleetCARolloutNode[]>([]);
const readiness = ref<FleetCARolloutReadiness>();
const more = ref(false);
const activePlan = computed(() => plans.value.find(p => p.id === selected.value));
const canBegin = computed(() => /^[a-f0-9]{64}$/.test(oldFingerprint.value.trim()) && /^[a-f0-9]{64}$/.test(newFingerprint.value.trim()) && !!manifest.value.trim());
async function perform(action: () => Promise<void>) {
    if (busy.value) return;
    busy.value = true;
    error.value = '';
    try { await action(); }
    catch { error.value = '操作未确认，请检查候选 CA、原节点状态、轮换期限及目标机日志。'; }
    finally { busy.value = false; }
}
async function readNodes() {
    nodes.value = [];
    readiness.value = undefined;
    more.value = false;
    if (!selected.value) return;
    const { data } = await fleetCARolloutNodes(selected.value);
    nodes.value = data;
    more.value = data.length === 100;
    readiness.value = (await fleetCARolloutReadiness(selected.value)).data;
}
async function readPlans() {
    plans.value = (await fleetCARollouts()).data;
    if (!plans.value.some(p => p.id === selected.value)) selected.value = plans.value.find(p => p.state === 'preparing')?.id || plans.value[0]?.id || '';
    await readNodes();
}
const refresh = () => perform(readPlans);
const refreshNodes = () => perform(readNodes);
const loadMore = () => perform(async () => {
    const { data } = await fleetCARolloutNodes(selected.value, nodes.value[nodes.value.length - 1]?.nodeId);
    nodes.value.push(...data);
    more.value = data.length === 100;
});
async function confirm(message: string) {
    try { await ElMessageBox.confirm(message, '根 CA 轮换准备', { type: 'warning' }); return true; }
    catch { return false; }
}
async function begin() {
    if (!canBegin.value || !await confirm('确认已经独立核验两个根证书指纹？此操作只建立准备计划。')) return;
    await perform(async () => {
        const parsed: unknown = JSON.parse(manifest.value);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('invalid manifest');
        const { data } = await fleetBeginCARollout(oldFingerprint.value.trim(), newFingerprint.value.trim(), parsed as Record<string, unknown>);
        selected.value = data.id;
        manifest.value = '';
        await readPlans();
    });
}
async function cancelPlan() {
    if (!await confirm('取消计划将禁止后续验证；不会删除任何 CA 或现有配对。')) return;
    await perform(async () => { await fleetCancelCARollout(selected.value); await readPlans(); });
}
async function stage(row: FleetCARolloutNode) {
    await perform(async () => {
        const { data } = await fleetStageCARollout(selected.value, row.nodeId);
        const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }));
        const link = document.createElement('a');
        link.href = url;
        link.download = 'fleet-ca-probe-' + row.nodeId + '.json';
        link.click();
        URL.revokeObjectURL(url);
        await readNodes();
    });
}
async function probe(row: FleetCARolloutNode) {
    await perform(async () => { await fleetProbeCARollout(selected.value, row.nodeId); await readNodes(); });
}
</script>

<style scoped>
.rollout-toolbar, .rollout-summary { display: flex; gap: 8px; flex-wrap: wrap; margin: 12px 0; }
.rollout-toolbar .el-select { min-width: 240px; flex: 1; }
.rollout-help { color: var(--el-text-color-secondary); overflow-wrap: anywhere; font-size: 12px; }
</style>
