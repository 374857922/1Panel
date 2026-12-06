<template>
    <el-dialog v-model="visible" :title="t('fleetDialogs.enroll')" width="660px" destroy-on-close @open="resetSSH">
        <el-tabs v-model="activeTab">
            <el-tab-pane label="SSH 一键接入（推荐）" name="ssh">
                <el-alert
                    title="填写被控端内网/组网监听地址与 root SSH 凭据，主控端将全自动完成私钥/CSR 生成、证书签发、配对下发、服务启动与连通探测。SSH 凭据仅一次性使用，不落库不记录日志。"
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
                    <el-form-item label="节点名称" required>
                        <el-input v-model="sshForm.name" maxlength="64" placeholder="例如 edge-node-01" :disabled="busy" />
                    </el-form-item>
                    <el-form-item label="监听地址" required>
                        <el-input v-model="sshForm.endpoint" placeholder="https://10.0.0.2:9443（内网或 ZeroTier IP:端口）" :disabled="busy" />
                    </el-form-item>
                    <el-form-item label="SSH 地址 / 端口">
                        <div class="ssh-addr-row">
                            <el-input v-model="sshForm.sshHost" placeholder="留空默认使用上方监听地址 IP" :disabled="busy" />
                            <el-input-number v-model="sshForm.sshPort" :min="1" :max="65535" :disabled="busy" controls-position="right" class="ssh-port" />
                        </div>
                    </el-form-item>
                    <el-form-item label="SSH 认证方式">
                        <el-radio-group v-model="sshForm.authMode" :disabled="busy">
                            <el-radio value="password">Root 密码</el-radio>
                            <el-radio value="key">Root 私钥</el-radio>
                        </el-radio-group>
                    </el-form-item>
                    <el-form-item v-if="sshForm.authMode === 'password'" label="Root 密码" required>
                        <el-input v-model="sshForm.sshPassword" type="password" show-password autocomplete="new-password" placeholder="输入被控端 root SSH 密码" :disabled="busy" />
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
                            一键自动接入
                        </el-button>
                    </el-form-item>
                </el-form>
                <p class="helper-text">
                    支持全新空白 Linux 服务器（amd64 / arm64）：若目标机尚未安装 1Panel Agent 或 Fleet Agent，主控端将自动通过 SSH 下发对应架构二进制、初始化服务并完成 mTLS 证书签发与接入。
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
import type { FleetSSHEnrollRequest } from '@/api/modules/fleet';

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
    name: '',
    endpoint: '',
    sshHost: '',
    sshPort: 22,
    authMode: 'password' as 'password' | 'key',
    sshPassword: '',
    sshPrivateKey: '',
    sshPassphrase: '',
    group: '',
    remark: '',
});

const canSubmitSSH = computed(() => {
    if (!sshForm.name.trim() || !sshForm.endpoint.trim()) return false;
    return sshForm.authMode === 'password'
        ? sshForm.sshPassword.length > 0
        : sshForm.sshPrivateKey.trim().length > 0;
});

function resetSSH() {
    activeTab.value = 'ssh';
    sshForm.name = '';
    sshForm.endpoint = '';
    sshForm.sshHost = '';
    sshForm.sshPort = 22;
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
    if (endpoint && !/^https?:\/\//i.test(endpoint)) {
        endpoint = 'https://' + endpoint;
    }
    emit('quickEnroll', {
        name: sshForm.name.trim(),
        endpoint,
        sshHost: sshForm.sshHost.trim() || undefined,
        sshPort: sshForm.sshPort,
        sshUser: 'root',
        authMode: sshForm.authMode,
        sshPassword: sshForm.authMode === 'password' ? sshForm.sshPassword : undefined,
        sshPrivateKey: sshForm.authMode === 'key' ? sshForm.sshPrivateKey : undefined,
        sshPassphrase: sshForm.authMode === 'key' && sshForm.sshPassphrase ? sshForm.sshPassphrase : undefined,
        group: sshForm.group.trim() || undefined,
        remark: sshForm.remark.trim() || undefined,
    });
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
