<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { Alert, Checkbox, Input, InputNumber, Select, Switch } from 'ant-design-vue';

import type { Adapter, CustomConfig, Provider, ProviderInput } from './model';
import { adapterNames, emptyCustom, newAPISiteURL, parseHeaderLines, readNewAPI, sub2URL } from './model';

const props = defineProps<{ row: Provider; defaultInterval: number }>();
const emit = defineEmits<{ changed: [] }>();
const initial = props.row.config;
const alias = ref(initial.alias ?? '');
const enabled = ref(initial.enabled);
const adapter = ref<Adapter>(initial.adapter ?? '');
const interval = ref(initial.intervalMinutes ?? 0);
const endpoint = ref(initial.endpoint ?? '');
const newApiUserId = ref(initial.newApiUserId ?? '');
const newApiToken = ref('');
const clearToken = ref(false);
const keySource = ref(initial.keyEnv ? 'env' : 'cpa');
const keyRef = ref(initial.keyRef || '');
const keyEnv = ref(initial.keyEnv || '');
const custom = ref<CustomConfig>({ ...emptyCustom(), ...initial.custom });
const headers = ref(Object.entries(initial.custom?.headers ?? {})
  .map(([k, v]) => k + ': ' + v).join('\n'));
const requiresKey = computed(() => adapter.value !== 'newapi' &&
  (adapter.value !== 'custom' || custom.value.auth !== 'none'));
const adapters = Object.entries(adapterNames).map(([value, label]) => ({ value, label }));
const keys = computed(() => [
  { value: '', label: '首个可用 Key' },
  ...props.row.keys.map(({ ref: value, label, disabled }) => ({
    value, label: label + (disabled ? '（已停用）' : ''), disabled,
  })),
]);
const sources = [
  { value: 'cpa', label: '供应商分组中的 Key' },
  { value: 'env', label: '独立环境变量' },
];
const authOptions = [
  { value: 'bearer', label: 'Bearer Token' }, { value: 'api-key', label: 'X-API-Key' },
  { value: 'header', label: '自定义请求头' }, { value: 'none', label: '无需鉴权' },
];
const kinds = [
  { value: 'wallet', label: '钱包余额' }, { value: 'quota', label: 'Key 限额' },
];
const methods = ['GET', 'POST'].map(value => ({ label: value, value }));
watch(adapter, (value) => {
  endpoint.value = value === initial.adapter ? initial.endpoint ?? '' : '';
  newApiToken.value = '';
  clearToken.value = false;
  if (!value) enabled.value = false;
});
watch(clearToken, value => { if (value) newApiToken.value = ''; });
watch(enabled, value => { if (value) clearToken.value = false; });
watch([alias, enabled, adapter, interval, endpoint, newApiUserId, newApiToken, clearToken, keySource, keyRef, keyEnv, custom, headers],
  () => emit('changed'), { deep: true });

function read(): ProviderInput {
  const cfg: ProviderInput = { alias: alias.value.trim(), enabled: enabled.value, adapter: adapter.value };
  if (!adapter.value) return { ...cfg, enabled: false };
  if (!Number.isInteger(interval.value) || interval.value < 0 || interval.value > 1440) {
    throw new Error('请输入 0 至 1440 的整数作为刷新间隔。');
  }
  cfg.intervalMinutes = interval.value;
  if (adapter.value === 'newapi') {
    return readNewAPI(cfg, props.row, newApiUserId.value, endpoint.value, newApiToken.value, clearToken.value);
  }
  if (requiresKey.value) {
    if (keySource.value === 'env') {
      if (!keyEnv.value.trim()) throw new Error('请填写环境变量名。');
      cfg.keyEnv = keyEnv.value.trim();
    } else if (keyRef.value) cfg.keyRef = keyRef.value;
  }
  if (adapter.value !== 'deepseek') cfg.endpoint = endpoint.value.trim();
  if (adapter.value === 'custom') {
    const c = custom.value;
    cfg.custom = {
      ...c,
      currency: c.currency?.trim().toUpperCase(),
      authHeader: c.auth === 'header' ? c.authHeader?.trim() : undefined,
      headers: parseHeaderLines(headers.value),
      body: c.method === 'POST' ? c.body?.trim() : undefined,
    };
  }
  return cfg;
}

defineExpose({ read });
</script>

