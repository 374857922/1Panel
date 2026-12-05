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
                <el-alert :title="t('fleetDialogs.rotationNextSteps')" type="success" :closable="false" />
                <p class="fingerprint">{{ t('fleetDialogs.caFingerprint') }} {{ pairing.caFingerprint }}</p>
            </template>
            <el-alert v-else-if="attempted" :title="t('fleetDialogs.rotationUnconfirmed')" type="warning" :closable="false" />
            <template v-else>
                <el-alert :title="t('fleetDialogs.rotationInterruption')" type="warning" :closable="false" />
                <el-checkbox v-model="confirmed">{{ t('fleetDialogs.rotationConfirmWindow') }}</el-checkbox>
            </template>
        </template>
        <template #footer>
            <el-button :disabled="busy" @click="visible = false">{{ t('fleetDialogs.close') }}</el-button>
            <el-button v-if="pairing" type="primary" @click="downloadFleetPairing(pairing)">
                {{ t('fleetDialogs.downloadPairing') }}
            </el-button>
            <el-button v-else type="danger" :loading="busy" :disabled="!confirmed || attempted || !node" @click="rotate">
                {{ t('fleetDialogs.rotateCertificate') }}
            </el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { fleetRotateCertificate, type FleetNode, type FleetPairing } from '@/api/modules/fleet';
import { downloadFleetPairing } from './pairing-download';

const props = defineProps<{ node: FleetNode; fingerprint: string }>();
const emit = defineEmits<{ refresh: [nodeId: string] }>();
const visible = defineModel<boolean>({ required: true });
const { t } = useI18n();
const confirmed = ref(false);
const busy = ref(false);
const attempted = ref(false);
const pairing = ref<FleetPairing>();

async function rotate() {
    if (busy.value || attempted.value || !confirmed.value) return;
    const id = props.node.id;
    busy.value = true;
    try {
        pairing.value = (await fleetRotateCertificate(id, props.fingerprint)).data;
    } catch {
        pairing.value = undefined;
    } finally {
        busy.value = false;
        attempted.value = true;
        emit('refresh', id);
    }
}

function reset() {
    confirmed.value = false;
    attempted.value = false;
    pairing.value = undefined;
}
</script>

<style scoped>
.fingerprint { overflow-wrap: anywhere; }
.el-descriptions, .el-alert { margin-bottom: 12px; }
</style>
