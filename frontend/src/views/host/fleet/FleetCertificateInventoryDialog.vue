<template>
    <el-dialog
        v-model="visible"
        :title="t('fleetDialogs.certificateInventory')"
        width="min(920px, 96vw)"
        append-to-body
        @open="load(true)"
    >
        <div class="inventory-filters">
            <el-select v-model="filter" :aria-label="t('fleetDialogs.certificateStatus')" :disabled="busy" @change="load(true)">
                <el-option
                    v-for="status in filters"
                    :key="status"
                    :label="t('fleetDialogs.certificateStatuses.' + status)"
                    :value="status"
                />
            </el-select>
            <el-button :disabled="busy" @click="load(true)">{{ t('fleetDialogs.auditRefresh') }}</el-button>
            <el-button @click="rolloutVisible = true">根 CA 轮换准备</el-button>
        </div>
        <el-alert
            v-if="ca"
            :type="ca.status === 'valid' ? 'success' : ca.status === 'expiring' ? 'warning' : 'error'"
            :title="'Fleet 根 CA：' + (ca.status === 'valid' ? '有效' : ca.status === 'expiring' ? '即将到期（180 天内）' : '不可用或失效')"
            :description="ca.notAfter ? '有效期至 ' + new Date(ca.notAfter).toLocaleString() + ' · SHA256 ' + ca.fingerprint : '请检查主控 CA 文件和有效期，不要直接重新初始化。'"
            :closable="false"
            show-icon
        />
        <p class="inventory-help">{{ t('fleetDialogs.certificateInventoryHelp') }}</p>
        <el-alert v-if="failed" :title="t('fleetDialogs.certificateInventoryFailed')" type="error" :closable="false" />
        <el-table
            v-loading="busy"
            :data="items"
            row-key="nodeId"
            max-height="52vh"
            :empty-text="t('fleetDialogs.certificateInventoryEmpty')"
        >
            <el-table-column :label="t('fleetDialogs.nodeName')" min-width="145" show-overflow-tooltip>
                <template #default="{ row }">
                    {{ row.displayName || row.name }}
                    <el-tag v-if="row.nodeState === 'disabled'" type="info" size="small">
                        {{ t('fleetDialogs.certificateNodeDisabled') }}
                    </el-tag>
                </template>
            </el-table-column>
            <el-table-column prop="endpoint" :label="t('fleetDialogs.agentAddress')" min-width="180" show-overflow-tooltip />
            <el-table-column :label="t('fleetDialogs.certificateStatus')" min-width="150">
                <template #default="{ row }">
                    <el-tag :type="statusType[row.status as FleetCertificateStatus]">
                        {{ t('fleetDialogs.certificateStatuses.' + row.status) }}
                    </el-tag>
                </template>
            </el-table-column>
            <el-table-column :label="t('fleetDialogs.certificateExpiresAt')" min-width="155">
                <template #default="{ row }">{{ row.notAfter ? new Date(row.notAfter).toLocaleString() : '—' }}</template>
            </el-table-column>
            <el-table-column :label="t('fleetDialogs.auditAction')" min-width="105">
                <template #default="{ row }">
                    <el-button link type="primary" :disabled="busy" @click="openNode(row.nodeId)">
                        {{ t('fleetDialogs.certificateNodeDetails') }}
                    </el-button>
                </template>
            </el-table-column>
        </el-table>
        <template v-if="nextAfter" #footer>
            <el-button :loading="busy" @click="load(false)">{{ t('fleetDialogs.certificateLoadMore') }}</el-button>
        </template>
    </el-dialog>
    <FleetCARolloutDialog v-model="rolloutVisible" />
</template>

<script setup lang="ts">
import { ref } from 'vue';
import { useI18n } from 'vue-i18n';
import {
    fleetCertificateInventory,
    type FleetCertificateFilter,
    type FleetCertificateInventoryItem,
    type FleetCertificateStatus,
} from '@/api/modules/fleet';

import FleetCARolloutDialog from './FleetCARolloutDialog.vue';
const rolloutVisible = ref(false);
const visible = defineModel<boolean>({ required: true });
const emit = defineEmits<{ select: [nodeId: string] }>();
const { t } = useI18n();

const filters: FleetCertificateFilter[] = ['attention', 'all', 'expiring', 'expired', 'missing', 'not_yet_valid', 'valid'];
const statusType: Record<FleetCertificateStatus, 'warning' | 'danger' | 'success' | 'info'> = {
    missing: 'info',
    expired: 'danger',
    not_yet_valid: 'danger',
    expiring: 'warning',
    valid: 'success',
};
const filter = ref<FleetCertificateFilter>('attention');
const items = ref<FleetCertificateInventoryItem[]>([]);
const nextAfter = ref<string>();
const busy = ref(false);
const failed = ref(false);
const ca = ref<{ status: string; notAfter?: string; fingerprint?: string }>();

async function load(reset: boolean) {
    if (busy.value || (!reset && !nextAfter.value)) return;
    if (reset) {
        items.value = [];
        ca.value = undefined;
        nextAfter.value = undefined;
    }
    busy.value = true;
    failed.value = false;
    try {
        const { data } = await fleetCertificateInventory(filter.value, nextAfter.value);
        items.value = reset ? data.items : [...items.value, ...data.items];
        nextAfter.value = data.nextAfter || undefined;
        ca.value = data.ca;
    } catch {
        failed.value = true;
    } finally {
        busy.value = false;
    }
}

function openNode(nodeId: string) {
    visible.value = false;
    emit('select', nodeId);
}
</script>

<style scoped>
.inventory-filters {
    display: flex;
    gap: 8px;
    margin-bottom: 12px;
}
.inventory-filters .el-select { width: min(240px, 70%); }
.inventory-help { margin: 0 0 12px; color: var(--el-text-color-secondary); }
</style>
