<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';

import { useVbenForm, z } from '@vben-core/form-ui';
import { useVbenDrawer } from '@vben-core/popup-ui';
import { useVbenVxeGrid } from '@vben/plugins/vxe-table';
import { updatePreferences, usePreferences } from '@vben/preferences';
import { Alert, Button, Input, Pagination, Spin, Switch } from 'ant-design-vue';
import {
  ArrowRight, Bell, CircleHelp, ClipboardList, Database, KeyRound, ListFilter, LogOut, Mail, Moon,
  RefreshCw, Search, Settings2, Sun, WalletCards,
} from 'lucide-vue-next';

import logoUrl from '../../../../../../logo.jpg';
import type { AlertSettings, BalanceResult, General, Provider, Snapshot } from './model';
import { ApiError, createAPI } from './api';
import Details from './Details.vue';
import EmailSettings from './EmailSettings.vue';
import NotificationSettings from './NotificationSettings.vue';
import {
  adapterNames, dateText, defaultGeneral, paginateProviders, providerPageSize, running, searchProviders, shortName, statusText, totalAmount,
} from './model';
import QuerySettings from './QuerySettings.vue';

const { isDark } = usePreferences();
const credential = ref('');
const signedIn = ref(false);
const connecting = ref(false);
const accessError = ref('');
const syncError = ref('');
const loading = ref(false);
const refreshAllBusy = ref(false);
const pendingMessage = ref('');
const rows = ref<Provider[]>([]);
const general = ref<General>(defaultGeneral);
const mergeDraft = ref(defaultGeneral.mergeSameBaseUrl);
const syncedAt = ref('');
const search = ref('');
const page = ref(1);
const sessionKey = ref('');
const api = createAPI(() => sessionKey.value);
let session = 0;
let formRevision = 0;
let poll: undefined | ReturnType<typeof setTimeout>;
let messageTimer: undefined | ReturnType<typeof setTimeout>;

const filtered = computed(() => searchProviders(rows.value, search.value));
const paged = computed(() => paginateProviders(filtered.value, page.value));
watch(search, () => { page.value = 1; });
watch(() => filtered.value.length, () => { page.value = paged.value.page; });

const active = computed(() => rows.value.filter((row) => row.config.enabled).length);
const detailsID = ref('');
const detail = computed(() => rows.value.find(row => row.id === detailsID.value));
const configRow = ref<Provider>();
const form = ref<InstanceType<typeof QuerySettings>>();
const testResult = ref<BalanceResult>();
const drawerError = ref('');
const testBusy = ref(false);
const saveBusy = ref(false);
const generalError = ref('');
const generalBusy = ref(false);

type AlertPanel = 'notifications' | 'email';
const alertData = ref<AlertSettings>();
const alertLoading = ref<AlertPanel>();
const alertSaving = ref(false);
const testingMail = ref(false);
const alertError = ref('');
const testMessage = ref('');
const notifyForm = ref<InstanceType<typeof NotificationSettings>>();
const mailForm = ref<InstanceType<typeof EmailSettings>>();
const alertBusy = computed(() => alertSaving.value || testingMail.value);

function clearAlertFeedback() {
  alertError.value = '';
  testMessage.value = '';
}

function resetAlertDrawer() {
  alertData.value = undefined;
  clearAlertFeedback();
}

const drawerClass = 'balance-drawer w-full sm:max-w-[540px]';
const alertOptions = {
  class: drawerClass,
  closeOnClickModal: false,
  onBeforeClose: () => !alertBusy.value,
  onClosed: resetAlertDrawer,
};
const [NotificationDrawer, notificationApi] = useVbenDrawer({ ...alertOptions });
const [EmailDrawer, emailApi] = useVbenDrawer({ ...alertOptions });
const [DetailsDrawer, detailsApi] = useVbenDrawer({ footer: false, class: drawerClass });
const [SettingsDrawer, settingsApi] = useVbenDrawer({
  class: drawerClass,
  closeOnClickModal: false,
  onBeforeClose: () => !saveBusy.value && !testBusy.value,
  onClosed: () => { configRow.value = undefined; testResult.value = undefined; },
});
const [GeneralDrawer, generalApi] = useVbenDrawer({
  class: 'balance-drawer w-full sm:max-w-[440px]',
  onBeforeClose: () => !generalBusy.value,
});

