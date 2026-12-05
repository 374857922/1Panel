<template>
    <el-dialog
        v-model="visible"
        :title="t('fleetDialogs.audit')"
        width="min(1000px, 96vw)"
        append-to-body
        @open="load(true)"
    >
        <el-switch v-model="healthOnly" active-text="仅节点异常与恢复" :disabled="busy" @change="load(true)" />
        <el-alert v-if="failed" :title="t('fleetDialogs.auditLoadFailed')" type="error" :closable="false" />
        <el-table v-loading="busy" :data="items" row-key="id" max-height="52vh" :empty-text="t('fleetDialogs.auditEmpty')">
            <el-table-column :label="t('fleetDialogs.auditTime')" min-width="160">
                <template #default="{ row }">{{ formatTime(row.createdAt) }}</template>
            </el-table-column>
            <el-table-column prop="actor" :label="t('fleetDialogs.auditActor')" min-width="110" show-overflow-tooltip />
            <el-table-column prop="action" :label="t('fleetDialogs.auditAction')" min-width="180" show-overflow-tooltip />
            <el-table-column prop="targetId" :label="t('fleetDialogs.auditTarget')" min-width="210" show-overflow-tooltip />
            <el-table-column prop="outcome" :label="t('fleetDialogs.auditOutcome')" min-width="105" />
            <el-table-column type="expand">
                <template #default="{ row }">
                    <el-descriptions :column="1" class="audit-details">
                        <el-descriptions-item :label="t('fleetDialogs.auditResource')">
                            {{ [row.resourceType, row.resourceId].filter(Boolean).join(' · ') || '—' }}
                        </el-descriptions-item>
                        <el-descriptions-item :label="t('fleetDialogs.auditOperation')">
                            {{ row.operationId || '—' }}
                        </el-descriptions-item>
                    </el-descriptions>
                </template>
            </el-table-column>
        </el-table>
        <template #footer>
            <el-button :disabled="busy" @click="load(true)">{{ t('fleetDialogs.auditRefresh') }}</el-button>
            <el-button v-if="hasMore" :loading="busy" @click="load(false)">{{ t('fleetDialogs.auditOlder') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { fleetRecentAudit, fleetHealthAlerts, type FleetAuditEvent } from '@/api/modules/fleet';

const pageSize = 50;
const visible = defineModel<boolean>({ required: true });
const { t } = useI18n();
const items = ref<FleetAuditEvent[]>([]);
const busy = ref(false);
const failed = ref(false);
const hasMore = ref(false);
const healthOnly = ref(false);

async function load(reset: boolean) {
    if (busy.value) return;
    const before = reset ? undefined : items.value.at(-1)?.id;
    if (!reset && before === undefined) return;
    busy.value = true;
    failed.value = false;
    try {
        const { data } = await (healthOnly.value ? fleetHealthAlerts(before, pageSize) : fleetRecentAudit(before, pageSize));
        items.value = reset ? data : [...items.value, ...data];
        hasMore.value = data.length === pageSize;
    } catch {
        if (reset) { items.value = []; hasMore.value = false; }
        failed.value = true;
    } finally {
        busy.value = false;
    }
}

function formatTime(value: string) {
    return new Date(value).toLocaleString();
}
</script>

<style scoped>
.audit-details { padding: 0 16px; }
</style>
