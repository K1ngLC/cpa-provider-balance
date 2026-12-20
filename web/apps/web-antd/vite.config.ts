import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import tailwindcss from '@tailwindcss/vite';
import vue from '@vitejs/plugin-vue';
import { defineConfig } from 'vite';

export default defineConfig({
  base: './',
  plugins: [
    vue(),
    tailwindcss(),
    {
      name: 'vben-license',
      generateBundle() {
        this.emitFile({
          type: 'asset',
          fileName: 'vben-license.txt',
          source: readFileSync(new URL('../../.vben/LICENSE', import.meta.url)),
        });
      },
    },
  ],
  resolve: { dedupe: ['vue', 'vue-router'] },
  build: {
    outDir: fileURLToPath(new URL('../../../plugin/static/', import.meta.url)),
    emptyOutDir: true,
    sourcemap: false,
    chunkSizeWarningLimit: 900,
    rolldownOptions: {
      output: {
        codeSplitting: {
          minSize: 24_000,
          groups: [
            { name: 'vxe-table', test: /\/node_modules\/vxe-table\// },
            { name: 'vxe-ui', test: /\/node_modules\/(?:vxe-pc-ui|xe-utils)\// },
            { name: 'ant-design', test: /\/node_modules\/(?:ant-design-vue|@ant-design)\// },
          ],
        },
      },
    },
  },
  server: {
    host: '127.0.0.1',
    proxy: {
      '/v0/management': 'http://127.0.0.1:8317',
      '/v8/management': 'http://127.0.0.1:8317',
    },
  },
});
