import assert from 'node:assert/strict';
import { test } from 'node:test';

import {
  amount, paginateProviders, parseHeaderLines, providerPageSize, readEmail, readNotifications,
  renderPreview, searchProviders, statusText, sub2URL, totalAmount,
} from './model.ts';
import type { AlertSettings, Provider } from './model.ts';

const row: Provider = {
  id: 'example',
  name: '测试供应商',
  baseUrl: 'https://example.invalid/v1',
  groups: [{ provider: 'openai', name: '项目分组' }],
  keys: [],
  config: { enabled: true, alias: '线上' },
  state: { status: 'error', result: { kind: 'wallet', wallets: [{ currency: 'USD', total: '0' }] } },
};

test('区分零值、负数和未返回的金额，保留精度', () => {
  assert.equal(amount(), '—');
  assert.equal(amount('0.00'), '0.00');
  assert.equal(amount('-1000.00000001'), '-1,000.00000001');
  assert.equal(amount('9007199254740993'), '9,007,199,254,740,993');
});

test('列表总余额截断至两位小数，不影响详情金额', () => {
  assert.equal(totalAmount(), '—');
  assert.equal(totalAmount('0'), '0.00');
  assert.equal(totalAmount('25.3'), '25.30');
  assert.equal(totalAmount('0.26855908'), '0.26');
  assert.equal(totalAmount('-1000.9999'), '-1,000.99');
  assert.equal(totalAmount('9007199254740993.129'), '9,007,199,254,740,993.12');
  assert.equal(amount('0.26855908'), '0.26855908');
});

test('搜索包含原始分组和手动名称，保留缓存状态说明', () => {
  for (const text of ['  线上 ', '项目分组', 'example.INVALID']) {
    assert.deepEqual(searchProviders([row], text), [row]);
  }
  assert.deepEqual(searchProviders([row], 'no-match'), []);
  assert.match(statusText(row), /历史余额/);
});

test('分页每页十条，最后一页不足十条时保留余项', () => {
  const rows = Array.from({ length: 21 }, (_, i) => ({ ...row, id: String(i + 1) }));
  assert.equal(providerPageSize, 10);
  assert.deepEqual(paginateProviders(rows, 1), { page: 1, first: 1, last: 10, rows: rows.slice(0, 10) });
  assert.deepEqual(paginateProviders(rows, 2), { page: 2, first: 11, last: 20, rows: rows.slice(10, 20) });
  assert.deepEqual(paginateProviders(rows, 3), { page: 3, first: 21, last: 21, rows: rows.slice(20) });
  assert.equal(paginateProviders(rows.slice(0, 10), 2).page, 1);
  assert.equal(paginateProviders(rows.slice(0, 11), 3).page, 2);
  assert.deepEqual(paginateProviders([], 3), { page: 1, first: 0, last: 0, rows: [] });
});

test('Sub2API 地址拼接与静态请求头', () => {
  assert.equal(sub2URL('https://example.invalid/v1/'), 'https://example.invalid/v1/usage');
  assert.equal(sub2URL('https://example.invalid'), 'https://example.invalid/v1/usage');
  assert.equal(sub2URL(''), '');
  assert.deepEqual(parseHeaderLines('X-Region: us-east\nContent-Language: zh-CN'), {
    'X-Region': 'us-east', 'Content-Language': 'zh-CN',
  });
  assert.throws(() => parseHeaderLines('X-Region: cn\nx-region: us'));
  assert.throws(() => parseHeaderLines('Invalid'));
});

const alerts: AlertSettings = {
  notifications: {
    method: 'off', currency: 'USD', threshold: '10', maxPerEpisode: 1,
    subject: '[name]', body: '[url] [amount]',
  },
  email: {
    server: 'smtp.example.invalid', port: 587, security: 'starttls',
    username: 'sender@example.invalid', sender: '', recipient: 'receiver@example.invalid',
  },
  passwordConfigured: true,
};

test('通知阈值保留精度，限制次数并预览模板变量', () => {
  const input = { ...alerts.notifications, currency: ' usd ', threshold: '0.00000000000000001' };
  assert.deepEqual(readNotifications(input), { ...input, currency: 'USD' });
  assert.equal(readNotifications({ ...input, threshold: '0' }).threshold, '0');
  assert.equal(renderPreview('[name] [url] [amount]', 'CNY'), '示例供应商 https://api.example.com 2.50 CNY');
  for (const threshold of ['-1', '1e2', '', '0.']) {
    assert.throws(() => readNotifications({ ...input, threshold }), /非负/);
  }
  for (const maxPerEpisode of [0, 1.5, 21]) {
    assert.throws(() => readNotifications({ ...input, maxPerEpisode }), /1 至 20/);
  }
  assert.throws(() => readNotifications({ ...input, body: '[unknown]' }), /未知变量/);
});

test('邮箱密码留空时保留，显式清除和更换账号时单独校验', () => {
  const draft = { ...alerts.email };
  assert.equal('password' in readEmail(draft, alerts, '', false), false);
  assert.equal(readEmail(draft, alerts, 'test-value', false).password, 'test-value');
  assert.equal(readEmail(draft, alerts, '', true).password, '');
  const enabled = { ...alerts, notifications: { ...alerts.notifications, method: 'email' as const } };
  assert.throws(() => readEmail(draft, enabled, '', true), /先关闭邮箱通知/);
  assert.throws(() => readEmail(draft, { ...alerts, passwordConfigured: false }, '', false), /授权码/);
  assert.throws(() => readEmail({ ...draft, port: 0 }, alerts, '', false), /端口/);
  assert.throws(() => readEmail({ ...draft, recipient: 'invalid' }, alerts, '', false), /收件邮箱/);
  for (const change of [{ server: 'other.invalid' }, { port: 465 }, { security: 'tls' as const }, { username: 'other@example.invalid' }]) {
    assert.throws(() => readEmail({ ...draft, ...change }, alerts, '', false), /重新填写密码/);
  }
});