const [GeneralForm, generalForm] = useVbenForm({
  showDefaultActions: false,
  layout: 'vertical',
  wrapperClass: 'grid-cols-1',
  schema: [
    { component: 'InputNumber', label: '刷新间隔（分钟）', fieldName: 'intervalMinutes',
      rules: z.number().int().min(1).max(1440), componentProps: { min: 1, max: 1440, precision: 0, style: { width: '100%' } } },
    { component: 'InputNumber', label: '单次查询超时（秒）', fieldName: 'timeoutSeconds',
      rules: z.number().int().min(2).max(20), componentProps: { min: 2, max: 20, precision: 0, style: { width: '100%' } } },
    { component: 'InputNumber', label: '同时运行的查询数', fieldName: 'concurrency',
      rules: z.number().int().min(1).max(8), componentProps: { min: 1, max: 8, precision: 0, style: { width: '100%' } } },
  ],
});

const [Grid] = useVbenVxeGrid<Provider>({
  gridClass: 'provider-grid !p-0',
  gridOptions: {
    columns: [
      { field: 'name', title: '供应商', minWidth: 195, slots: { default: 'supplier' } },
      { field: 'baseUrl', title: 'Base URL', minWidth: 240, slots: { default: 'base' } },
      { field: 'state', title: '总余额', width: 184, align: 'right', slots: { default: 'total' } },
      { field: 'id', title: '操作', width: 180, align: 'right', slots: { default: 'actions' } },
    ],
    rowConfig: { keyField: 'id', useKey: true },
    showOverflow: false,
    headerRowClassName: 'provider-grid-head',
    showHeaderOverflow: true,
    columnConfig: { resizable: false },
    border: 'none',
    emptyText: '没有符合条件的供应商',
    toolbarConfig: { enabled: false },
    pagerConfig: { enabled: false },
  },
});

function installSnapshot(snapshot: Snapshot, current: number) {
  if (current !== session || !signedIn.value) return;
  rows.value = snapshot.providers;
  general.value = { ...defaultGeneral, ...snapshot.general };
  syncedAt.value = snapshot.syncedAt ?? '';
}

function errorText(err: unknown) {
  return err instanceof Error ? err.message : '操作未完成，请稍后重试。';
}

function notice(message: string) {
  pendingMessage.value = message;
  clearTimeout(messageTimer);
  messageTimer = setTimeout(() => { pendingMessage.value = ''; }, 5500);
}

function logout(message = '') {
  session++;
  clearTimeout(poll);
  clearTimeout(messageTimer);
  pendingMessage.value = '';
  sessionKey.value = '';
  credential.value = '';
  signedIn.value = false;
  connecting.value = false;
  loading.value = false;
  refreshAllBusy.value = false;
  testBusy.value = false;
  saveBusy.value = false;
  generalBusy.value = false;
  rows.value = [];
  requested.value = [];
  search.value = '';
  page.value = 1;
  syncedAt.value = '';
  syncError.value = '';
  detailsID.value = '';
  void detailsApi.close();
  void settingsApi.close();
  void generalApi.close();
  alertLoading.value = undefined;
  alertSaving.value = false;
  testingMail.value = false;
  resetAlertDrawer();
  void notificationApi.close();
  void emailApi.close();
  accessError.value = message;
}

function loseSession(err: unknown, current: number) {
  if (current !== session) return true;
  if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
    logout(errorText(err));
    return true;
  }
  return false;
}

async function login() {
  if (connecting.value || !credential.value.trim()) return;
  connecting.value = true;
  accessError.value = '';
  sessionKey.value = credential.value.trim();
  const current = ++session;
  try {
    const snapshot = await api.read();
    if (current !== session) return;
    signedIn.value = true;
    credential.value = '';
    installSnapshot(snapshot, current);
    await sync(false);
    planPoll();
  } catch (err) {
    if (current === session) logout(errorText(err));
  } finally {
    if (current === session) connecting.value = false;
  }
}

async function sync(showNotice = true) {
  if (!signedIn.value || loading.value) return false;
  const current = session;
  loading.value = true;
  syncError.value = '';
  try {
    installSnapshot(await api.sync(), current);
    if (showNotice && current === session) notice('已同步供应商列表');
    return current === session;
  } catch (err) {
    if (!loseSession(err, current)) syncError.value = errorText(err);
    return false;
  } finally {
    if (current === session) loading.value = false;
  }
}

