<template>
    <section class="fleet-page" v-loading="busy">
        <h2>{{ $t('menu.fleet') }}</h2>
        <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
        <el-alert v-if="notice" :title="notice" type="info" :closable="false" />
        <el-card>
            <template #header>节点列表 / Nodes</template>
            <el-button :disabled="busy" @click="refreshNodes">刷新节点</el-button>
            <el-button :disabled="busy || !nodes.some(n => n.state === 'approved')" @click="probeAll">批量探测</el-button>
            <el-button :disabled="busy" @click="showEnrollment = !showEnrollment">注册节点</el-button>
            <el-table :data="nodes" row-key="id" highlight-current-row>
                <el-table-column label="节点" min-width="160"><template #default="{ row }">{{ row.displayName || row.name }}<small v-if="row.displayName" class="node-id">{{ row.name }}</small></template></el-table-column>
                <el-table-column prop="endpoint" label="私网地址" min-width="200" />
                <el-table-column prop="group" label="分组" />
                <el-table-column prop="state" label="审批状态" />
                <el-table-column prop="connectivity" label="连接状态" />
                <el-table-column label="操作" width="150">
                    <template #default="{ row }">
                        <el-button link type="primary" :disabled="busy" @click="selectNode(row)">选择</el-button>
                        <el-button v-if="row.state !== 'revoked'" link :disabled="busy" @click="editNode(row)">编辑</el-button>
                    </template>
                </el-table-column>
            </el-table>
            <p>本机仍使用原有 1Panel 菜单管理。此页面只操作明确选择的远程节点。</p>
        </el-card>
        <el-dialog v-model="showEdit" title="编辑节点信息" width="480px" destroy-on-close>
            <el-form :model="editForm" label-width="100px">
                <el-form-item label="显示名称"><el-input v-model="editForm.displayName" maxlength="128" show-word-limit /></el-form-item>
                <el-form-item label="分组"><el-input v-model="editForm.group" maxlength="64" show-word-limit placeholder="例如：美国、韩国、生产环境" /></el-form-item>
                <el-form-item label="备注"><el-input v-model="editForm.remark" type="textarea" :rows="3" maxlength="512" show-word-limit /></el-form-item>
            </el-form>
            <template #footer>
                <el-button @click="showEdit = false">取消</el-button>
                <el-button type="primary" :disabled="busy" @click="saveNodeMetadata">保存</el-button>
            </template>
        </el-dialog>
        <el-card v-if="showEnrollment">
            <template #header>管理员辅助注册</template>
            <el-form label-width="110px">
                <el-form-item label="节点名称"><el-input v-model="name" placeholder="us-a" /></el-form-item>
                <el-form-item label="私网 HTTPS"><el-input v-model="endpoint" placeholder="https://10.0.0.2:9443" /></el-form-item>
                <el-form-item><el-button :disabled="busy" @click="invite">生成十分钟邀请</el-button></el-form-item>
                <el-form-item label="一次性令牌"><el-input v-model="token" type="password" show-password autocomplete="off" /></el-form-item>
                <el-form-item label="Agent CSR"><el-input v-model="csr" type="textarea" :rows="4" /></el-form-item>
                <el-form-item><el-button :disabled="busy || !token || !csr" @click="consume">提交注册申请</el-button></el-form-item>
            </el-form>
            <p>先在目标服务器运行 scripts/fleet-agent/bootstrap.sh 生成 CSR；复制输出 JSON 中的 csr 字段。CSR 指纹必须通过可信渠道独立核对。令牌不保存到浏览器存储。</p>
        </el-card>
        <el-card v-if="selected">
            <template #header>当前节点：{{ selected.displayName || selected.name }} · {{ selected.endpoint }}</template>
            <p>节点 ID：{{ selected.id }}</p>
            <p>状态：{{ selected.state }} / {{ health?.connectivity || selected.connectivity }}</p>
            <div v-if="selected.state === 'pending'">
                <p>提交的 CSR 指纹：{{ selected.csrFingerprint }}</p>
                <el-input v-model="fingerprint" placeholder="输入从目标服务器独立核对的指纹" />
                <el-button :disabled="busy || fingerprint !== selected.csrFingerprint" @click="approve">审批</el-button>
            </div>
            <div v-if="selected.state === 'approved'">
                <el-button :disabled="busy" @click="issueCertificate">签发证书</el-button>
                <el-button :disabled="busy" @click="exportPairing">导出配对 JSON</el-button>
                <el-button :disabled="busy" @click="probe">连通性检测</el-button>
                <el-button v-if="health?.health?.capabilities?.includes('docker')" :disabled="busy" @click="refreshContainers">读取容器</el-button>
                <el-button :disabled="busy" @click="lifecycle('disable')">禁用</el-button>
            </div>
            <el-button v-if="selected.state === 'disabled'" :disabled="busy" @click="lifecycle('enable')">恢复</el-button>
            <el-button v-if="selected.state !== 'revoked'" type="danger" plain :disabled="busy" @click="lifecycle('revoke')">吊销</el-button>
            <el-button v-if="selected.state === 'revoked'" type="danger" plain :disabled="busy" @click="deleteNode">删除已吊销节点</el-button>
            <p v-if="health">最后在线：{{ health.lastSeenAt || '—' }} · 延迟：{{ health.latencyMs }} ms</p>
            <p v-if="health?.health">Agent 能力：{{ health.health.capabilities?.join('、') || '未上报' }}</p>
            <p v-if="health?.health">主机：{{ health.health.hostname }} · {{ health.health.cpus }} CPU · {{ health.health.arch }}</p>
            <p v-if="health?.health?.resources">CPU：{{ health.health.resources.cpuPercent?.toFixed(1) ?? '—' }}%</p>
            <p>启用 Docker 管理需要 Agent 显式使用 -docker 参数；停止或重启网络服务可能中断管理连接。</p>
            <p v-if="health?.health && !health.health.capabilities?.includes('docker')">此节点未启用独立 Docker 接口；可切换到该节点的原生容器管理页面进行完整管理</p>
            <el-table v-if="health?.health?.capabilities?.includes('docker')" :data="containers" row-key="id">
                <el-table-column label="容器" min-width="160">
                    <template #default="{ row }">{{ (row.names || []).join(', ') || row.id.slice(0, 12) }}</template>
                </el-table-column>
                <el-table-column prop="image" label="镜像" min-width="160" />
                <el-table-column prop="status" label="状态" />
                <el-table-column label="操作" width="210">
                    <template #default="{ row }">
                        <el-button link :disabled="busy" @click="operate(row, 'start')">启动</el-button>
                        <el-button link :disabled="busy" @click="operate(row, 'stop')">停止</el-button>
                        <el-button link :disabled="busy" @click="operate(row, 'restart')">重启</el-button>
                    </template>
                </el-table-column>
            </el-table>
            <h3 v-if="health?.health?.capabilities?.includes('docker')">操作记录</h3>
            <el-button v-if="health?.health?.capabilities?.includes('docker')" :disabled="busy" @click="refreshOperations">刷新记录</el-button>
            <el-table v-if="health?.health?.capabilities?.includes('docker')" :data="operations" row-key="id">
                <el-table-column prop="createdAt" label="时间" min-width="180" />
                <el-table-column prop="actor" label="操作人" />
                <el-table-column prop="containerId" label="容器 ID" min-width="160" show-overflow-tooltip />
                <el-table-column prop="action" label="操作" />
                <el-table-column prop="state" label="结果" />
            </el-table>
        </el-card>
    </section>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue';
