<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue';
import { Alert, Input, InputNumber, Select } from 'ant-design-vue';

import type { AlertSettings } from './model';
import { readNotifications, renderPreview, templateFields } from './model';

const props = defineProps<{ saved: AlertSettings; disabled: boolean }>();
const emit = defineEmits<{ changed: [] }>();
const form = reactive({ ...props.saved.notifications });
const methods = [{ label: '关闭通知', value: 'off' }, { label: '邮箱通知', value: 'email' }];
const subject = ref<HTMLInputElement>();
const body = ref<HTMLTextAreaElement>();
const selected = ref<'subject' | 'body'>('body');
const currency = computed(() => form.currency.trim().toUpperCase());
watch(form, () => emit('changed'));

async function insert(token: string) {
  const target = selected.value;
  const field = target === 'subject' ? subject.value : body.value;
  if (!field || props.disabled) return;
  const value = form[target];
  const start = field.selectionStart ?? value.length;
  const end = field.selectionEnd ?? value.length;
  if (value.length - (end - start) + token.length > field.maxLength) return;
  form[target] = value.slice(0, start) + token + value.slice(end);
  await nextTick();
  field.focus();
  field.setSelectionRange(start + token.length, start + token.length);
}

defineExpose({
  read: () => form.method === 'off'
    ? { ...props.saved.notifications, method: 'off' as const }
    : readNotifications(form),
});
</script>

<template>
  <div class="query-form">
    <label class="field"><span>通知方式</span>
      <Select v-model:value="form.method" :options="methods" :disabled="disabled" aria-label="通知方式" />
    </label>
    <Alert v-if="form.method === 'off'" type="info" show-icon message="关闭后保留已保存的通知规则。" />
    <template v-else>
      <Alert v-if="!saved.passwordConfigured" type="warning" show-icon message="请先在「邮箱设置」中配置发件账号和收件邮箱。" />
      <div class="two-up">
        <label class="field"><span>金额阈值</span>
          <Input v-model:value="form.threshold" inputmode="decimal" :maxlength="72" :disabled="disabled" placeholder="例如 10.00" />
        </label>
        <label class="field"><span>币种</span>
          <Input v-model:value="form.currency" :disabled="disabled" :maxlength="12" placeholder="USD / CNY" />
        </label>
      </div>
      <label class="field"><span>每家供应商的通知次数</span>
        <InputNumber v-model:value="form.maxPerEpisode" :min="1" :max="20" :precision="0" :disabled="disabled" />
        <small>查询到同币种余额或剩余额度小于等于阈值时立即发信。每次刷新最多发送一次，恢复到阈值以上后重新计数。</small>
      </label>
      <hr>
      <label class="field"><span>邮件主题</span>
        <input ref="subject" v-model="form.subject" class="template-input" :disabled="disabled"
          type="text" maxlength="160" @focus="selected = 'subject'">
      </label>
      <label class="field"><span>通知内容</span>
        <textarea ref="body" v-model="form.body" class="template-input" :disabled="disabled"
          rows="4" maxlength="4000" @focus="selected = 'body'" />
      </label>
      <div class="template-variables">
        <small>点击变量，插入到主题或正文的光标位置</small>
        <div class="variable-list">
          <button v-for="item in templateFields" :key="item.token" type="button" :disabled="disabled"
            class="variable-button" @click="insert(item.token)">
            <code>{{ item.token }}</code> {{ item.label }}
          </button>
        </div>
      </div>
      <section class="mail-preview" aria-label="通知预览">
        <small>邮件预览 · 示例数据</small>
        <strong>{{ renderPreview(form.subject, currency) }}</strong>
        <p>{{ renderPreview(form.body, currency) }}</p>
      </section>
    </template>
  </div>
</template>
