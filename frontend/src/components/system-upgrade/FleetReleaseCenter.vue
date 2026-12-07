<template>
    <el-dialog v-model="visible" title="1Panel Fleet 集群升级中心" append-to-body width="min(1100px,96vw)" @open="refresh">
        <el-alert title="独立 Updater 维护模式：先分发升级包，再逐节点安装，最后单独升级主控。升级期间服务短暂停机；请停止业务写入并备份。" type="warning" :closable="false" />
        <p v-if="status">当前：{{ status.currentVersion || '未注入发行版本' }} · {{ status.arch }} · {{ status.revision }} · {{ status.offline ? '纯内网模式' : '在线 / 离线导入' }}</p>
        <p v-if="status?.installedVersion">本地已提交发行版本：{{ status.installedVersion }} · Updater：{{ status.updaterGenerationVersion || '初始部署版本（无自升级回执）' }} · {{ status.updaterGenerationState || '未知' }}</p>
        <el-alert v-if="status?.updaterGenerationState && !['provisioned','confirmed','rolled_back'].includes(status.updaterGenerationState)" title="独立 Updater 上次自升级未完成，必须在服务器本地恢复后才能提交新升级。" type="error" :closable="false" />
        <el-alert v-if="status && !status.cacheReady" title="请在主控配置签名公钥和独立 0700 升级包缓存目录（UPDATE_PUBKEY、RELEASE_DIR）。" type="error" :closable="false" />
        <div class="toolbar">
            <el-button :disabled="busy" @click="refresh">刷新本地缓存</el-button>
            <el-button v-if="status && !status.offline" :disabled="busy" @click="online">检测 GitHub 版本</el-button>
            <el-select v-if="status && !status.offline" v-model="channel" style="width:135px"><el-option label="全部通道" value="" /><el-option label="稳定版" value="stable" /><el-option label="Beta" value="beta" /><el-option label="开发版" value="dev" /></el-select>
        </div>
        <el-table v-if="remote.length && !status?.offline" :data="filteredRemote" max-height="180">
            <el-table-column prop="version" label="发行版本" min-width="180" />
            <el-table-column prop="channel" label="通道" width="95" />
            <el-table-column label="版本比较" width="105"><template #default="{ row }">{{ row.newer === undefined ? '未知' : row.newer ? '有新版本' : '非更新' }}</template></el-table-column>
            <el-table-column label="签名清单" width="110"><template #default="{ row }">{{ row.signedManifestAvailable ? '待验证' : '无' }}</template></el-table-column>
            <el-table-column prop="notes" label="更新说明" show-overflow-tooltip />
            <el-table-column label="下载" width="130"><template #default="{ row }"><el-button link type="primary" :disabled="busy || !row.signedManifestAvailable || !status?.cacheReady" @click="download(row.version)">下载并验证</el-button></template></el-table-column>
        </el-table>
        <h4>手动上传（纯内网可用）</h4>
        <div class="toolbar">
            <label>签名清单 <input type="file" accept=".json" :disabled="busy" @change="choose($event, true)" /></label>
            <label>双架构升级包 <input type="file" accept=".gz,.tgz" :disabled="busy" @change="choose($event, false)" /></label>
            <el-button type="primary" :disabled="busy || !status?.cacheReady || !manifest || !archive" @click="upload">上传 / 继续上传并验证</el-button>
            <el-button v-if="uploadState && !uploadState.complete" :disabled="busy" @click="discardUpload">清除当前未完成分片</el-button>
        </div>
        <div v-if="uploadState"><el-progress :percentage="Math.floor(uploadState.offset * 100 / uploadState.size)" :status="uploadState.complete ? 'success' : undefined" /><p>{{ uploadState.complete ? '整包验证完成' : '已持久化分片；未完成整包验证，不可安装' }} · {{ (uploadState.offset / 1048576).toFixed(1) }} / {{ (uploadState.size / 1048576).toFixed(1) }} MiB</p></div>
        <p>中断后重新选择同一个签名清单及升级包，即可继续。清除分片不会删除已验证升级包。</p>
        <el-alert v-if="error" :title="error" type="error" :closable="false" />
        <h4 v-if="partials.length">未完成下载 / 上传</h4>
        <el-table v-if="partials.length" :data="partials" max-height="160">
            <el-table-column prop="version" label="签名版本" min-width="170" />
            <el-table-column prop="digest" label="SHA256" show-overflow-tooltip />
            <el-table-column label="持久化进度" min-width="170"><template #default="{row}">{{ row.busy ? '正在写入' : (row.offset / 1048576).toFixed(1) + ' / ' + (row.size / 1048576).toFixed(1) + ' MiB' }}</template></el-table-column>
            <el-table-column label="清理" width="100"><template #default="{row}"><el-button link type="danger" :disabled="busy || row.busy" @click="discardPartial(row.digest)">清除</el-button></template></el-table-column>
        </el-table>
        <h4>已验证升级包</h4>
        <el-button v-if="status?.updaterReady" :disabled="busy" @click="loadRetention">检查升级包引用与清理条件</el-button>
        <el-table v-if="retention.length" :data="retention" max-height="180">
            <el-table-column prop="manifest.version" label="版本" min-width="180" />
            <el-table-column label="保护原因"><template #default="{row}">{{ row.protected ? row.reason : '可清理' }}</template></el-table-column>
            <el-table-column label="操作" width="110"><template #default="{row}"><el-button link type="danger" :disabled="busy || row.protected" @click="retire(row.manifest.sha256)">清理缓存</el-button></template></el-table-column>
        </el-table>
        <el-table :data="status?.releases || []" highlight-current-row row-key="sha256" max-height="200" @current-change="selectRelease">
            <el-table-column prop="version" label="版本" min-width="180" />
            <el-table-column prop="revision" label="构建提交" show-overflow-tooltip />
            <el-table-column label="大小" width="115"><template #default="{ row }">{{ (row.size / 1048576).toFixed(1) }} MiB</template></el-table-column>
        </el-table>
        <h4>完整升级包分发（不安装）</h4>
        <p>可混合选择 AMD64 和 ARM64 节点；节点再次验签，缓存完整升级包。后台任务可在集群任务中心查看，关闭页面不会取消。</p>
        <div class="toolbar">
            <el-select v-model="distributionTargets" multiple filterable collapse-tags placeholder="选择分发节点" style="min-width:260px" :disabled="busy"><el-option v-for="n in nodes" :key="n.nodeId" :label="n.name + ' / ' + (n.arch || '未知架构')" :value="n.nodeId" /></el-select>
            <el-button :disabled="busy" @click="loadNodes">读取节点</el-button>
            <el-button type="primary" :disabled="busy || !selected || !distributionTargets.length || distributionTargets.length > 16" @click="distribute">加入后台分发队列</el-button>
        </div>
        <p v-if="distributionBatch">后台分发批次：{{ distributionBatch }}，请在持久化任务中心查看。</p>
        <p v-if="distributionRequest">上次提交未确认；再次点击分发将重试原请求 {{ distributionRequest.id }}，不会创建重复任务。</p>
        <h4>后台升级 / 分发进度</h4>
        <div class="toolbar">
            <el-button :disabled="polling" @click="pollProgress">刷新任务进度</el-button>
            <el-switch v-model="autoRefresh" active-text="自动刷新" />
            <span>{{ progressError || (lastProgress ? '最近读取：' + lastProgress : '等待首次读取') }}</span>
        </div>
        <p>显示最近 100 条调度记录中的升级任务；只读轮询，不会重试或重复提交。主控暂时离线时保留上次读取结果。</p>
        <el-table :data="releaseTasks" row-key="id" max-height="300">
            <el-table-column prop="batchId" label="批次" min-width="130" show-overflow-tooltip />
            <el-table-column label="节点" min-width="130" show-overflow-tooltip><template #default="{row}">{{ nodes.find(n => n.nodeId === row.nodeId)?.name || row.nodeId }}</template></el-table-column>
            <el-table-column label="操作" min-width="100"><template #default="{row}">{{ row.action === 'release.install' ? '滚动安装' : '分发' }}</template></el-table-column>
            <el-table-column prop="state" label="状态" min-width="95" />
            <el-table-column prop="phase" label="阶段" min-width="110" />
            <el-table-column label="传输进度" min-width="150"><template #default="{row}">
                <el-progress v-if="row.totalBytes > 0" :percentage="Math.max(0, Math.min(100, Math.floor((row.acknowledgedBytes || 0) * 100 / row.totalBytes)))" />
                <span v-else>—</span>
            </template></el-table-column>
            <el-table-column prop="code" label="结果" min-width="120" show-overflow-tooltip />
            <el-table-column label="事件" width="80"><template #default="{row}"><el-button link type="primary" :disabled="busy" @click="readTaskEvents(row.id)">查看</el-button></template></el-table-column>
        </el-table>
        <el-dialog v-model="taskEventsVisible" append-to-body title="节点升级审计事件" width="min(720px,95vw)">
            <el-table :data="taskEvents" max-height="350"><el-table-column prop="action" label="动作" /><el-table-column prop="outcome" label="结果" show-overflow-tooltip /><el-table-column prop="createdAt" label="时间" min-width="170" /></el-table>
            <p v-if="!taskEvents.length">暂无已记录事件。</p>
        </el-dialog>
        <h4>升级异常与待核查任务</h4>
        <el-button :disabled="busy" @click="refreshAlerts">读取持久化异常记录（最近 50 条）</el-button>
        <el-table v-if="releaseAlerts.length" :data="releaseAlerts" max-height="200">
            <el-table-column prop="nodeId" label="节点 UUID" show-overflow-tooltip />
            <el-table-column prop="action" label="任务" min-width="140" />
            <el-table-column prop="state" label="状态" />
            <el-table-column prop="code" label="结果" show-overflow-tooltip />
        </el-table>
        <p v-if="alertsLoaded && !releaseAlerts.length">没有未核查的未知任务或已拒绝的升级任务。</p>
        <h4>完整组件滚动升级</h4>
        <p>使用上方已分发的节点列表（最多 4 台，按选择顺序）。独立 Updater 完成冷备份、原生 Agent 与 Fleet Agent 协调升级；失败或未知时停止后续节点。</p>
        <div class="toolbar">
            <el-button type="danger" :disabled="busy || (!installRequest && (!selected || !distributionTargets.length || distributionTargets.length > 4))" @click="installNodes">{{ installRequest ? '重试原安装请求' : '提交子节点滚动安装' }}</el-button>
            <el-button type="danger" :disabled="busy || !status?.updaterReady || (!localRequest && !selected)" @click="installLocal">{{ localRequest ? '核查 / 重试原主控请求' : '升级主控本机' }}</el-button>
            <el-button :disabled="busy || !status?.updaterReady" @click="refreshJobs">刷新主控升级日志</el-button>
        </div>
        <p v-if="installBatch">滚动升级批次：{{ installBatch }}，请在持久化任务中心查看。</p>
        <el-table v-if="localJobs.length" :data="localJobs" max-height="180">
            <el-table-column prop="id" label="主控任务" show-overflow-tooltip min-width="140" />
            <el-table-column prop="version" label="目标版本" min-width="170" />
            <el-table-column prop="state" label="事务阶段" min-width="110" />
            <el-table-column prop="code" label="结果" show-overflow-tooltip min-width="150" />
            <el-table-column label="事件" width="80"><template #default="{row}"><el-button link type="primary" :disabled="busy" @click="readLocalEvents(row.id)">查看</el-button></template></el-table-column>
            <el-table-column label="更新时间" min-width="170"><template #default="{row}">{{ new Date(row.updatedAt * 1000).toLocaleString() }}</template></el-table-column>
        </el-table>
        <el-dialog v-model="localEventsVisible" append-to-body title="本机独立 Updater 事件记录" width="min(680px,95vw)"><el-table :data="localEvents" max-height="360"><el-table-column prop="state" label="阶段" /><el-table-column prop="code" label="结果" show-overflow-tooltip /><el-table-column label="本机时间" min-width="170"><template #default="{row}">{{ new Date(row.at * 1000).toLocaleString() }}</template></el-table-column></el-table><p v-if="!localEvents.length">旧版执行器或事件记录尚未产生；请结合事务状态检查。</p></el-dialog>
        <el-collapse v-if="!status?.updaterReady"><el-collapse-item title="旧版 Fleet Agent 单组件引导升级">
        <p>一次选择同一架构的节点，逐个升级，失败即停止。不会升级原生 Agent。执行依赖当前请求，关闭页面可能造成结果未确认。</p>
        <div class="toolbar">
            <el-button :disabled="busy" @click="loadNodes">读取节点</el-button>
            <el-select v-model="arch" style="width:150px" :disabled="busy" @change="targets = []; checked = false">
                <el-option label="AMD64" value="amd64" /><el-option label="ARM64" value="arm64" />
            </el-select>
            <el-select v-model="targets" multiple filterable collapse-tags placeholder="选择同架构节点" style="min-width:260px" :disabled="busy" @change="checked = false">
                <el-option v-for="n in nodes.filter(n => n.arch === arch)" :key="n.nodeId" :label="n.name + ' / ' + n.nodeId.slice(0,8)" :value="n.nodeId" />
            </el-select>
            <el-button :disabled="busy || !selected || !targets.length" @click="upgrade(true)">预检</el-button>
            <el-button type="danger" :disabled="busy || !selected || !targets.length || !checked" @click="upgrade(false)">开始滚动升级</el-button>
        </div>
        </el-collapse-item></el-collapse>
        <el-table v-if="results.length" :data="results"><el-table-column prop="nodeId" label="节点" /><el-table-column prop="state" label="状态" /><el-table-column prop="code" label="结果" /></el-table>
    </el-dialog>
