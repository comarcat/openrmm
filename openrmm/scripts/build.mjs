import { readFile, writeFile, rm, mkdir, cp } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build, transform } from 'esbuild';
import postcss from 'postcss';
import tailwindcss from '@tailwindcss/postcss';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const dist = path.join(root, 'dist');
const rawBasePath = (process.env.OPENRMM_BASE_PATH || '/').trim();
if (/[:?#]/.test(rawBasePath)) throw new Error('OPENRMM_BASE_PATH must be a URL path, not an origin, query, or fragment');
if (rawBasePath.split('/').some((part) => part === '.' || part === '..')) throw new Error('OPENRMM_BASE_PATH cannot contain . or .. segments');
const basePath = ('/' + rawBasePath.replace(/^\/+|\/+$/g, '') + '/').replace(/\/{2,}/g, '/');
const outputRoot = basePath === '/' ? dist : path.join(dist, basePath.slice(1, -1));
const assetsOut = path.join(outputRoot, 'assets');
const sources = [
  // i18n first: everything below it calls t() at render time.
  'src/i18n.jsx',
  // One table per language; English first, as the fallback the others lean on.
  'src/locales/en.jsx',
  'src/locales/pt-BR.jsx',
  'src/locales/es.jsx',
  'src/locales/de.jsx',
  'src/locales/zh-CN.jsx',
  'src/locales/ja.jsx',
  'src/locales/ru.jsx',
  'src/locales/ko.jsx',
  'src/locales/ms.jsx',
  'src/icons.jsx',
  'src/mockapi.jsx',
  'src/remote-input.jsx',
  'src/remote-crypto.jsx',
  'src/remote-chat.jsx',
  'src/device-bulk.jsx',
  'src/labels.jsx',
  'src/ui.jsx',
  'src/fleet-tree.jsx',
  'src/screens-core.jsx',
  'src/screens-devices.jsx',
  'src/screens-jobs.jsx',
  'src/screens-chat.jsx',
  'src/screens-rmm.jsx',
  'src/notification-routing.jsx',
  'src/screens-rmm2.jsx',
  'src/screens-reports.jsx',
  'src/screens-patches.jsx',
  'src/device-history.jsx',
  'src/app.jsx',
];

await rm(dist, { recursive: true, force: true });
await mkdir(assetsOut, { recursive: true });

const sourceBlocks = await Promise.all(sources.map(async (name) => {
  const source = await readFile(path.join(root, name), 'utf8');
  return `\n{\n/* ${name} */\n${source}\n}\n`;
}));
const entry = `
import React from 'react';
import { createRoot } from 'react-dom/client';
import { QRCode } from './src/qr-adapter.js';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@fontsource-variable/inter';
import '@fontsource-variable/jetbrains-mono';
import '@xterm/xterm/css/xterm.css';

window.React = React;
window.ReactDOM = { createRoot };
window.QRCode = QRCode;
window.Terminal = Terminal;
window.FitAddon = { FitAddon };
window.__BASE_PATH__ = ${JSON.stringify(basePath)};
Object.assign(window, {
  useState: React.useState,
  useEffect: React.useEffect,
  useRef: React.useRef,
  useCallback: React.useCallback,
  useMemo: React.useMemo,
  createContext: React.createContext,
  useContext: React.useContext,
});
${sourceBlocks.join('')}
`;

await build({
  absWorkingDir: root,
  stdin: { contents: entry, loader: 'jsx', resolveDir: root, sourcefile: 'openrmm-entry.jsx' },
  bundle: true,
  define: { 'process.env.NODE_ENV': '"production"' },
  minify: true,
  outfile: path.join(assetsOut, 'app.js'),
  assetNames: 'fonts/[name]-[hash]',
  loader: { '.woff2': 'file' },
  platform: 'browser',
  target: ['es2020'],
  legalComments: 'none',
});

const inputCss = await readFile(path.join(root, 'src/styles.css'), 'utf8');
// The theme, the sources it scans and the Tailwind 3 compatibility rules are
// in src/styles.css. optimize runs Lightning CSS, which flattens nesting and
// adds prefixes for Tailwind 4's browser floor (Safari 16.4, Chrome 111,
// Firefox 128); it is what autoprefixer did for Tailwind 3.
const css = await postcss([tailwindcss({ base: root, optimize: true })]).process(inputCss, {
  from: path.join(root, 'src/styles.css'),
  to: path.join(assetsOut, 'styles.css'),
});
const minifiedCss = await transform(css.css, { loader: 'css', minify: true });
await writeFile(path.join(assetsOut, 'styles.css'), minifiedCss.code);
await cp(path.join(root, 'assets'), path.join(outputRoot, 'assets'), { recursive: true, force: false });
const html = (await readFile(path.join(root, 'index.html'), 'utf8')).replaceAll('__OPENRMM_BASE_PATH__', basePath);
await Promise.all([
  writeFile(path.join(outputRoot, 'index.html'), html),
  cp(path.join(root, 'config.js'), path.join(outputRoot, 'config.js')),
]);
