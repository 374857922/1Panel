<template>
    <el-dialog
        v-model="visible"
        :title="t('fleetDialogs.rotateCertificate')"
        width="min(620px, 95vw)"
        append-to-body
        :show-close="!busy"
        :close-on-press-escape="!busy"
        :close-on-click-modal="false"
        @closed="reset"
    >
        <template v-if="node">
            <el-descriptions :column="1" border>
                <el-descriptions-item :label="t('fleetDialogs.nodeName')">
                    {{ node.displayName || node.name }} · {{ node.endpoint }}
                </el-descriptions-item>
                <el-descriptions-item v-if="!pairing" :label="t('fleetDialogs.certificateFingerprint')">
                    <span class="fingerprint">{{ fingerprint }}</span>
                </el-descriptions-item>
            </el-descriptions>
            <template v-if="pairing">
                <el-alert :title="committed ? '新证书已通过独立 mTLS 探测并生效' : '候选证书已准备，旧证书仍有效。下载配对文件，在目标机执行 rotate 后，再点击验证并提交。支持热加载的新 Agent 无需重启，旧 Agent 仍需重启。'" :type="committed ? 'success' : 'warning'" :closable="false" />
                <el-alert v-if="proofFailed" title="尚未验证新证书，请确认目标机已激活候选证书后重试。旧证书未被主控主动替换。" type="error" :closable="false" />
                <p class="fingerprint">{{ t('fleetDialogs.caFingerprint') }} {{ pairing.caFingerprint }}</p>
            </template>
            <el-alert v-else-if="attempted" title="准备操作未确认，可以重试；已存在的候选证书会被重新返回。" type="warning" :closable="false" />
            <template v-else>
                <el-alert title="第一阶段仅签发候选证书，不替换当前证书。目标机切换后需立即验证提交；期间远程管理可能短暂不可用。" type="warning" :closable="false" />
                <el-checkbox v-model="confirmed">{{ t('fleetDialogs.rotationConfirmWindow') }}</el-checkbox>
            </template>
        </template>
        <template #footer>
            <el-button :disabled="busy" @click="visible = false">{{ t('fleetDialogs.close') }}</el-button>
            <el-button v-if="pairing" type="primary" @click="downloadFleetPairing(pairing)">
                {{ t('fleetDialogs.downloadPairing') }}
            </el-button>
            <el-button v-if="pairing && !committed" type="success" :loading="busy" @click="commitRotation">验证并提交</el-button>
            <el-button v-if="!pairing" type="primary" :loading="busy" :disabled="!confirmed || !node" @click="rotate">
                {{ t('fleetDialogs.rotateCertificate') }}
            </el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { fleetRotateCertificate, fleetCommitCertificateRotation, type FleetNode, type FleetPairing } from '@/api/modules/fleet';
import { downloadFleetPairing } from './pairing-download';

const props = defineProps<{ node: FleetNode; fingerprint: string }>();
const emit = defineEmits<{ refresh: [nodeId: string] }>();
const visible = defineModel<boolean>({ required: true });
const { t } = useI18n();
const confirmed = ref(false);
const busy = ref(false);
const attempted = ref(false);
const pairing = ref<FleetPairing>();
const proofFailed = ref(false);
const committed = ref(false);

async function rotate() {
    if (busy.value || !confirmed.value) return;
    const id = props.node.id;
    busy.value = true;
    try {
        pairing.value = (await fleetRotateCertificate(id, props.fingerprint)).data;
    } catch {
        pairing.value = undefined;
    } finally {
        busy.value = false;
        attempted.value = true;
    }
}

async function commitRotation() {
    if (busy.value || !pairing.value || committed.value) return;
    busy.value = true;
    proofFailed.value = false;
    try {
        await fleetCommitCertificateRotation(props.node.id, props.fingerprint);
        committed.value = true;
        emit('refresh', props.node.id);
    } catch { proofFailed.value = true; }
    finally { busy.value = false; }
}

function reset() {
    confirmed.value = false;
    attempted.value = false;
    pairing.value = undefined;
    proofFailed.value = false;
    committed.value = false;
}
</script>

<style scoped>
.fingerprint { overflow-wrap: anywhere; }
.el-descriptions, .el-alert { margin-bottom: 12px; }
</style>
