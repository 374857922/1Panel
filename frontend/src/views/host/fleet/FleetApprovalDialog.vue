<template>
    <el-dialog v-model="visible" :title="t('fleetDialogs.approve')" width="520px">
        <p>{{ t('fleetDialogs.approvalHelp') }}</p>
        <el-input v-model="fingerprint" :placeholder="t('fleetDialogs.fingerprintPlaceholder')" />
        <template #footer>
            <el-button @click="visible = false">{{ t('fleetDialogs.cancel') }}</el-button>
            <el-button
                type="primary"
                :disabled="busy || !expectedFingerprint || fingerprint !== expectedFingerprint"
                @click="$emit('approve')"
            >{{ t('fleetDialogs.confirmApproval') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n';

defineProps<{ busy: boolean; expectedFingerprint?: string }>();
defineEmits<{ approve: [] }>();
const visible = defineModel<boolean>({ required: true });
const fingerprint = defineModel<string>('fingerprint', { required: true });

const { t } = useI18n();
</script>
