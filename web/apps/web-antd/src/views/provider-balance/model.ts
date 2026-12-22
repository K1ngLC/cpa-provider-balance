export type Adapter = '' | 'sub2api' | 'deepseek' | 'newapi' | 'custom';

export interface NotificationSettings {
  method: 'off' | 'email';
  currency: string;
  threshold: string;
  maxPerEpisode: number;
  subject: string;
  body: string;
}

export interface EmailSettings {
  server: string;
  port: number;
  security: 'tls' | 'starttls';
  username: string;
  sender: string;
  recipient: string;
}

export interface AlertSettings {
  notifications: NotificationSettings;
  email: EmailSettings;
  passwordConfigured: boolean;
}

export type EmailInput = EmailSettings & { password?: string };

export const templateFields = [
  { token: '[name]', label: '供应商名称' },
  { token: '[url]', label: '供应商 URL' },
  { token: '[amount]', label: '当前金额' },
];

export function renderPreview(template: string, currency: string) {
  const sample: Record<string, string> = {
    '[name]': '示例供应商', '[url]': 'https://api.example.com', '[amount]': '2.50 ' + currency,
  };
  return template.replace(/\[(?:name|url|amount)\]/g, (key) => sample[key]!);
}

export function readNotifications(input: NotificationSettings): NotificationSettings {
  const currency = input.currency.trim().toUpperCase();
  const threshold = input.threshold.trim();
  const subject = input.subject.trim();
  if (!/^[A-Z][A-Z0-9_-]{1,11}$/.test(currency)) throw new Error('请填写有效币种，例如 USD 或 CNY。');
  if (!/^\d+(\.\d+)?$/.test(threshold) || threshold.length > 72) throw new Error('请输入非负的金额阈值。');
  if (!Number.isInteger(input.maxPerEpisode) || input.maxPerEpisode < 1 || input.maxPerEpisode > 20) {
    throw new Error('通知次数须为 1 至 20 之间的整数。');
  }
  if (!subject || subject.length > 160 || /[\r\n]/.test(subject)) throw new Error('请填写有效的邮件主题。');
  if (!input.body.trim() || input.body.length > 4000) throw new Error('请填写通知内容，最多 4000 个字符。');
  for (const token of (subject + '\n' + input.body).match(/\[[a-zA-Z_][a-zA-Z0-9_]*\]/g) ?? []) {
    if (!templateFields.some(field => field.token === token)) throw new Error('未知变量 ' + token + '，请使用下方的变量按钮。');
  }
  return { ...input, currency, threshold, subject };
}

export function readEmail(input: EmailSettings, saved: AlertSettings, password: string, clear: boolean): EmailInput {
  const settings: EmailInput = {
    ...input, server: input.server.trim(), username: input.username.trim(),
    sender: input.sender.trim(), recipient: input.recipient.trim(),
  };
  if (!settings.server || /[/?#@\s]/.test(settings.server)) throw new Error('请填写 SMTP 主机名或 IP，不含协议和端口。');
  if (!Number.isInteger(settings.port) || settings.port < 1 || settings.port > 65535) throw new Error('SMTP 端口须在 1 至 65535 之间。');
  if (!settings.username) throw new Error('请填写邮箱账号。');
  const address = /^[^\s@<>]+@[^\s@<>]+$/;
  if (!address.test(settings.sender || settings.username)) throw new Error('账号不是邮箱地址时，请填写发件邮箱。');
  if (!address.test(settings.recipient)) throw new Error('请填写有效的收件邮箱。');
  if (clear) {
    if (saved.notifications.method === 'email') throw new Error('清除密码前请先关闭邮箱通知。');
    settings.password = '';
  } else if (password) {
    settings.password = password;
  } else if (!saved.passwordConfigured) {
    throw new Error('请填写邮箱密码或 SMTP 授权码。');
  } else if (settings.server !== saved.email.server || settings.port !== saved.email.port ||
    settings.security !== saved.email.security || settings.username !== saved.email.username) {
    throw new Error('更换 SMTP 服务器、端口、加密方式或账号后，请重新填写密码。');
  }
  return settings;
}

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
  newApiUserId?: string;
  custom?: CustomConfig;
}

export type ProviderInput = ProviderConfig & { newApiToken?: string };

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
  usage?: { currency: string; used: string; requestCount: string };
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
  newApiTokenConfigured?: boolean;
  notificationError?: string;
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
  newapi: 'NewAPI',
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

export function newAPISiteURL(base: string) {
  return base.replace(/\/+$/, '').replace(/\/v1$/i, '');
}

export function readNewAPI(
  config: ProviderConfig, row: Provider, userID: string, site: string, token: string, clear: boolean,
): ProviderInput {
  const newApiUserId = userID.trim();
  if (!/^[1-9]\d{0,18}$/.test(newApiUserId) || BigInt(newApiUserId) > 9223372036854775807n) {
    throw new Error('请输入有效的正整数 NewAPI 用户 ID。');
  }
  const endpoint = site.trim();
  const settings: ProviderInput = {
    adapter: 'newapi', alias: config.alias ?? '', enabled: config.enabled,
    intervalMinutes: config.intervalMinutes ?? 0, endpoint, newApiUserId,
  };
  if (clear) {
    if (settings.enabled) throw new Error('清除安全令牌前请先停用查询。');
    settings.newApiToken = '';
  } else if (token) {
    if (!/^[!-~]{1,4096}$/.test(token)) throw new Error('请只填写安全令牌，不要包含空格或 Bearer 前缀。');
    settings.newApiToken = token;
  } else if (row.config.adapter !== 'newapi' || !row.newApiTokenConfigured) {
    throw new Error('请填写 NewAPI 安全令牌。');
  } else if (row.config.newApiUserId !== newApiUserId ||
    newAPISiteURL(row.config.endpoint || row.baseUrl) !== newAPISiteURL(endpoint || row.baseUrl)) {
    throw new Error('更换 NewAPI 用户 ID 或站点地址后，请重新填写安全令牌。');
  }
  return settings;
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