async function read(current: number) {
  installSnapshot(await api.read(), current);
}

function planPoll(delay = rows.value.some(running) ? 1800 : 20_000) {
  clearTimeout(poll);
  if (!signedIn.value) return;
  const current = session;
  poll = setTimeout(async () => {
    if (current !== session) return;
    try {
      if (!loading.value && document.visibilityState === 'visible') {
        await read(current);
        if (!syncedAt.value || Date.now() - Date.parse(syncedAt.value) >= 5 * 60_000) await sync(false);
      }
    } catch (err) {
      if (!loseSession(err, current)) syncError.value = errorText(err);
    }
    if (current === session) planPoll();
  }, delay);
}

async function refreshAll() {
  if (refreshAllBusy.value) return;
  const current = session;
  refreshAllBusy.value = true;
  try {
    if (!(await sync(false))) return;
    const { queued } = await api.refresh();
    if (current !== session) return;
    notice(queued ? '已安排 ' + queued + ' 个供应商查询。' : '当前无可刷新项，已有查询可能正在运行。');
    await read(current);
    if (current === session) planPoll(1500);
  } catch (err) {
    if (!loseSession(err, current)) notice(errorText(err));
  } finally {
    if (current === session) refreshAllBusy.value = false;
  }
}

const requested = ref<string[]>([]);
function refreshing(row: Provider) {
  return running(row) || requested.value.includes(row.id);
}

async function refreshOne(row: Provider) {
  if (refreshing(row)) return;
  const current = session;
  requested.value = [...requested.value, row.id];
  try {
    await api.refreshOne(row.id);
    if (current !== session) return;
    await read(current);
    if (current === session) planPoll(1500);
  } catch (err) {
    if (!loseSession(err, current)) notice(errorText(err));
  } finally {
    requested.value = requested.value.filter((id) => id !== row.id);
  }
}

function openDetails(row: Provider) {
  detailsID.value = row.id;
  detailsApi.open();
}

function openConfig(row: Provider) {
  configRow.value = row;
  drawerError.value = '';
  testResult.value = undefined;
  settingsApi.open();
}

function configChanged() {
  formRevision++;
  testResult.value = undefined;
  drawerError.value = '';
}

async function testQuery() {
  if (testBusy.value || saveBusy.value || !configRow.value || !form.value) return;
  testBusy.value = true;
  testResult.value = undefined;
  drawerError.value = '';
  const current = session;
  const revision = formRevision;
  try {
    const config = form.value.read();
    if (!config.adapter) throw new Error('请选择需要测试的适配器。');
    const result = await api.test(configRow.value.id, config);
    if (current === session && revision === formRevision) testResult.value = result;
  } catch (err) {
    if (!loseSession(err, current) && revision === formRevision) drawerError.value = errorText(err);
  } finally {
    if (current === session) testBusy.value = false;
  }
}

async function saveConfig() {
  if (saveBusy.value || testBusy.value || !configRow.value || !form.value) return;
  const current = session;
  saveBusy.value = true;
  drawerError.value = '';
  try {
    await api.saveProvider(configRow.value.id, form.value.read());
    if (current !== session) return;
    saveBusy.value = false;
    await settingsApi.close();
    notice('供应商查询设置已保存。');
    await read(current);
    if (current === session) {
      if (!syncedAt.value) await sync(false);
      planPoll(1500);
    }
  } catch (err) {
    if (!loseSession(err, current)) {
      if (configRow.value) drawerError.value = errorText(err);
      else notice(errorText(err));
    }
  } finally {
    if (current === session) saveBusy.value = false;
  }
}

async function openAlerts(panel: AlertPanel) {
  if (alertLoading.value || alertData.value) return;
  const current = session;
  alertLoading.value = panel;
  try {
    const data = await api.readAlerts();
    if (current !== session) return;
    clearAlertFeedback();
    alertData.value = data;
    (panel === 'email' ? emailApi : notificationApi).open();
  } catch (err) {
    if (!loseSession(err, current)) notice(errorText(err));
  } finally {
    if (current === session) alertLoading.value = undefined;
  }
}

