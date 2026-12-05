<template>
    <RouterButton :buttons="buttons" />
    <el-alert v-if="!isXpackOrEE && currentNode !== 'local'" type="warning" :closable="false" title="远程防火墙当前为只读管理。规则、转发及服务变更暂未具备自动回滚保护，请使用服务器本机控制台修改。" />
</template>

<script lang="ts" setup>
import i18n from '@/lang';
import { useGlobalStore } from '@/composables/useGlobalStore';
const { currentNode, isXpackOrEE } = useGlobalStore();

const buttons = [
    {
        label: i18n.global.t('firewall.systemFirewall'),
        path: '/hosts/firewall/rules',
    },
    {
        label: i18n.global.t('firewall.dockerGuard'),
        path: '/hosts/firewall/docker',
    },
    {
        label: i18n.global.t('firewall.forwardRule', 2),
        path: '/hosts/firewall/forward',
    },
    {
        label: i18n.global.t('commons.button.set'),
        path: '/hosts/firewall/setting',
    },
];
</script>