import {
    fleetNodes, fleetHealth, fleetContainers, fleetOperations, fleetPost, fleetInvite, fleetConsume, fleetDelete, fleetPatch,
    type FleetNode, type FleetHealth, type FleetContainer, type FleetOperation, type FleetAction,
} from '@/api/modules/fleet';

const nodes = ref<FleetNode[]>([]);
const selected = ref<FleetNode>();
const health = ref<FleetHealth>();
const containers = ref<FleetContainer[]>([]);
const operations = ref<FleetOperation[]>([]);
const busy = ref(false);
const error = ref('');
const notice = ref('');
const showEnrollment = ref(false);
const showEdit = ref(false);
const editForm = ref({ id: '', displayName: '', group: '', remark: '' });
const name = ref('');
const endpoint = ref('');
const token = ref('');
const csr = ref('');
const fingerprint = ref('');

async function run(fn: () => Promise<void>) {
    if (busy.value) return;
    busy.value = true;
    error.value = '';
    notice.value = '';
    try { await fn(); }
    catch { error.value = '请求失败或结果未确认。请检查节点状态和操作记录，勿直接重复执行。'; }
    finally { busy.value = false; }
}
async function loadNodes() {
    const all: FleetNode[] = [];
    let after = '';
    for (let i = 0; i < 100; i++) {
        const page = (await fleetNodes(after)).data;
        all.push(...page);
        if (page.length < 100) break;
        after = page[page.length - 1].id;
    }
    nodes.value = all;
    if (selected.value) {
        selected.value = all.find(n => n.id === selected.value?.id);
        if (!selected.value || selected.value.state !== 'approved') containers.value = [];
    }
}
function clearNode() {
    health.value = undefined;
    containers.value = [];
    operations.value = [];
    fingerprint.value = '';
}
function refreshNodes() {
    return run(async () => {
        await loadNodes();
        if (!selected.value || selected.value.state !== 'approved') {
            health.value = undefined;
            return;
        }
        try { health.value = (await fleetHealth(selected.value.id)).data; }
        catch { health.value = undefined; }
    });
}
function probeAll() {
    return run(async () => {
        const targets = nodes.value.filter(n => n.state === 'approved');
        if (targets.length === 0) {
            notice.value = '没有可探测的已审批节点。';
            return;
        }
        let cursor = 0;
        let succeeded = 0;
        let failed = 0;
        const worker = async () => {
            while (true) {
                const index = cursor++;
                if (index >= targets.length) return;
                const node = targets[index];
                try {
                    await fleetPost(node.id, 'probe');
                    succeeded++;
                } catch {
                    failed++;
                }
            }
        };
        const workers = Array.from({ length: Math.min(4, targets.length) }, () => worker());
        await Promise.all(workers);
        await loadNodes();
        if (selected.value) {
            try { health.value = (await fleetHealth(selected.value.id)).data; }
            catch { health.value = undefined; }
        }
        notice.value = '批量探测完成：' + succeeded + ' 台成功，' + failed + ' 台失败。';
    });
}

