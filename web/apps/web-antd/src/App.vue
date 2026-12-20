<script setup lang="ts">
import { computed } from 'vue';

import { usePreferences } from '@vben/preferences';
import { ConfigProvider, theme } from 'ant-design-vue';
import zhCN from 'ant-design-vue/es/locale/zh_CN';

const { isDark } = usePreferences();
const config = computed(() => ({
  algorithm: isDark.value ? theme.darkAlgorithm : theme.defaultAlgorithm,
  token: {
    colorBgContainer: isDark.value ? '#16212a' : '#ffffff',
    colorTextPlaceholder: isDark.value ? '#92a7b8' : '#6c7a89',
    colorBorder: isDark.value ? '#354756' : '#d7dee6',
    colorPrimary: isDark.value ? '#67d9c7' : '#076e60',
    borderRadius: 8,
    fontFamily: 'inherit',
    controlHeight: 36,
  },
  components: {
  },
}));
function popupContainer(trigger?: HTMLElement) {
  return trigger?.closest<HTMLElement>('[role="dialog"]') ?? document.body;
}
</script>

<template>
  <ConfigProvider :locale="zhCN" :theme="config" :get-popup-container="popupContainer">
    <RouterView />
  </ConfigProvider>
</template>
