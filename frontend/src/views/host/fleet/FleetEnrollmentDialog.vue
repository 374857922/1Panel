<template>
    <el-dialog v-model="visible" :title="t('fleetDialogs.enroll')" width="620px" destroy-on-close>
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
        <template #footer>
            <el-button @click="visible = false">{{ t('fleetDialogs.close') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n';

defineProps<{ busy: boolean }>();
defineEmits<{
    createInvitation: [];
    submitEnrollment: [];
    copyToken: [token: string];
}>();
const visible = defineModel<boolean>({ required: true });
const enrollment = defineModel<{ name: string; endpoint: string; token: string; csr: string }>('enrollment', {
    required: true,
});

const { t } = useI18n();
</script>

<style scoped>
.dialog-form { margin-top: 18px; }
.copy-button { margin-top: 6px; }
.helper-text { margin: 12px 0 0; color: var(--el-text-color-secondary); line-height: 1.6; font-size: 12px; }
</style>
