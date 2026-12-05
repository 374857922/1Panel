<template>
    <el-dialog v-model="visible" :title="t('fleetDialogs.edit')" width="500px" destroy-on-close>
        <el-form :model="editForm" label-width="100px">
            <el-form-item :label="t('fleetDialogs.displayName')">
                <el-input v-model="editForm.displayName" maxlength="128" show-word-limit />
            </el-form-item>
            <el-form-item :label="t('fleetDialogs.group')">
                <el-input v-model="editForm.group" maxlength="64" show-word-limit :placeholder="t('fleetDialogs.groupExample')" />
            </el-form-item>
            <el-form-item :label="t('fleetDialogs.remark')">
                <el-input v-model="editForm.remark" type="textarea" :rows="3" maxlength="512" show-word-limit />
            </el-form-item>
        </el-form>
        <template #footer>
            <el-button @click="visible = false">{{ t('fleetDialogs.cancel') }}</el-button>
            <el-button type="primary" :disabled="busy" @click="$emit('save')">{{ t('fleetDialogs.save') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n';

defineProps<{ busy: boolean }>();
defineEmits<{ save: [] }>();
const visible = defineModel<boolean>({ required: true });
const editForm = defineModel<{ id: string; displayName: string; group: string; remark: string }>('editForm', {
    required: true,
});

const { t } = useI18n();
</script>