function selectNode(n: FleetNode) {
    return run(async () => {
        selected.value = n;
        clearNode();
        health.value = (await fleetHealth(n.id)).data;
        operations.value = (await fleetOperations(n.id)).data;
    });
}
function editNode(n: FleetNode) {
    editForm.value = { id: n.id, displayName: n.displayName || '', group: n.group || '', remark: n.remark || '' };
    showEdit.value = true;
}
function saveNodeMetadata() {
    return run(async () => {
        const v = editForm.value;
        await fleetPatch(v.id, { displayName: v.displayName, group: v.group, remark: v.remark });
        showEdit.value = false;
        await loadNodes();
        notice.value = '节点信息已更新。';
    });
}
function invite() {
    return run(async () => { token.value = (await fleetInvite(name.value, endpoint.value)).data.token; });
}
function consume() {
    return run(async () => {
        const n = (await fleetConsume(token.value, csr.value)).data;
        token.value = ''; csr.value = ''; clearNode();
        selected.value = n; await loadNodes();
    });
}
function approve() {
    return run(async () => {
        const n = selected.value;
        if (!n || fingerprint.value !== n.csrFingerprint) return;
        await fleetPost(n.id, 'approve', { fingerprint: fingerprint.value });
        fingerprint.value = ''; await loadNodes();
    });
}
function issueCertificate() {
    return run(async () => {
        if (!selected.value) return;
        await fleetPost(selected.value.id, 'certificate');
        notice.value = '证书已签发，可以导出配对信息。';
    });
}
function exportPairing() {
    return run(async () => {
        const n = selected.value;
        if (!n) return;
        const { data } = await fleetPost<{ caFingerprint?: string }>(n.id, 'pairing');
        const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }));
        const a = document.createElement('a');
        a.href = url; a.download = 'fleet-pairing-' + n.id + '.json'; a.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
        notice.value = data.caFingerprint
            ? 'CA SHA-256 指纹：' + data.caFingerprint + '。请将此值通过独立可信渠道核对后再导入。'
            : '导入时必须在可信渠道独立核对 CA 指纹。';
    });
}
function probe() {
    return run(async () => {
        const id = selected.value?.id;
        if (!id) return;
        try { await fleetPost(id, 'probe'); }
        finally { health.value = (await fleetHealth(id)).data; await loadNodes(); }
    });
}
function refreshContainers() {
    return run(async () => {
        if (selected.value?.state !== 'approved') return;
        containers.value = [];
        containers.value = (await fleetContainers(selected.value.id)).data || [];
    });
}
function refreshOperations() {
    return run(async () => {
        if (selected.value) operations.value = (await fleetOperations(selected.value.id)).data;
    });
}
function lifecycle(action: 'disable' | 'enable' | 'revoke') {
    return run(async () => {
        const n = selected.value;
        if (!n || !window.confirm(action + ' · ' + n.name + ' · ' + n.endpoint + ' ?')) return;
        await fleetPost(n.id, action);
        clearNode(); await loadNodes();
        health.value = (await fleetHealth(n.id)).data;
    });
}
function deleteNode() {
    return run(async () => {
        const n = selected.value;
        if (!n || n.state !== 'revoked' || !window.confirm('永久删除已吊销节点记录：' + n.name + '？')) return;
        await fleetDelete(n.id);
        selected.value = undefined;
        clearNode();
        await loadNodes();
        notice.value = '已删除吊销节点记录。';
    });
}
function operate(container: FleetContainer, action: FleetAction) {
    return run(async () => {
        const n = selected.value;
        if (!n || n.state !== 'approved' || !containers.value.some(c => c.id === container.id)) return;
        if (!window.confirm(n.name + ' (' + n.endpoint + ')\n' + action + ' ' + container.id + '\n确认执行？')) return;
        try {
            const res = await fleetPost<{operationId: string; state: string}>(n.id, 'docker/action', { id: container.id, action });
            notice.value = 'Docker 已确认操作：' + res.data.operationId + '。应用就绪状态仍需验证。';
        } finally {
            containers.value = [];
            operations.value = (await fleetOperations(n.id)).data;
            containers.value = (await fleetContainers(n.id)).data || [];
        }
    });
}
onMounted(refreshNodes);
</script>

<style scoped>
.fleet-page { display: flex; flex-direction: column; gap: 16px; padding: 16px; }
.fleet-page p { overflow-wrap: anywhere; margin: 12px 0; }
.fleet-page .el-table { margin-top: 12px; }
.node-id { display: block; font-size: 11px; opacity: .65; }
</style>