async function submitAlerts(action: AlertPanel | 'test') {
  if (alertBusy.value || !alertData.value) return;
  const current = session;
  clearAlertFeedback();
  testingMail.value = action === 'test';
  alertSaving.value = !testingMail.value;
  try {
    if (action === 'notifications') {
      if (!notifyForm.value) return;
      await api.saveNotifications(notifyForm.value.read());
    } else {
      if (!mailForm.value) return;
      const input = mailForm.value.read(action === 'test');
      if (action === 'test') {
        await api.testEmail(input);
        if (current === session) testMessage.value = 'SMTP 服务器已接受测试邮件，请检查收件邮箱。设置尚未保存。';
        return;
      }
      await api.saveEmail(input);
    }
    if (current !== session) return;
    alertSaving.value = false;
    await (action === 'email' ? emailApi : notificationApi).close();
    if (current === session) notice(action === 'email' ? '邮箱设置已保存。' : '通知设置已保存。');
  } catch (err) {
    if (!loseSession(err, current)) alertError.value = errorText(err);
  } finally {
    if (current === session) {
      testingMail.value = false;
      alertSaving.value = false;
    }
  }
}

function openGeneral() {
  generalError.value = '';
  const { mergeSameBaseUrl, ...refreshSettings } = general.value;
  mergeDraft.value = mergeSameBaseUrl;
  generalApi.open();
  void generalForm.setValues(refreshSettings, false, false);
}

async function saveGeneral() {
  if (generalBusy.value) return;
  const current = session;
  generalBusy.value = true;
  generalError.value = '';
  try {
    const check = await generalForm.validate();
    if (!check.valid) return;
    const refreshSettings = await generalForm.getValues<Omit<General, 'mergeSameBaseUrl'>>();
    const mergeChanged = mergeDraft.value !== general.value.mergeSameBaseUrl;
    await api.saveGeneral({ ...refreshSettings, mergeSameBaseUrl: mergeDraft.value });
    if (current !== session) return;
    generalBusy.value = false;
    await generalApi.close();
    notice('全局设置已保存。');
    await read(current);
    if (current === session && (mergeChanged || !syncedAt.value)) await sync(false);
  } catch (err) {
    if (!loseSession(err, current)) generalError.value = errorText(err);
  } finally {
    if (current === session) generalBusy.value = false;
  }
}

function toggleTheme() {
  updatePreferences({ theme: { mode: isDark.value ? 'light' : 'dark' } });
}

function monogram(row: Provider) {
  const parts = shortName(row).trim().split(/\s+/);
  const first = parts[0] ?? '';
  return parts.length > 1 ? (first.slice(0, 1) + (parts[1] ?? '').slice(0, 1)).toUpperCase()
    : Array.from(first).slice(0, 2).join('').toUpperCase();
}

onBeforeUnmount(() => {
  session++;
  sessionKey.value = '';
  clearTimeout(poll);
  clearTimeout(messageTimer);
});
</script>

