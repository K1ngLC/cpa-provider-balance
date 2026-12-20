// 官方 Vben 的各个包通过 workspace:* 互相引用。只准备本面板依赖的包，
// 不把整个框架的源码、演示应用和安装钩子放入业务仓库。
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, writeFileSync, unlinkSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

process.chdir(fileURLToPath(new URL('../', import.meta.url)));
const version = '5.7.0';
const sha256 = 'b1622a84808f652fca25ab3f134b4b0c163e23a60ab76a8352567157bef8b4c6';
const archive = '.vben/vben.tar.gz';
const packages = [
  'internal/tsconfig', 'internal/tailwind-config', 'packages/effects/plugins', 'packages/effects/hooks',
  ...['design', 'icons', 'shared', 'typings'].map(name => 'packages/@core/base/' + name),
  ...['form-ui', 'popup-ui', 'shadcn-ui'].map(name => 'packages/@core/ui-kit/' + name),
  ...['@core/composables', '@core/preferences', 'icons', 'locales', 'preferences',
    'stores', 'types', 'utils'].map(name => 'packages/' + name),
];
const marker = '.vben/.version';
const stamp = sha256 + '-2';
if (existsSync(marker) && readFileSync(marker, 'utf8') === stamp &&
    packages.every(path => existsSync('.vben/' + path + '/package.json'))) process.exit(0);
mkdirSync('.vben', { recursive: true });
try {
  if (!existsSync(archive)) {
    execFileSync('curl', ['-q', '-fsSL', '--retry', '2', '--output', archive,
      'https://codeload.github.com/vbenjs/vue-vben-admin/tar.gz/refs/tags/v' + version]);
  }
  if (createHash('sha256').update(readFileSync(archive)).digest('hex') !== sha256)
    throw new Error('Vben Admin 源码校验失败');
  execFileSync('tar', ['-xzf', archive, '-C', '.vben', '--strip-components=1',
    ...['LICENSE', 'pnpm-workspace.yaml', ...packages].map(file => 'vue-vben-admin-' + version + '/' + file)]);
} finally {
  if (existsSync(archive)) unlinkSync(archive);
}
const catalog = new Map([...readFileSync('.vben/pnpm-workspace.yaml', 'utf8')
  .matchAll(/^  '?([^': ]+)'?: (\S+)$/gm)].map(([, key, value]) => [key, value]));
for (const path of packages) {
  const file = '.vben/' + path + '/package.json';
  const manifest = JSON.parse(readFileSync(file, 'utf8'));
  delete manifest.scripts;
  const deps = { ...manifest.dependencies };
  for (const [name, spec] of Object.entries(manifest.devDependencies ?? {}))
    if (name.startsWith('@types/')) deps[name] = spec;
  delete manifest.devDependencies;
  for (const [name, spec] of Object.entries(deps)) {
    if (/^@tiptap\/|^(echarts|@vueuse\/motion|@iconify\/json)$/.test(name)) {
      delete deps[name];
    } else if (spec === 'catalog:') {
      if (!catalog.has(name)) throw new Error('Vben 依赖版本未找到 ' + name);
      deps[name] = catalog.get(name);
    }
  }
  manifest.dependencies = deps;
  writeFileSync(file, JSON.stringify(manifest, null, 2) + '\n');
}
// 官方工作区通过根级 TypeScript 配置包解析相对继承关系。
const menu = '.vben/packages/utils/src/helpers/generate-menus.ts';
const source = readFileSync(menu, 'utf8');
const from = 'hideChildrenInMenu ? redirect || path : link || path';
const to = "hideChildrenInMenu ? (typeof redirect === 'string' ? redirect : path) : link || path";
if (!source.includes(from)) throw new Error('Vben 菜单辅助函数版本不符');
writeFileSync(menu, source.replace(from, to));
writeFileSync(marker, stamp);
