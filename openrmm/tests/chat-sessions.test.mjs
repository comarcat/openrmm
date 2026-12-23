import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import test from 'node:test';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import { transformSync } from 'esbuild';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

test('chat sidebar exposes pin, rename and delete behind a kebab menu', async () => {
  const chat = await readFile(path.join(root, 'src/screens-chat.jsx'), 'utf8');
  const screen = chat.slice(chat.indexOf('function ChatScreen('), chat.indexOf('function ChatThread('));

  assert.match(screen, /<Dropdown align="right" width="w-44" trigger=/);
  assert.match(screen, /<Icon name="dots"/);
  assert.match(screen, /aria-label=\{t\('chat\.actions'\)\}/);
  assert.match(screen, /<MenuItem icon="thumbtack" onClick=\{\(\) => togglePin\(s\)\}>\{s\.pinned_at \? t\('chat\.unpin'\) : t\('chat\.pin'\)\}<\/MenuItem>/);
  assert.match(screen, /<MenuItem icon="edit" onClick=\{\(\) => openRename\(s\)\}>\{t\('chat\.rename'\)\}<\/MenuItem>/);
  assert.match(screen, /<MenuItem icon="trash" danger onClick=\{\(\) => setConfirmDel\(s\)\}>\{t\('action\.delete'\)\}<\/MenuItem>/);

  // Order matches Pin -> Rename -> Delete.
  const pinIdx = screen.indexOf('togglePin(s)');
  const renameIdx = screen.indexOf('openRename(s)');
  const delIdx = screen.indexOf('setConfirmDel(s)');
  assert.ok(pinIdx > 0 && renameIdx > pinIdx && delIdx > renameIdx);

  // Pinned sessions display a thumbtack indicator, and rename opens a modal.
  assert.match(screen, /\{s\.pinned_at && <span[^>]*><Icon name="thumbtack"/);
  assert.match(screen, /<Modal open=\{!!renaming\}/);
  assert.match(screen, /api\.updateSession\(renaming\.id, \{ title \}\)/);
  assert.match(screen, /api\.updateSession\(sess\.id, \{ pinned: !sess\.pinned_at \}\)/);

  const api = await readFile(path.join(root, 'src/mockapi.jsx'), 'utf8');
  assert.match(api, /updateSession\(id, body\) \{ return PATCH\('\/api\/chat\/sessions\/' \+ id, body\); \}/);

  const icons = await readFile(path.join(root, 'src/icons.jsx'), 'utf8');
  assert.match(icons, /pin: 'M12 21s-7-6\.3-7-11/, 'existing map-pin icon stays intact');
  assert.match(icons, /thumbtack: 'M12 17v5M9 10\.76/);
});

test('renaming a chat counts characters like the server and says when there are too many', async () => {
  const chat = await readFile(path.join(root, 'src/screens-chat.jsx'), 'utf8');
  const start = chat.indexOf('const CHAT_TITLE_MAX');
  const end = chat.indexOf('function ChatScreen(');
  assert.ok(start > 0 && end > start, 'could not locate the chat title helpers');
  const sandbox = {};
  vm.createContext(sandbox);
  vm.runInContext(`${chat.slice(start, end)}; globalThis.max = CHAT_TITLE_MAX;`, sandbox, { filename: 'chat-title.js' });
  const { chatTitleLength, max } = sandbox;

  const api = await readFile(path.resolve(root, '../internal/api/api.go'), 'utf8');
  assert.equal(max, Number(/const maxChatTitleLength = (\d+)/.exec(api)[1]), 'console and server share the limit');
  assert.equal(chatTitleLength(undefined), 0);
  assert.equal(chatTitleLength('   '), 0);
  assert.equal(chatTitleLength('  Reunião  '), 7);
  assert.equal(chatTitleLength('📌'.repeat(max)), max);
  assert.equal(chatTitleLength('📌'.repeat(max + 1)), max + 1);

  // Nothing is cut while typing: a long title is flagged and cannot be saved.
  const screen = chat.slice(end, chat.indexOf('function ChatThread('));
  assert.doesNotMatch(screen, /maxLength/);
  assert.match(screen, /const renameTooLong = renameLength > CHAT_TITLE_MAX;/);
  assert.match(screen, /if \(!title \|\| renameTooLong\) return;/);
  assert.match(screen, /aria-invalid=\{renameTooLong\}/);
  assert.match(screen, /\{renameLength\}\/\{CHAT_TITLE_MAX\}/);
  assert.match(screen, /disabled=\{!renameLength \|\| renameTooLong \|\| renameBusy\}/);
});

// The screen itself, run outside the browser: hooks and child components are
// stubs, so each test clicks the real handlers and reads the calls they make.
async function chatScreen(sessions, { fail } = {}) {
  const chat = await readFile(path.join(root, 'src/screens-chat.jsx'), 'utf8');
  const code = chat.slice(chat.indexOf('const CHAT_TITLE_MAX'), chat.indexOf('function ChatThread('));
  const states = [], calls = [], toasts = [];
  let cursor = 0, tree;
  const toast = (kind) => (title, detail) => { toasts.push([kind, title, detail].filter(Boolean).join(' ')); };
  const sandbox = {
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children: children.flat(Infinity) }) },
    useState: (initial) => { const i = cursor++; if (!(i in states)) states[i] = initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useEffect(init) { init(); },
    sessionStorage: { getItem: () => null },
    useQuery: () => ({ data: { sessions } }),
    useToast: () => ({ success: toast('success'), info: toast('info'), error: toast('error') }),
    api: new Proxy({}, { get: (_, name) => async (...args) => { calls.push([name, ...args]); if (fail) throw new Error(fail); return {}; } }),
    t: (key) => key, timeAgo: (v) => v, cx: (...parts) => parts.filter(Boolean).join(' '),
    ...Object.fromEntries(['Icon', 'Button', 'Dropdown', 'MenuItem', 'Modal', 'Field', 'Input', 'ConfirmDialog', 'EmptyState', 'ChatThread'].map((name) => [name, name])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox, { filename: 'screens-chat.jsx' });
  const render = () => { cursor = 0; tree = sandbox.ChatScreen({}); };
  const walk = (node, match) => (!node || typeof node !== 'object' ? [] : [...(match(node) ? [node] : []), ...node.children.flatMap((child) => walk(child, match))]);
  const find = (type, label, from = tree) => walk(from, (n) => n.type === type && (label === undefined || n.children.includes(label)))[0];
  // Enter starts the save without returning its promise, so let it settle.
  const act = async (handler, ...args) => { await handler(...args); await new Promise(setImmediate); render(); };
  render();
  render(); // Apply the initial selection made by the effect.
  const menu = (index) => walk(tree, (n) => n.type === 'Dropdown')[index];
  return {
    calls: () => JSON.parse(JSON.stringify(calls)), toasts,
    active: () => find('ChatThread')?.props.sessionId,
    labels: (index) => walk(menu(index), (n) => n.type === 'MenuItem').map((n) => n.children[0]),
    pick: (index, label) => act(find('MenuItem', label, menu(index)).props.onClick),
    renameOpen: () => find('Modal').props.open,
    title: () => find('Input').props.value,
    type: (value) => act(find('Input').props.onChange, { target: { value } }),
    enter: () => act(find('Input').props.onKeyDown, { key: 'Enter' }),
    save: () => find('Button', 'action.save').props,
    confirm: () => find('ConfirmDialog').props,
    act,
  };
}
const SESSIONS = [
  { id: 'pinned', title: 'Patch night', pinned_at: '2026-01-02T00:00:00Z', created_at: '2026-01-01T00:00:00Z' },
  { id: 'plain', title: 'Disk alerts', created_at: '2026-01-03T00:00:00Z' },
];

test('chat opens the first pinned conversation even when a newer one exists', async () => {
  const ui = await chatScreen(SESSIONS);
  assert.equal(ui.active(), 'pinned');
  assert.equal((await chatScreen([])).active(), undefined);
});

test('the conversation menu pins and unpins the conversation it was opened on', async () => {
  const ui = await chatScreen(SESSIONS);
  assert.deepEqual(ui.labels(0), ['chat.unpin', 'chat.rename', 'action.delete']);
  assert.deepEqual(ui.labels(1), ['chat.pin', 'chat.rename', 'action.delete']);
  await ui.pick(1, 'chat.pin');
  await ui.pick(0, 'chat.unpin');
  assert.deepEqual(ui.calls(), [['updateSession', 'plain', { pinned: true }], ['updateSession', 'pinned', { pinned: false }]]);
  assert.deepEqual(ui.toasts, ['success chat.pinned', 'success chat.unpinned']);
});

test('renaming saves the trimmed title and only when it can be saved', async () => {
  const ui = await chatScreen(SESSIONS);
  assert.equal(ui.renameOpen(), false);
  await ui.pick(1, 'chat.rename');
  assert.equal(ui.renameOpen(), true);
  assert.equal(ui.title(), 'Disk alerts');

  // Enter must hold to the same rules as the button it stands in for.
  for (const refused of ['', '   ', 'x'.repeat(121)]) {
    await ui.type(refused);
    assert.equal(ui.save().disabled, true, `Save is on for ${JSON.stringify(refused)}`);
    await ui.enter();
    assert.equal(ui.renameOpen(), true);
  }
  assert.deepEqual(ui.calls(), []);

  await ui.type('  Weekly audit  ');
  assert.equal(ui.save().disabled, false);
  await ui.enter();
  assert.deepEqual(ui.calls(), [['updateSession', 'plain', { title: 'Weekly audit' }]]);
  assert.equal(ui.renameOpen(), false);

  await ui.pick(0, 'chat.rename');
  await ui.act(ui.save().onClick);
  assert.equal(ui.renameOpen(), false, 'an unchanged title closes the dialog');
  assert.equal(ui.calls().length, 1, 'and sends nothing');
});

test('a rename the server refuses keeps the dialog and what was typed', async () => {
  const ui = await chatScreen(SESSIONS, { fail: 'not your conversation' });
  await ui.pick(1, 'chat.rename');
  await ui.type('Weekly audit');
  await ui.act(ui.save().onClick);
  assert.equal(ui.renameOpen(), true);
  assert.equal(ui.title(), 'Weekly audit');
  assert.equal(ui.save().disabled, false, 'it can be tried again');
  assert.deepEqual(ui.toasts, ['error common.failed not your conversation']);
});

test('deleting from the menu asks first', async () => {
  const ui = await chatScreen(SESSIONS);
  await ui.pick(1, 'action.delete');
  assert.equal(ui.confirm().open, true);
  assert.deepEqual(ui.calls(), [], 'nothing is deleted before the confirmation');
  await ui.act(ui.confirm().onConfirm);
  assert.deepEqual(ui.calls(), [['deleteSession', 'plain']]);
});
