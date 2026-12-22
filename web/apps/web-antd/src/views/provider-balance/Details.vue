<script setup lang="ts">
import { computed } from 'vue';
import { Alert } from 'ant-design-vue';

import type { Allowance, BalanceResult } from './model';
import { amount, dateText } from './model';

const props = defineProps<{ result: BalanceResult }>();
const windows = computed(() => [
  ...(props.result.quota ? [props.result.quota] : []),
  ...(props.result.windows ?? []), ...(props.result.rates ?? []),
]);
const labels: Record<string, string> = {
  daily: '每日额度', weekly: '每周额度', monthly: '每月额度', quota: 'Key 限额',
};

function windowLabel(window: Allowance) {
  return labels[window.id] ?? (window.id.startsWith('rate-')
    ? '周期限制 ' + window.id.slice(5)
    : window.id);
}

function progress(window: Allowance) {
  if (window.used == null || window.limit == null || Number(window.limit) <= 0) return;
  return Math.max(0, Math.min(100, Number(window.used) / Number(window.limit) * 100));
}
</script>

<template>
  <section class="result-info">
    <Alert v-if="result.low" type="warning" message="已达到设定的低余额阈值" show-icon />
    <div v-if="result.wallets?.length" class="block">
      <h3>钱包余额</h3>
      <div v-for="(wallet, index) in result.wallets" :key="index" class="wallet">
        <div class="total">
          {{ amount(wallet.total) }} <small>{{ wallet.currency }}</small>
        </div>
        <dl v-if="wallet.toppedUp !== undefined || wallet.granted !== undefined" class="fields">
          <div><dt>充值余额</dt><dd>{{ amount(wallet.toppedUp) }}</dd></div>
          <div><dt>赠送余额</dt><dd>{{ amount(wallet.granted) }}</dd></div>
        </dl>
      </div>
    </div>
    <div v-if="result.usage" class="block">
      <h3>账户用量</h3>
      <dl class="fields">
        <div><dt>累计用量</dt><dd>{{ amount(result.usage.used) }} {{ result.usage.currency }}</dd></div>
        <div><dt>累计请求次数</dt><dd>{{ amount(result.usage.requestCount) }}</dd></div>
      </dl>
    </div>
    <div v-if="result.kind === 'subscription' || result.plan || result.expiresAt" class="block">
      <h3>{{ result.kind === 'subscription' ? '订阅信息' : '套餐信息' }}</h3>
      <dl class="fields">
        <div v-if="result.plan"><dt>套餐名称</dt><dd>{{ result.plan }}</dd></div>
        <div v-if="result.kind === 'subscription'">
          <dt>当前可用额度</dt>
          <dd v-if="result.unlimited">无限制</dd>
          <dd v-else-if="result.subscriptionRemaining !== undefined">
            {{ amount(result.subscriptionRemaining) }} USD
          </dd>
          <dd v-else>—</dd>
        </div>
        <div v-if="result.expiresAt"><dt>到期时间</dt><dd>{{ dateText(result.expiresAt) }}</dd></div>
      </dl>
    </div>
    <div v-if="windows.length" class="block">
      <h3>额度与用量</h3>
      <article v-for="(window, n) in windows" :key="n" class="allowance">
        <h4>{{ windowLabel(window) }} <small>{{ window.currency }}</small></h4>
        <div v-if="progress(window) !== undefined" class="meter" aria-hidden="true">
          <div :style="{ width: progress(window) + '%' }"></div>
        </div>
        <dl class="figures">
          <div><dt>额度上限</dt><dd>{{ amount(window.limit) }}</dd></div>
          <div><dt>已使用</dt><dd>{{ amount(window.used) }}</dd></div>
          <div><dt>剩余</dt><dd>{{ amount(window.remaining) }}</dd></div>
        </dl>
        <small v-if="window.resetsAt">重置于 {{ dateText(window.resetsAt) }}</small>
      </article>
    </div>
    <p v-if="!result.wallets?.length && !windows.length && result.kind !== 'subscription'" class="hint">
      接口没有返回可展示的余额或额度。
    </p>
    <dl v-if="result.status || result.available !== undefined" class="fields">
      <div v-if="result.status"><dt>上游状态</dt><dd>{{ result.status }}</dd></div>
      <div v-if="result.available !== undefined">
        <dt>{{ result.kind === 'deepseek' ? '账户可用' : 'Key 有效' }}</dt>
        <dd>{{ result.available ? '是' : '否' }}</dd>
      </div>
    </dl>
  </section>
</template>
