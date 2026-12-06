<template>
    <div class="flex flex-wrap items-center gap-2">
        <span>1Panel Fleet</span>
        <el-tag type="info">{{ version || '独立发行版' }}</el-tag>
        <el-link v-if="isAdmin" type="primary" underline="never" @click="visible = true">集群升级中心</el-link>
        <FleetReleaseCenter v-if="isAdmin" v-model="visible" @version="version = $event" />
    </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { fleetReleaseStatus } from '@/api/modules/fleet';
import { useGlobalStore } from '@/composables/useGlobalStore';
import FleetReleaseCenter from './FleetReleaseCenter.vue';
const { isAdmin } = useGlobalStore();
const visible = ref(false);
const version = ref('');
onMounted(async () => {
    if (!isAdmin.value) return;
    try { const { data } = await fleetReleaseStatus(); version.value = data.currentVersion || data.revision; } catch { /* local release center can be reopened */ }
});
</script>
