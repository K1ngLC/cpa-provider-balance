export type Adapter = '' | 'sub2api' | 'deepseek' | 'custom';

export interface General {
  intervalMinutes: number;
  timeoutSeconds: number;
  concurrency: number;
}

export interface CustomConfig {
  method: 'GET' | 'POST';
  auth: 'bearer' | 'api-key' | 'header' | 'none';
  authHeader?: string;
  headers?: Record<string, string>;
  body?: string;
  resultKind: 'wallet' | 'quota';
  remainingPath?: string;
  limitPath?: string;
  usedPath?: string;
  currencyPath?: string;
  currency?: string;
  multiplier?: string;
  lowThreshold?: string;
}

export interface ProviderConfig {
  alias?: string;
  enabled: boolean;
  adapter?: Adapter;
  keyRef?: string;
  keyEnv?: string;
  endpoint?: string;
  intervalMinutes?: number;
  custom?: CustomConfig;
}

export interface Wallet {
  currency: string;
  total: string;
  granted?: string;
  toppedUp?: string;
}

export interface Allowance {
  id: string;
  currency?: string;
  limit?: string;
  used?: string;
  remaining?: string;
  resetsAt?: string;
}

export interface BalanceResult {
  kind: string;
  wallets?: Wallet[];
  quota?: Allowance;
  windows?: Allowance[];
  rates?: Allowance[];
  available?: boolean;
  plan?: string;
  status?: string;
  expiresAt?: string;
  unlimited?: boolean;
  subscriptionRemaining?: string;
  low?: boolean;
}

export type QueryStatus =
  | 'unconfigured'
  | 'disabled'
  | 'pending'
  | 'queued'
  | 'refreshing'
  | 'ok'
  | 'error';

export interface Provider {
  id: string;
  name: string;
  baseUrl: string;
  groups: { provider: string; name: string; disabled?: boolean }[];
  keys: { ref: string; label: string; disabled?: boolean }[];
  config: ProviderConfig;
  state: {
    status: QueryStatus;
    result?: BalanceResult;
    updatedAt?: string;
    checkedAt?: string;
    nextAt?: string;
    error?: string;
  };
}

export interface Snapshot {
  providers: Provider[];
  general: General;
  syncedAt?: string;
}

export const adapterNames: Record<Adapter, string> = {
  '': '未配置',
  sub2api: 'Sub2API',
  deepseek: 'DeepSeek',
  custom: '自定义',
};

export const statusNames: Record<QueryStatus, string> = {
  unconfigured: '未配置查询',
  disabled: '查询已停用',
  pending: '等待首次查询',
  queued: '排队中',
  refreshing: '查询中',
  ok: '查询成功',
  error: '查询失败',
};

export const defaultGeneral: General = { intervalMinutes: 30, timeoutSeconds: 10, concurrency: 3 };

export function emptyCustom(): CustomConfig {
  return { method: 'GET', auth: 'bearer', resultKind: 'wallet', currency: 'USD' };
}

export function shortName(row: Provider) {
  return row.config.alias || row.name;
}

export function running(row: Provider) {
  return ['queued', 'refreshing'].includes(row.state.status);
}

export function statusText(row: Provider) {
  if (row.state.status === 'error' && row.state.result) return '上次查询失败，显示历史余额';
  if (row.state.status === 'ok' && row.state.result?.available === false) return '接口报告不可用';
  if (row.state.status === 'ok' && row.state.result?.low) return '已达到低余额阈值';
  return statusNames[row.state.status] ?? '未知状态';
}

export function amount(value?: string) {
  if (value == null || value === '') return '—';
  const [whole, fraction] = value.split('.');
  if (!whole) return value;
  const digits = whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  return fraction ? digits + '.' + fraction : digits;
}

export function totalAmount(value?: string) {
  if (value == null || value === '') return '—';
  const [whole, fraction = ''] = value.split('.');
  return amount(whole + '.' + fraction.slice(0, 2).padEnd(2, '0'));
}

const dates = new Intl.DateTimeFormat('zh-CN', {
  dateStyle: 'medium',
  timeStyle: 'short',
  hourCycle: 'h23',
});

export function dateText(value?: string) {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isFinite(date.valueOf()) ? dates.format(date) : value;
}

export function searchProviders(rows: Provider[], text: string) {
  const query = text.trim().toLowerCase();
  return query ? rows.filter((row) => [row.name, row.config.alias, row.baseUrl,
    ...row.groups.map((group) => group.name),
  ].some((v) => v?.toLowerCase().includes(query))) : rows;
}

export const providerPageSize = 10;

export function paginateProviders(rows: Provider[], requested: number) {
  const lastPage = Math.max(1, Math.ceil(rows.length / providerPageSize));
  const page = Math.min(Math.max(1, requested), lastPage);
  const start = (page - 1) * providerPageSize;
  const end = Math.min(start + providerPageSize, rows.length);
  return { page, first: end ? start + 1 : 0, last: end, rows: rows.slice(start, end) };
}

export function sub2URL(base: string) {
  const trimmed = base.replace(/\/+$/, '');
  return trimmed ? trimmed + (trimmed.endsWith('/v1') ? '/usage' : '/v1/usage') : '';
}

export function parseHeaderLines(text: string) {
  const entries: [string, string][] = [];
  const names = new Set<string>();
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const i = line.indexOf(':');
    const name = i < 0 ? '' : line.slice(0, i).trim();
    const folded = name.toLowerCase();
    if (!name || names.has(folded)) throw new Error('静态请求头每行填写一组，名称不能重复。');
    names.add(folded);
    entries.push([name, line.slice(i + 1).trim()]);
  }
  return Object.fromEntries(entries);
}
