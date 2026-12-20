import { createApp } from 'vue';
import { createRouter, createWebHashHistory } from 'vue-router';

import { setupVbenForm, useVbenForm } from '@vben-core/form-ui';
import { globalShareState } from '@vben-core/shared/global-state';
import { setupI18n } from '@vben/locales';
import { setupVbenVxeTable } from '@vben/plugins/vxe-table';
import { initPreferences } from '@vben/preferences';
import { InputNumber } from 'ant-design-vue';

import '@vben-core/design';
import 'vxe-table/lib/style.css';
import 'vxe-pc-ui/lib/style.css';
import './style.css';

import App from './App.vue';

async function bootstrap() {
  await initPreferences({
    namespace: 'cpa-provider-balance',
    overrides: { app: { locale: 'zh-CN' }, theme: { colorPrimary: '171 83% 25%' } },
  });
  globalShareState.setComponents({ InputNumber });
  setupVbenForm({ config: { baseModelPropName: 'value' } });
  setupVbenVxeTable({ configVxeTable: () => {}, useVbenForm });

  const router = createRouter({
    history: createWebHashHistory(),
    routes: [
      { path: '/', component: () => import('./views/provider-balance/BalancePage.vue') },
      { path: '/:pathMatch(.*)*', redirect: '/' },
    ],
  });
  const app = createApp(App);
  await setupI18n(app, { defaultLocale: 'zh-CN' });
  app.use(router);
  await router.isReady();
  app.mount('#app');
}

void bootstrap().catch(() => {
  const root = document.querySelector('#app');
  if (root) root.textContent = '余额面板初始化失败，请重新加载页面。';
});