</template>
<script setup lang="ts">
import { computed, ref, watch, onBeforeUnmount } from 'vue';
import { ElMessageBox } from 'element-plus';
import { fleetScheduledTasks, fleetReleaseTaskEvents, type FleetReleaseEvent, fleetReleaseStatus, fleetOnlineReleases, fleetBeginReleaseUpload, fleetUploadReleaseChunk, fleetFinishReleaseUpload, fleetDiscardReleaseUpload, fleetReleasePartials, fleetDownloadRelease, type FleetReleaseTransfer, type FleetReleasePartial, fleetReleaseRetention, fleetRetireRelease, type FleetReleaseRetention, fleetCachedAgentUpgrade, fleetQueueReleaseDistribution, fleetQueueReleaseInstall, fleetQueueLocalUpgrade, fleetLocalUpgradeJobs, fleetReleaseAlerts, type FleetScheduledTask, fleetLocalUpgradeEvents, type FleetLocalUpgradeEvent, fleetResourceInventory, type FleetUpgradeJob, type FleetReleaseStatus, type FleetReleaseManifest, type FleetOnlineRelease, type FleetResourceNode, type FleetBatchOperationResult } from '@/api/modules/fleet';
const visible = defineModel<boolean>({ required: true });
const emit = defineEmits<{version:[string]}>();
const busy = ref(false);
const error = ref('');
const status = ref<FleetReleaseStatus>();
const remote = ref<FleetOnlineRelease[]>([]);
const channel = ref('');
const filteredRemote = computed(() => remote.value.filter(r => !channel.value || r.channel === channel.value));
const selected = ref<FleetReleaseManifest>();
const manifest = ref<File>();
const archive = ref<File>();
const uploadState = ref<FleetReleaseTransfer>();
const partials = ref<FleetReleasePartial[]>([]);
const retention = ref<FleetReleaseRetention[]>([]);
const loadRetention = () => perform(async () => { retention.value = (await fleetReleaseRetention()).data; });
async function retire(digest: string) {
    try { await ElMessageBox.confirm("只删除本机旧版缓存，保留签名版本记录？后端将再次检查任务引用。", "清理升级包", { type: "warning" }); } catch { return; }
    await perform(async () => { await fleetRetireRelease(digest); selected.value = undefined; retention.value = []; await readStatus(); });
}
const nodes = ref<FleetResourceNode[]>([]);
const targets = ref<string[]>([]);
const distributionTargets = ref<string[]>([]);
const distributionRequest = ref<{ id: string; digest: string; targets: string[] }>();
const distributionBatch = ref('');
const installRequest = ref<{ id: string; digest: string; targets: string[] }>();
const localRequest = ref<{ id: string; digest: string }>();
const installBatch = ref('');
const localJobs = ref<FleetUpgradeJob[]>([]);
const releaseAlerts = ref<FleetScheduledTask[]>([]);
const alertsLoaded = ref(false);
const refreshAlerts = () => perform(async () => { releaseAlerts.value = (await fleetReleaseAlerts()).data; alertsLoaded.value = true; });
const localEvents = ref<FleetLocalUpgradeEvent[]>([]);
const localEventsVisible = ref(false);
const readLocalEvents = (id: string) => perform(async () => { localEvents.value = (await fleetLocalUpgradeEvents(id)).data; localEventsVisible.value = true; });
const releaseTasks = ref<FleetScheduledTask[]>([]);
const taskEvents = ref<FleetReleaseEvent[]>([]);
const taskEventsVisible = ref(false);
const readTaskEvents = (id: string) => perform(async () => {
    taskEvents.value = (await fleetReleaseTaskEvents(id)).data;
    taskEventsVisible.value = true;
});
const autoRefresh = ref(true);
const polling = ref(false);
const lastProgress = ref('');
const progressError = ref('');
let progressTimer: ReturnType<typeof setTimeout> | undefined;
let progressGeneration = 0;
let disposed = false;
let failures = 0;
function stopProgress() {
    progressGeneration++;
    if (progressTimer !== undefined) clearTimeout(progressTimer);
    progressTimer = undefined;
}
async function pollProgress() {
    if (disposed || !visible.value || polling.value) return;
    polling.value = true;
    const generation = progressGeneration;
    try {
        const current = (await fleetScheduledTasks()).data;
        if (generation !== progressGeneration || !visible.value) return;
        releaseTasks.value = current.filter(t => t.action === 'release.distribute' || t.action === 'release.install');
        if (status.value?.cacheReady) {
            const rows = (await fleetReleasePartials()).data;
            if (generation !== progressGeneration || !visible.value) return;
            partials.value = rows;
        }
        if (status.value?.updaterReady) {
            const rows = (await fleetLocalUpgradeJobs()).data;
            if (generation !== progressGeneration || !visible.value) return;
            localJobs.value = rows;
        }
        lastProgress.value = new Date().toLocaleTimeString();
        progressError.value = '';
        failures = 0;
    } catch {
        if (generation === progressGeneration && visible.value) {
            failures++;
            progressError.value = '暂时无法读取；保留上一份记录，请勿据此重复提交升级。';
        }
    } finally {
        polling.value = false;
    }
}
function scheduleProgress() {
    if (disposed || !visible.value || !autoRefresh.value || progressTimer !== undefined) return;
    const delay = Math.min(60000, 5000 * Math.pow(2, Math.min(failures, 4)));
    progressTimer = setTimeout(async () => {
        progressTimer = undefined;
        await pollProgress();
        scheduleProgress();
    }, delay);
}
watch([visible, autoRefresh], ([open, enabled]) => {
    stopProgress();
    if (open && enabled) {
        failures = 0;
        scheduleProgress();
    }
});
onBeforeUnmount(() => { disposed = true; stopProgress(); });
const arch = ref('amd64');
const checked = ref(false);
const results = ref<FleetBatchOperationResult[]>([]);
async function perform(fn: () => Promise<void>) {
    if (busy.value) return;
    busy.value = true; error.value = '';
    try { await fn(); } catch { checked.value = false; error.value = '操作未确认，请检查签名、缓存权限、节点状态与主控日志。不要盲目重试升级。'; }
    finally { busy.value = false; }
}
async function readStatus() {
    status.value = (await fleetReleaseStatus()).data;
    emit('version', status.value.currentVersion || status.value.revision);
    if (status.value.offline) remote.value = [];
    if (status.value.cacheReady) partials.value = (await fleetReleasePartials()).data; else partials.value = [];
}
const refresh = () => perform(async () => { await readStatus(); if (status.value?.updaterReady) localJobs.value = (await fleetLocalUpgradeJobs()).data; });
const refreshJobs = () => perform(async () => { localJobs.value = (await fleetLocalUpgradeJobs()).data; });
const online = () => perform(async () => { remote.value = (await fleetOnlineReleases()).data; });
function choose(event: Event, isManifest: boolean) { const file = (event.target as HTMLInputElement).files?.[0]; if (isManifest) manifest.value = file; else archive.value = file; }
function selectRelease(row: FleetReleaseManifest | null) { selected.value = row || undefined; checked.value = false; }
const upload = () => perform(async () => {
    if (!manifest.value || !archive.value || manifest.value.size > 65536 || !crypto.subtle) return;
    const file = archive.value;
    const raw = await manifest.value.text();
    let current = (await fleetBeginReleaseUpload(raw, file.size)).data;
    uploadState.value = current;
    if (!current.complete) {
        while (current.offset < current.size) {
            const offset = current.offset;
            const part = file.slice(offset, Math.min(offset + 1048576, current.size));
            const hash = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', await part.arrayBuffer()))).map(b => b.toString(16).padStart(2,'0')).join('');
            const next = (await fleetUploadReleaseChunk(current.digest, offset, part, hash)).data;
            if (next.digest !== current.digest || next.size !== current.size || next.offset !== offset + part.size) throw new Error('Invalid upload checkpoint');
            current = next; uploadState.value = current;
        }
        uploadState.value = (await fleetFinishReleaseUpload(current.digest)).data;
    }
    await readStatus();
});
async function discardUpload() {
    if (!uploadState.value || uploadState.value.complete) return;
    await discardPartial(uploadState.value.digest);
}
async function discardPartial(digest: string) {
    try { await ElMessageBox.confirm('只清除这个签名包的未完成分片？之后需重新上传。', '清除分片', { type: 'warning' }); } catch { return; }
    await perform(async () => {
        await fleetDiscardReleaseUpload(digest);
        if (uploadState.value?.digest === digest) uploadState.value = undefined;
        await readStatus();
    });
}
const download = (version: string) => perform(async () => { try { await fleetDownloadRelease(version); } finally { await readStatus(); } });
const loadNodes = () => perform(async () => {
    nodes.value = []; targets.value = []; distributionTargets.value = []; checked.value = false;
    let cursor = '';
    for (let i=0; i<6; i++) {
        const { data } = await fleetResourceInventory(cursor);
        nodes.value.push(...data.nodes.filter(n => n.connectivity === 'online'));
        if (!data.nextAfter || data.nextAfter === cursor) break;
        cursor = data.nextAfter;
    }
});
async function distribute() {
    if (!selected.value || !distributionTargets.value.length) return;
    try { await ElMessageBox.confirm('确认分发完整升级包？只缓存，不安装。', '分发确认', { type: 'warning' }); } catch { return; }
    if (!distributionRequest.value) distributionRequest.value = { id: crypto.randomUUID(), digest: selected.value.sha256, targets: [...distributionTargets.value] };
    await perform(async () => {
        const request = distributionRequest.value!;
        const { data } = await fleetQueueReleaseDistribution(request.digest, request.id, request.targets);
        distributionBatch.value = data.batchId;
        releaseTasks.value = [...data.tasks, ...releaseTasks.value.filter(t => t.batchId !== data.batchId)];
        distributionRequest.value = undefined;
    });
}
async function installNodes() {
    if (!installRequest.value) {
        if (!selected.value || !distributionTargets.value.length || distributionTargets.value.length > 4) return;
        try { await ElMessageBox.confirm('确认节点已缓存同一签名包，所有业务写入已停止？将依次停止节点管理服务、冷备份及升级，健康失败时回滚。', '维护窗口确认', { type: 'warning' }); } catch { return; }
        installRequest.value = { id: crypto.randomUUID(), digest: selected.value.sha256, targets: [...distributionTargets.value] };
    }
    await perform(async () => {
        const request = installRequest.value!;
        const { data } = await fleetQueueReleaseInstall(request.digest, request.id, request.targets);
        installBatch.value = data.batchId;
        releaseTasks.value = [...data.tasks, ...releaseTasks.value.filter(t => t.batchId !== data.batchId)];
        installRequest.value = undefined;
    });
}
async function installLocal() {
    if (!localRequest.value) {
        if (!selected.value) return;
        try { await ElMessageBox.confirm('确认所有子节点升级已结束、任务队列已排空、业务写入已停止？主控将短时离线；升级失败时可能恢复冷备份并丢弃快照后的变更。', '主控维护确认', { type: 'warning' }); } catch { return; }
        localRequest.value = { id: crypto.randomUUID(), digest: selected.value.sha256 };
    }
    await perform(async () => {
        const request = localRequest.value!;
        const { data } = await fleetQueueLocalUpgrade(request.digest, request.id);
        localJobs.value = [data, ...localJobs.value.filter(j => j.id !== data.id)];
        localRequest.value = undefined;
    });
}
async function upgrade(dryRun: boolean) {
    if (!selected.value || !targets.value.length || (!dryRun && !checked.value)) return;
    if (!dryRun) { try { await ElMessageBox.confirm('确认逐个升级所选 Fleet Agent？原生 Agent 不会被替换。', '升级确认', { type: 'warning' }); } catch { return; } }
    await perform(async () => {
        checked.value = false;
        results.value = (await fleetCachedAgentUpgrade(selected.value!.sha256, arch.value, targets.value, dryRun)).data;
        checked.value = dryRun && results.value.length === targets.value.length && results.value.every(r => r.state === 'ready');
    });
}
</script>
<style scoped>.toolbar { display:flex; flex-wrap:wrap; gap:12px; align-items:center; margin:12px 0; }</style>
