<script setup lang="ts">
import { reactive, ref, watch } from 'vue';
import { Checkbox, Input, InputNumber, Select } from 'ant-design-vue';

import type { AlertSettings } from './model';
import { readEmail } from './model';

const props = defineProps<{ saved: AlertSettings; disabled: boolean }>();
const emit = defineEmits<{ changed: [] }>();
const form = reactive({ ...props.saved.email });
const password = ref('');
const clear = ref(false);
const securityOptions = [
  { value: 'starttls', label: 'STARTTLS' },
  { value: 'tls', label: 'TLS / SSL' },
];

watch(() => form.security, (security, prev) => {
  if (prev === 'starttls' && form.port === 587) form.port = 465;
  else if (security === 'starttls' && form.port === 465) form.port = 587;
});
watch(clear, value => { if (value) password.value = ''; });
watch([form, password, clear], () => emit('changed'));

function read(test: boolean) {
  if (test && clear.value) throw new Error('测试前请取消清除密码，或输入新的密码。');
  return readEmail(form, props.saved, password.value, clear.value);
}

defineExpose({ read });
</script>

<template>
  <div class="query-form">
    <label class="field"><span>SMTP 服务器</span>
      <Input v-model:value="form.server" :maxlength="253" placeholder="smtp.example.com" :disabled="disabled" />
    </label>
    <div class="two-up">
      <label class="field"><span>加密方式</span>
        <Select v-model:value="form.security" :options="securityOptions" aria-label="加密方式" :disabled="disabled" />
      </label>
      <label class="field"><span>SMTP 端口</span>
        <InputNumber v-model:value="form.port" :min="1" :max="65535" :precision="0" :disabled="disabled" />
      </label>
    </div>
    <label class="field"><span>邮箱账号</span>
      <Input v-model:value="form.username" :maxlength="254" placeholder="sender@example.com" autocomplete="off" :disabled="disabled" />
    </label>
    <div class="field">
      <label for="email-password">邮箱密码或授权码</label>
      <Input.Password id="email-password" v-model:value="password" :disabled="disabled || clear"
        :placeholder="saved.passwordConfigured ? '已设置，留空保留原密码' : '填写 SMTP 密码或授权码'" autocomplete="new-password" />
      <Checkbox v-if="saved.passwordConfigured" v-model:checked="clear" :disabled="disabled">保存时清除已存密码</Checkbox>
      <small>密码随插件配置保存在 CPA 服务器。更改服务器、端口、加密方式或账号后需要重新输入。</small>
    </div>
    <label class="field"><span>发件邮箱（选填）</span>
      <Input v-model:value="form.sender" :maxlength="254" placeholder="默认使用邮箱账号" :disabled="disabled" />
    </label>
    <label class="field"><span>收件邮箱</span>
      <Input v-model:value="form.recipient" :maxlength="254" placeholder="recipient@example.com" :disabled="disabled" />
      <small>测试会使用当前表单发送一封真实邮件。测试不会保存设置或扣减通知次数。</small>
    </label>
  </div>
</template>
