import type {
  AlertSettings, BalanceResult, EmailInput, General, NotificationSettings, ProviderConfig, Snapshot,
} from './model';

const plugin = '/v0/management/plugins/cpa-provider-balance/';
const config = '/v8/management/config/plugins/configs/cpa-provider-balance/balance/';

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

export function createAPI(getKey: () => string) {
  async function request<T>(url: string, method = 'GET', data?: unknown): Promise<T> {
    const headers = new Headers({ 'X-Management-Key': getKey(), Accept: 'application/json' });
    if (data !== undefined) headers.set('Content-Type', 'application/json');
    let response: Response;
    try {
      response = await fetch(url, {
        method, headers, body: data === undefined ? undefined : JSON.stringify(data),
        cache: 'no-store', credentials: 'same-origin', redirect: 'error',
        signal: AbortSignal.timeout(25_000),
      });
    } catch {
      throw new ApiError('无法连接管理接口，请检查当前部署与网络。', 0);
    }
    const payload = await response.json().catch(() => null);
    if (!response.ok || !payload) {
      const fallback = response.status === 401 || response.status === 403
        ? '当前管理密钥无效或该地址没有管理权限。'
        : response.status === 404
          ? '管理路由不可用。请确认余额功能已启用，且管理接口支持 v8。'
          : '请求失败（HTTP ' + response.status + '）。';
      throw new ApiError(typeof payload?.message === 'string' && url.startsWith(plugin) ? payload.message : fallback, response.status);
    }
    return payload as T;
  }

  return {
    read: () => request<Snapshot>(plugin + 'providers'),
    sync: () => request<Snapshot>(plugin + 'sync', 'POST'),
    refresh: () => request<{ queued: number }>(plugin + 'refresh', 'POST'),
    refreshOne: (id: string) => request<{ queued: number }>(plugin + 'refresh-one', 'POST', { id }),
    test: (id: string, settings: ProviderConfig) => request<BalanceResult>(plugin + 'test', 'POST', { id, config: settings }),
    async saveProvider(id: string, settings: ProviderConfig) {
      const validated = await request<ProviderConfig>(plugin + 'provider', 'POST', { id, config: settings });
      return request(config + 'providers/' + encodeURIComponent(id), 'PUT', validated);
    },
    readAlerts: () => request<AlertSettings>(plugin + 'alert-settings'),
    async saveNotifications(settings: NotificationSettings) {
      const validated = await request<NotificationSettings>(plugin + 'notifications', 'POST', settings);
      return request(config + 'notifications', 'PUT', validated);
    },
    async saveEmail(settings: EmailInput) {
      await request(plugin + 'email', 'POST', settings);
      // 省略密码时 PATCH 保留原值，清除密码时提交显式空串。
      return request(config + 'email', 'PATCH', settings);
    },
    testEmail: (settings: EmailInput) => request(plugin + 'test-email', 'POST', settings),
    async saveGeneral(settings: General) {
      const validated = await request<General>(plugin + 'settings', 'POST', settings);
      return request(config + 'general', 'PUT', validated);
    },
  };
}