<template>
  <section class="query-form">
    <div class="row-title">
      <div><strong>{{ row.name }}</strong><p>{{ row.baseUrl || '未配置有效 Base URL' }}</p></div>
      <Switch v-model:checked="enabled" :disabled="!adapter" aria-label="启用定时查询" checked-children="启用" un-checked-children="停用" />
    </div>
    <label class="field"><span>显示名称</span>
      <Input v-model:value="alias" :placeholder="row.name" :maxlength="72" allow-clear />
    </label>
    <label class="field"><span>查询适配器</span>
      <Select v-model:value="adapter" :options="adapters" aria-label="手动选择查询适配器" />
    </label>
    <p v-if="!adapter" class="hint">手动选择适配器后才能查询。保存为“未配置”会停止该供应商的定时查询。</p>
    <template v-else>
      <template v-if="adapter === 'newapi'">
        <label class="field"><span>站点地址</span>
          <Input v-model:value="endpoint" :placeholder="newAPISiteURL(row.baseUrl)" allow-clear />
          <small>留空时自动去掉 Base URL 末尾的 /v1。手动填写时请使用同源的站点地址。</small>
        </label>
        <label class="field"><span>用户 ID</span>
          <Input v-model:value="newApiUserId" inputmode="numeric" :maxlength="19" placeholder="令牌所属账户的数字 ID" autocomplete="off" />
        </label>
        <div class="field">
          <label for="newapi-token">安全令牌</label>
          <Input.Password id="newapi-token" v-model:value="newApiToken" :disabled="clearToken" autocomplete="new-password"
            :placeholder="row.newApiTokenConfigured ? '已设置，留空保留原令牌' : '填写系统访问令牌'" />
          <small>在 NewAPI「个人设置 → 安全设置」生成系统访问令牌。更换站点地址或用户 ID 后请重新填写。</small>
          <Checkbox v-if="row.newApiTokenConfigured" v-model:checked="clearToken" :disabled="enabled">
            保存时清除安全令牌{{ enabled ? '（请先停用查询）' : '' }}
          </Checkbox>
        </div>
      </template>
      <label v-else-if="adapter !== 'deepseek'" class="field"><span>查询 URL</span>
        <Input v-model:value="endpoint" :placeholder="adapter === 'sub2api' ? sub2URL(row.baseUrl) : 'https://api.example.com/account/balance'" allow-clear />
        <small>{{ adapter === 'sub2api' ? '留空时使用上方默认地址。' : '' }}仅允许与 Base URL 同源的地址，不能含查询参数。</small>
      </label>
      <div v-else class="fixed-address">
        <small>官方查询接口</small><code>GET https://api.deepseek.com/user/balance</code>
      </div>
      <div v-if="adapter === 'custom'" class="two-up">
        <label class="field"><span>请求方式</span>
          <Select v-model:value="custom.method" :options="methods" aria-label="请求方式" />
        </label>
        <label class="field"><span>鉴权方式</span>
          <Select v-model:value="custom.auth" :options="authOptions" aria-label="鉴权方式" />
        </label>
      </div>
      <label v-if="adapter === 'custom' && custom.auth === 'header'" class="field">
        <span>鉴权头名称</span><Input v-model:value="custom.authHeader" placeholder="X-Token" />
      </label>
      <template v-if="requiresKey">
        <label class="field"><span>凭证来源</span>
          <Select v-model:value="keySource" :options="sources" aria-label="凭证来源" />
        </label>
        <label v-if="keySource === 'env'" class="field"><span>服务器环境变量名</span>
          <Input v-model:value="keyEnv" placeholder="CPA_BALANCE_KEY_EXAMPLE" autocomplete="off" />
          <small>只填写变量名。密钥值由服务进程的环境提供。</small>
        </label>
        <label v-else class="field"><span>查询 Key</span>
          <Select v-model:value="keyRef" :options="keys" aria-label="查询 Key" />
          <small v-if="keys.length === 1">此分组未配置 Key，可选独立环境变量或无鉴权查询。</small>
          <small v-else-if="row.groups.length > 1">合并的分组使用一个 Key 查询。</small>
        </label>
      </template>
      <label class="field"><span>刷新间隔（分钟）</span>
        <InputNumber v-model:value="interval" :min="0" :max="1440" :precision="0" />
        <small>填 0 使用全局设置，当前为 {{ defaultInterval }} 分钟。</small>
      </label>
      <template v-if="adapter === 'custom'">
        <hr>
        <h3>请求内容</h3>
        <label class="field"><span>静态请求头（选填）</span>
          <Input.TextArea v-model:value="headers" :rows="2" placeholder="X-Region: default" />
          <small>每行一个请求头。请勿在请求头或请求体中粘贴密钥。</small>
        </label>
        <label v-if="custom.method === 'POST'" class="field"><span>JSON 请求体（选填）</span>
          <Input.TextArea v-model:value="custom.body" :rows="3" placeholder="{}" />
        </label>
        <h3>响应解析</h3>
        <p class="hint">用点号访问嵌套字段和数组下标，如 data.accounts.0.balance。留空余额字段时，使用总额度减去已用额度。</p>
        <label class="field"><span>金额类型</span>
          <Select v-model:value="custom.resultKind" :options="kinds" aria-label="金额类型" />
        </label>
        <label class="field"><span>余额或剩余额度字段</span>
          <Input v-model:value="custom.remainingPath" placeholder="data.balance" />
        </label>
        <div class="two-up">
          <label class="field"><span>总额度字段</span><Input v-model:value="custom.limitPath" placeholder="data.limit" /></label>
          <label class="field"><span>已用额度字段</span><Input v-model:value="custom.usedPath" placeholder="data.used" /></label>
          <label class="field"><span>币种字段</span><Input v-model:value="custom.currencyPath" placeholder="data.currency" /></label>
          <label class="field"><span>默认币种</span><Input v-model:value="custom.currency" placeholder="USD" /></label>
          <label class="field"><span>金额换算系数</span><Input v-model:value="custom.multiplier" placeholder="1" /></label>
          <label class="field"><span>低余额阈值</span><Input v-model:value="custom.lowThreshold" placeholder="可选" /></label>
        </div>
      </template>
    </template>
    <Alert type="info" show-icon message="旧版配置首次通过管理接口保存时会迁移为 v8 格式。请先备份。" />
  </section>
</template>
