<template>
    <el-dialog v-model="visible" :title="t('fleetDialogs.enroll')" width="660px" destroy-on-close @open="resetSSH">
        <el-tabs v-model="activeTab">
            <el-tab-pane label="SSH 一键接入（推荐）" name="ssh">
                <el-alert
                    title="填写被控端内网/组网监听地址与 SSH 凭据（普通用户须配置免交互 sudo），主控端将全自动完成私钥/CSR 生成、证书签发、配对下发、服务启动与连通探测。SSH 凭据仅一次性使用，不落库不记录日志。"
                    type="info"
                    :closable="false"
                    show-icon
                />
                <el-alert
                    v-if="sshError"
                    :title="sshError"
                    type="error"
                    :closable="false"
                    show-icon
                    class="ssh-error-alert"
                />
                <el-form :model="sshForm" label-width="112px" class="dialog-form">
                    <el-form-item label="安装记录">
                        <el-select v-model="sshForm.resumeId" placeholder="新建接入 / 选择未完成记录" clearable :disabled="busy" @change="selectTransaction">
                            <el-option v-for="item in transactions" :key="item.id" :value="item.id"
                                :label="item.name + ' · ' + item.phase + ' · ' + item.state" />
                        </el-select>
                        <el-button :disabled="busy" @click="loadTransactions">刷新</el-button>
                        <div v-if="selectedTransaction" class="helper-text">
                            {{ selectedTransaction.id }} · {{ selectedTransaction.phase }}
                            <span v-if="!selectedTransaction.nodeId">（未完成注册，核查并保留原生服务和数据）</span>
                            <el-button v-if="!selectedTransaction.nodeId && selectedTransaction.fleetBinarySHA256" link type="warning" :disabled="busy || compensating || !hasSSHCredentials" @click="compensateBinary">安全清理本次 Fleet 二进制</el-button>
                            <el-button v-if="!selectedTransaction.nodeId && !selectedTransaction.fleetBinarySHA256 && selectedTransaction.state === 'open'" link type="warning" :disabled="busy" @click="abandonTransaction">确认放弃记录</el-button>
                        </div>
                        <div v-if="transactionError" class="helper-text">{{ transactionError }}</div>
                        <div v-if="compensating" class="helper-text">正在通过原 SSH 主机指纹核验安装产物…</div>
                    </el-form-item>
                    <el-form-item label="节点名称" required>
                        <el-input v-model="sshForm.name" maxlength="64" placeholder="例如 edge-node-01" :disabled="busy" />
                    </el-form-item>
                    <el-form-item label="节点私网地址" required>
                        <el-input v-model="sshForm.endpoint" placeholder="例如 10.0.0.2（默认 9443）" :disabled="busy" />
                    </el-form-item>
                    <el-form-item label="SSH 地址 / 端口">
                        <div class="ssh-addr-row">
                            <el-input v-model="sshForm.sshHost" placeholder="仅当 SSH 地址不同才填写" :disabled="busy" />
                            <el-input-number v-model="sshForm.sshPort" :min="1" :max="65535" :disabled="busy" controls-position="right" class="ssh-port" />
                        </div>
                    </el-form-item>
                    <el-form-item label="SSH 用户" required>
                        <el-input v-model="sshForm.sshUser" placeholder="root / ubuntu / debian" :disabled="busy" />
                    </el-form-item>
                    <el-form-item label="主机指纹" required>
                        <el-input v-model="sshForm.sshHostFingerprint" placeholder="SHA256:..." :disabled="busy" />
                        <div class="helper-text">请在可信目标机控制台执行 ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub，核对 SHA256 指纹后填写。</div>
                    </el-form-item>
                    <el-form-item label="SSH 认证方式">
                        <el-radio-group v-model="sshForm.authMode" :disabled="busy">
                            <el-radio value="password">SSH 密码</el-radio>
                            <el-radio value="key">SSH 私钥</el-radio>
                        </el-radio-group>
                    </el-form-item>
                    <el-form-item v-if="sshForm.authMode === 'password'" label="SSH 密码" required>
                        <el-input v-model="sshForm.sshPassword" type="password" show-password autocomplete="new-password" placeholder="输入被控端 SSH 密码" :disabled="busy" />
                    </el-form-item>
                    <template v-else>
                        <el-form-item label="SSH 私钥" required>
                            <el-input v-model="sshForm.sshPrivateKey" type="textarea" :rows="4" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" :disabled="busy" />
                        </el-form-item>
                        <el-form-item label="私钥密码短语">
                            <el-input v-model="sshForm.sshPassphrase" type="password" show-password autocomplete="new-password" placeholder="无密码短语可留空" :disabled="busy" />
                        </el-form-item>
                    </template>
                    <el-form-item label="分组 / 备注">
                        <div class="ssh-meta-row">
                            <el-input v-model="sshForm.group" maxlength="64" placeholder="分组（可选）" :disabled="busy" />
                            <el-input v-model="sshForm.remark" maxlength="200" placeholder="备注（可选）" :disabled="busy" />
                        </div>
                    </el-form-item>
                    <el-form-item>
                        <el-button type="primary" :loading="busy" :disabled="busy || !canSubmitSSH" @click="submitSSH">
                            {{ sshForm.resumeId ? '验证并恢复接入' : '一键自动接入' }}
                        </el-button>
                    </el-form-item>
                </el-form>
                <p class="helper-text">
                    通过一键安装部署的主控会为全新 amd64 / arm64 子节点下发已验签组件，自动配对并启用独立 Updater。已有原生 Agent 的主机只执行 Fleet 接入。
                </p>
            </el-tab-pane>

            <el-tab-pane label="手动离线模式" name="manual">
                <el-alert
                    :title="t('fleetDialogs.enrollmentFlow')"
                    type="info"
                    :closable="false"
                    show-icon
                />
                <el-form :model="enrollment" label-width="112px" class="dialog-form">
                    <el-form-item :label="t('fleetDialogs.nodeName')">
                        <el-input v-model="enrollment.name" maxlength="64" :placeholder="t('fleetDialogs.nodeExample')" />
                    </el-form-item>
                    <el-form-item :label="t('fleetDialogs.agentAddress')">
                        <el-input v-model="enrollment.endpoint" placeholder="https://10.0.0.2:9443" />
                    </el-form-item>
                    <el-form-item>
                        <el-button type="primary" :disabled="busy || !enrollment.name || !enrollment.endpoint" @click="$emit('createInvitation')">
                            {{ t('fleetDialogs.invite') }}
                        </el-button>
                    </el-form-item>
                    <el-form-item v-if="enrollment.token" :label="t('fleetDialogs.token')">
                        <el-input v-model="enrollment.token" type="textarea" :rows="2" readonly />
                        <el-button class="copy-button" @click="$emit('copyToken', enrollment.token)">{{ t('fleetDialogs.copyToken') }}</el-button>
                    </el-form-item>
                    <el-form-item v-if="enrollment.token" label="Agent CSR">
                        <el-input v-model="enrollment.csr" type="textarea" :rows="5" :placeholder="t('fleetDialogs.csrPlaceholder')" />
                    </el-form-item>
                    <el-form-item v-if="enrollment.token">
                        <el-button type="success" :disabled="busy || !enrollment.csr" @click="$emit('submitEnrollment')">{{ t('fleetDialogs.submitEnrollment') }}</el-button>
                    </el-form-item>
                </el-form>
                <p class="helper-text">
                    {{ t('fleetDialogs.enrollmentHelp') }}
                    {{ t('fleetDialogs.verifyFingerprint') }}
                </p>
            </el-tab-pane>
        </el-tabs>
        <template #footer>
            <el-button :disabled="busy" @click="visible = false">{{ t('fleetDialogs.close') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { fleetSSHTransactions, fleetAbandonSSHTransaction, fleetQuickEnrollSSH, type FleetSSHEnrollmentTransaction, type FleetSSHEnrollRequest } from '@/api/modules/fleet';
import { ElMessageBox } from 'element-plus';

defineProps<{ busy: boolean; sshError?: string }>();
const emit = defineEmits<{
    createInvitation: [];
    submitEnrollment: [];
    copyToken: [token: string];
    quickEnroll: [payload: FleetSSHEnrollRequest];
}>();
const visible = defineModel<boolean>({ required: true });
const enrollment = defineModel<{ name: string; endpoint: string; token: string; csr: string }>('enrollment', {
    required: true,
});

const { t } = useI18n();
const activeTab = ref<'ssh' | 'manual'>('ssh');
const sshForm = reactive({
    resumeId: '',
    name: '',
    endpoint: '',
    sshHost: '',
    sshPort: 22,
    sshUser: 'root',
    sshHostFingerprint: '',
    authMode: 'password' as 'password' | 'key',
    sshPassword: '',
    sshPrivateKey: '',
    sshPassphrase: '',
    group: '',
    remark: '',
});

const transactions = ref<FleetSSHEnrollmentTransaction[]>([]);
const transactionError = ref('');
const compensating = ref(false);
const selectedTransaction = computed(() => transactions.value.find((item) => item.id === sshForm.resumeId));
async function loadTransactions() {
    transactionError.value = '';
    try { transactions.value = (await fleetSSHTransactions()).data.filter((item) => item.state === 'open'); }
    catch { transactionError.value = '读取安装记录失败'; }
}
function selectTransaction(id: string) {
    const item = transactions.value.find((v) => v.id === id);
    if (!item) return;
    sshForm.name = item.name;
    sshForm.endpoint = item.endpoint;
    sshForm.sshHost = item.sshHost;
    sshForm.sshPort = item.sshPort;
    sshForm.sshHostFingerprint = item.fingerprint;
    sshForm.sshPassword = '';
    sshForm.sshPrivateKey = '';
    sshForm.sshPassphrase = '';
}
async function abandonTransaction() {
    const item = selectedTransaction.value;
    if (!item || item.nodeId) return;
    try { await ElMessageBox.confirm('仅放弃未注册的安装记录，不会删除目标机文件或服务。请确认已人工检查残留状态。', '放弃安装记录', { type: 'warning' }); }
    catch { return; }
    try { await fleetAbandonSSHTransaction(item.id); sshForm.resumeId = ''; await loadTransactions(); }
    catch { transactionError.value = '放弃记录失败'; }
}
const hasSSHCredentials = computed(() => {
    if (!sshForm.name.trim() || !sshForm.endpoint.trim() || !sshForm.sshUser.trim() || !/^SHA256:[A-Za-z0-9+/]{43}$/.test(sshForm.sshHostFingerprint.trim())) return false;
    return sshForm.authMode === 'password'
        ? sshForm.sshPassword.length > 0
        : sshForm.sshPrivateKey.trim().length > 0;
});
const canSubmitSSH = computed(() => !compensating.value && (!sshForm.resumeId || !!selectedTransaction.value?.nodeId) && hasSSHCredentials.value);
async function compensateBinary() {
    const item = selectedTransaction.value;
    if (!item || item.nodeId || !item.fleetBinarySHA256 || !hasSSHCredentials.value || compensating.value) return;
    try { await ElMessageBox.confirm('仅清理本次安装且尚未注册的 Fleet 二进制；不删除原生 1Panel、身份文件或业务数据。', '确认安全清理', { type: 'warning' }); }
    catch { return; }
    compensating.value = true;
    transactionError.value = '';
    try {
        await fleetQuickEnrollSSH({ resumeId: item.id, compensateOnly: true, name: item.name, endpoint: item.endpoint, sshHost: item.sshHost, sshPort: item.sshPort, sshHostFingerprint: item.fingerprint, sshUser: sshForm.sshUser.trim(), authMode: sshForm.authMode, sshPassword: sshForm.authMode === 'password' ? sshForm.sshPassword : undefined, sshPrivateKey: sshForm.authMode === 'key' ? sshForm.sshPrivateKey : undefined, sshPassphrase: sshForm.authMode === 'key' ? sshForm.sshPassphrase : undefined });
        await loadTransactions();
    } catch { transactionError.value = '清理结果未确认，请检查原安装记录及目标机，不要强制删除。'; }
    finally { compensating.value = false; sshForm.sshPassword = ''; sshForm.sshPrivateKey = ''; sshForm.sshPassphrase = ''; }
}

function resetSSH() {
    activeTab.value = 'ssh';
    sshForm.resumeId = '';
    void loadTransactions();
    sshForm.name = '';
    sshForm.endpoint = '';
    sshForm.sshHost = '';
    sshForm.sshPort = 22;
    sshForm.sshUser = 'root';
    sshForm.sshHostFingerprint = '';
    sshForm.authMode = 'password';
    sshForm.sshPassword = '';
    sshForm.sshPrivateKey = '';
    sshForm.sshPassphrase = '';
    sshForm.group = '';
    sshForm.remark = '';
}

function submitSSH() {
    if (!canSubmitSSH.value) return;
    let endpoint = sshForm.endpoint.trim();
    if (!/^https?:\/\//i.test(endpoint)) {
        const address = /^[0-9a-f:]+$/i.test(endpoint) && endpoint.includes(':') ? `[${endpoint}]` : endpoint;
        endpoint = `https://${address}`;
    }
    if (/^https:\/\/(?:[0-9.]+|\[[0-9a-f:]+\])$/i.test(endpoint)) endpoint += ':9443';
    emit('quickEnroll', {
        resumeId: sshForm.resumeId || undefined,
        name: sshForm.name.trim(),
        endpoint,
        sshHost: sshForm.sshHost.trim() || undefined,
        sshPort: sshForm.sshPort,
        sshUser: sshForm.sshUser.trim(),
        sshHostFingerprint: sshForm.sshHostFingerprint.trim(),
        authMode: sshForm.authMode,
        sshPassword: sshForm.authMode === 'password' ? sshForm.sshPassword : undefined,
        sshPrivateKey: sshForm.authMode === 'key' ? sshForm.sshPrivateKey : undefined,
        sshPassphrase: sshForm.authMode === 'key' && sshForm.sshPassphrase ? sshForm.sshPassphrase : undefined,
        group: sshForm.group.trim() || undefined,
        remark: sshForm.remark.trim() || undefined,
    });
    sshForm.sshPassword = '';
    sshForm.sshPrivateKey = '';
    sshForm.sshPassphrase = '';
}
</script>

<style scoped>
.dialog-form { margin-top: 16px; }
.ssh-error-alert { margin-top: 12px; }
.copy-button { margin-top: 6px; }
.helper-text { margin: 12px 0 0; color: var(--el-text-color-secondary); line-height: 1.6; font-size: 12px; }
.ssh-addr-row { display: flex; gap: 8px; width: 100%; }
.ssh-port { width: 120px; flex-shrink: 0; }
.ssh-meta-row { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; width: 100%; }
</style>