<template>
  <div class="balance-page">
    <header class="topbar">
      <div class="topbar-inner">
        <div class="brand"><img class="brand-icon" :src="logoUrl" alt="" width="32" height="32" /><span>余额面板</span></div>
        <div class="topbar-actions">
          <button class="icon-button" type="button" :aria-label="isDark ? '切换浅色主题' : '切换深色主题'" @click="toggleTheme">
            <Sun v-if="isDark" :size="17" /><Moon v-else :size="17" />
          </button>
          <button v-if="signedIn" class="icon-button" type="button" aria-label="断开管理会话" title="断开管理会话" @click="logout()">
            <LogOut :size="17" />
          </button>
        </div>
      </div>
    </header>

    <main class="workspace">
      <div class="page-heading">
        <div>
          <h1>供应商余额</h1>
          <p>查看上游 API Key 供应商的余额，管理每个供应商的查询接口。</p>
        </div>
        <div v-if="signedIn" class="page-actions">
          <Button class="inline-button" :loading="alertLoading === 'notifications'" :disabled="!!alertLoading" @click="openAlerts('notifications')">
            <template #icon><Bell :size="16" /></template> 通知设置
          </Button>
          <Button class="inline-button" :loading="alertLoading === 'email'" :disabled="!!alertLoading" @click="openAlerts('email')">
            <template #icon><Mail :size="16" /></template> 邮箱设置
          </Button>
          <Button class="inline-button" @click="openGeneral"><template #icon><Settings2 :size="16" /></template> 全局设置</Button>
          <Button type="primary" class="inline-button" :disabled="!active || loading || refreshAllBusy" :loading="refreshAllBusy" @click="refreshAll">
            <template #icon><RefreshCw :size="15" /></template> 刷新余额
          </Button>
        </div>
      </div>

      <section v-if="!signedIn" class="access-panel" aria-labelledby="access-title">
        <div class="access-copy">
          <span class="feature-icon"><KeyRound :size="23" /></span>
          <h2 id="access-title">连接管理接口</h2>
          <p>输入当前实例的管理密钥，即可读取上游供应商并保存查询设置。刷新页面后需要重新连接。</p>
        </div>
        <form class="access-form" @submit.prevent="login">
          <label for="management-key">管理密钥</label>
          <Input.Password id="management-key" v-model:value="credential" placeholder="输入管理密钥" autocomplete="off" />
          <Alert v-if="accessError" type="error" :message="accessError" show-icon />
          <Button type="primary" html-type="submit" :loading="connecting" :disabled="!credential.trim()" class="inline-button access-button">
            连接管理接口 <ArrowRight :size="15" />
          </Button>
        </form>
        <div class="access-note"><CircleHelp :size="15" /> 仅在当前页面会话中使用管理密钥。</div>
      </section>

      <template v-else>
        <Alert v-if="syncError" :message="syncError" type="warning" show-icon class="sync-error" />
        <section class="registry" aria-labelledby="registry-title">
          <div class="registry-bar">
            <div class="registry-heading">
              <Database :size="18" />
              <h2 id="registry-title">供应商列表</h2>
              <span class="count">{{ rows.length }}</span>
            </div>
            <div class="registry-tools">
              <Input v-model:value="search" class="search" placeholder="搜索名称或 Base URL" allow-clear aria-label="搜索供应商">
                <template #prefix><Search :size="15" /></template>
              </Input>
              <Button class="inline-button sync-button" :loading="loading" :disabled="refreshAllBusy" @click="sync()">
                <template #icon><ListFilter :size="16" /></template> 同步列表
              </Button>
            </div>
          </div>

          <div v-if="!filtered.length" class="empty-panel">
            <Spin v-if="loading && !rows.length" />
            <span v-else class="feature-icon"><ClipboardList :size="22" /></span>
            <h3>{{ loading && !rows.length ? '正在同步供应商' : search ? '没有匹配的供应商' : '暂无供应商' }}</h3>
            <p>{{ search ? '试试其他名称或域名。' : syncError ? '同步失败后可重试。' : '配置上游 API Key 后，点击同步列表。' }}</p>
          </div>
          <template v-else>
            <div class="table-wide">
              <Grid :table-data="paged.rows">
                <template #supplier="{ row }">
                  <div class="provider-name">
                    <span class="monogram" aria-hidden="true">{{ monogram(row) }}</span>
                    <span><strong>{{ shortName(row) }}</strong>
                      <small>{{ adapterNames[row.config.adapter || ''] }}</small>
                    </span>
                  </div>
                </template>
                <template #base="{ row }">
                  <code class="base-url">{{ row.baseUrl || '未配置' }}</code>
                </template>
                <template #total="{ row }">
                  <div class="balance-number" :title="statusText(row)">
                    <template v-if="row.state.result?.wallets?.length">
                      <span v-for="(wallet, n) in row.state.result.wallets" :key="n" :class="{ negative: wallet.total.startsWith('-') }">
                        {{ totalAmount(wallet.total) }} <small>{{ wallet.currency }}</small>
                      </span>
                    </template>
                    <span v-else class="unknown">—</span>
                    <small v-if="row.state.status === 'error' && row.state.result" class="historical">历史余额</small>
                  </div>
                </template>
                <template #actions="{ row }">
                  <div class="row-actions">
                    <button class="icon-button row-refresh" type="button" :disabled="!row.config.enabled || refreshing(row)"
                      :title="refreshing(row) ? '正在查询' : '刷新此供应商'" :aria-label="'刷新 ' + shortName(row)" @click="refreshOne(row)">
                      <RefreshCw :size="15" :class="{ spinning: refreshing(row) }" />
                    </button>
                    <button class="text-button" type="button" @click="openDetails(row)">详情</button>
                    <button class="text-button" type="button" @click="openConfig(row)">设置</button>
                  </div>
                </template>
              </Grid>
            </div>
            <ul class="table-compact">
              <li v-for="row in paged.rows" :key="row.id">
                <div class="compact-row">
                  <div class="provider-name">
                    <span class="monogram" aria-hidden="true">{{ monogram(row) }}</span>
                    <span><strong>{{ shortName(row) }}</strong><small>{{ adapterNames[row.config.adapter || ''] }}</small></span>
                  </div>
                  <div class="balance-number">
                    <span v-for="(wallet, n) in row.state.result?.wallets || []" :key="n" :class="{ negative: wallet.total.startsWith('-') }">
                      {{ totalAmount(wallet.total) }} <small>{{ wallet.currency }}</small>
                    </span>
                    <span v-if="!row.state.result?.wallets?.length" class="unknown">—</span>
                    <small v-if="row.state.status === 'error' && row.state.result" class="historical">历史余额</small>
                  </div>
                </div>
                <div class="compact-bottom">
                  <code class="base-url">{{ row.baseUrl || '未配置' }}</code>
                  <div class="row-actions">
                    <button class="icon-button row-refresh" type="button" :disabled="!row.config.enabled || refreshing(row)"
                      :aria-label="'刷新 ' + shortName(row)" @click="refreshOne(row)">
                      <RefreshCw :size="15" :class="{ spinning: refreshing(row) }" />
                    </button>
                    <button class="text-button" type="button" @click="openDetails(row)">详情</button>
                    <button class="text-button" type="button" @click="openConfig(row)">设置</button>
                  </div>
                </div>
              </li>
            </ul>
            <nav v-if="filtered.length > providerPageSize" class="registry-pager" aria-label="供应商分页">
              <span>第 {{ paged.first }}–{{ paged.last }} 条，共 {{ filtered.length }} 条</span>
              <Pagination v-model:current="page" :total="filtered.length" :page-size="providerPageSize"
                :show-size-changer="false" size="small" show-less-items />
            </nav>
          </template>
          <div class="registry-foot">
            <span><span class="live-dot" :class="{ muted: !syncedAt }"></span> {{ syncedAt ? '列表同步于 ' + dateText(syncedAt) : '列表尚未同步' }}</span>
            <span>{{ general.mergeSameBaseUrl ? '相同 Base URL 已合并' : '相同 Base URL 分开展示' }} · {{ active }} 个已启用查询</span>
          </div>
        </section>
        <p class="page-note">总余额栏仅显示钱包金额。订阅和 Key 额度可在详情中查看。</p>
      </template>
    </main>

    <DetailsDrawer title="余额详情" :description="detail ? shortName(detail) : '供应商余额记录'" header-class="drawer-header" content-class="drawer-content">
      <div v-if="detail">
        <div class="detail-meta">
          <dl class="fields">
            <div><dt>Base URL</dt><dd class="base-url">{{ detail.baseUrl || '未配置' }}</dd></div>
            <div><dt>适配器</dt><dd>{{ adapterNames[detail.config.adapter || ''] }}</dd></div>
            <div><dt>查询状态</dt><dd>{{ statusText(detail) }}</dd></div>
            <div><dt>余额更新</dt><dd>{{ dateText(detail.state.updatedAt) }}</dd></div>
            <div><dt>最近尝试</dt><dd>{{ dateText(detail.state.checkedAt) }}</dd></div>
            <div><dt>下次刷新</dt><dd>{{ dateText(detail.state.nextAt) }}</dd></div>
          </dl>
        </div>
        <Alert v-if="detail.state.error" type="warning" :message="detail.state.error" show-icon class="drawer-message" />
        <Alert v-if="detail.notificationError" type="warning" :message="'通知发送失败 · ' + detail.notificationError" show-icon class="drawer-message" />
        <Details v-if="detail.state.result" :result="detail.state.result" />
        <div v-else class="empty-details">
          <span class="feature-icon"><WalletCards :size="21" /></span>
          <h3>暂无查询结果</h3>
          <p>{{ detail.config.enabled ? '启用后可刷新此供应商。' : '在设置中选择适配器，再启用查询。' }}</p>
        </div>
        <section class="block">
          <h3>{{ detail.groups.length > 1 ? '已合并的供应商分组' : '供应商分组' }}</h3>
          <ul class="group-list">
            <li v-for="(group, i) in detail.groups" :key="i">
              <span>{{ group.name }}</span><small>{{ group.provider }}{{ group.disabled ? ' · 已停用' : '' }}</small>
            </li>
          </ul>
        </section>
      </div>
      <p v-else class="hint">该供应商已从当前列表移除。</p>
    </DetailsDrawer>

    <SettingsDrawer title="供应商查询设置" description="配置此供应商的余额查询接口" header-class="drawer-header" content-class="drawer-content" footer-class="drawer-footer">
      <QuerySettings v-if="configRow" :key="configRow.id" ref="form" :row="configRow" :default-interval="general.intervalMinutes"
        @changed="configChanged" />
      <Alert v-if="drawerError" type="error" :message="drawerError" show-icon class="drawer-message" />
      <template v-if="testResult">
        <Alert type="success" message="测试成功，尚未保存此设置" show-icon class="drawer-message" />
        <Details :result="testResult" />
      </template>
      <template #footer>
        <Button :disabled="saveBusy || testBusy" @click="settingsApi.close()">取消</Button>
        <Button :loading="testBusy" :disabled="saveBusy" @click="testQuery">测试接口</Button>
        <Button type="primary" :loading="saveBusy" :disabled="testBusy" @click="saveConfig">保存设置</Button>
      </template>
    </SettingsDrawer>

    <NotificationDrawer title="通知设置" description="检测到余额或剩余额度达到阈值时立即通知"
      header-class="drawer-header" content-class="drawer-content" footer-class="drawer-footer">
      <NotificationSettings v-if="alertData" ref="notifyForm" :saved="alertData" :disabled="alertBusy" @changed="clearAlertFeedback" />
      <Alert v-if="alertError" type="error" :message="alertError" show-icon class="drawer-message" />
      <template #footer>
        <Button :disabled="alertBusy" @click="notificationApi.close()">取消</Button>
        <Button type="primary" :loading="alertSaving" @click="submitAlerts('notifications')">保存设置</Button>
      </template>
    </NotificationDrawer>

    <EmailDrawer title="邮箱设置" description="配置用于余额提醒的 SMTP 发件账号和收件邮箱"
      header-class="drawer-header" content-class="drawer-content" footer-class="drawer-footer">
      <EmailSettings v-if="alertData" ref="mailForm" :saved="alertData" :disabled="alertBusy" @changed="clearAlertFeedback" />
      <Alert v-if="alertError" type="error" :message="alertError" show-icon class="drawer-message" />
      <Alert v-if="testMessage" type="success" :message="testMessage" show-icon class="drawer-message" />
      <template #footer>
        <Button :disabled="alertBusy" @click="emailApi.close()">取消</Button>
        <Button :disabled="alertSaving" :loading="testingMail" @click="submitAlerts('test')">发送测试邮件</Button>
        <Button type="primary" :loading="alertSaving" :disabled="testingMail" @click="submitAlerts('email')">保存设置</Button>
      </template>
    </EmailDrawer>

    <GeneralDrawer title="全局设置" description="配置定时查询和供应商合并方式" header-class="drawer-header" content-class="drawer-content" footer-class="drawer-footer">
      <GeneralForm />
      <div class="row-title mb-4">
        <div><strong>合并相同 Base URL</strong><p>关闭后各分组独立查询。首次拆分的分组需要单独配置，重新开启可恢复原合并设置。</p></div>
        <Switch v-model:checked="mergeDraft" :disabled="generalBusy" aria-label="合并相同 Base URL"
          checked-children="开启" un-checked-children="关闭" />
      </div>
      <Alert type="info" message="旧版配置首次通过管理接口保存时会迁移为 v8 格式。请先备份。" show-icon />
      <Alert v-if="generalError" type="error" :message="generalError" show-icon class="drawer-message" />
      <template #footer>
        <Button :disabled="generalBusy" @click="generalApi.close()">取消</Button>
        <Button type="primary" :loading="generalBusy" @click="saveGeneral">保存设置</Button>
      </template>
    </GeneralDrawer>

    <Transition>
      <p v-if="pendingMessage" class="notice" role="status">{{ pendingMessage }}</p>
    </Transition>
  </div>
</template>
