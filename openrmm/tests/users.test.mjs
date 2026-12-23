import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

// The build concatenates each source file into its own `{ ... }` block, so a
// component's useState bindings are visible to nothing outside that component.
// A JSX block pasted into the wrong component therefore compiles, ships, and
// throws ReferenceError the first time that component renders — which unmounts
// the whole console, since there is no error boundary above the screens. That is
// exactly how the users Disable dialog ended up inside APITokensPanel: the
// button set state nobody read, and opening the API tokens tab blanked the page.
const SCREEN_SOURCES = [
  'src/screens-core.jsx', 'src/screens-devices.jsx', 'src/screens-jobs.jsx',
  'src/screens-chat.jsx', 'src/screens-rmm.jsx', 'src/screens-rmm2.jsx',
  'src/screens-reports.jsx', 'src/screens-patches.jsx', 'src/app.jsx', 'src/ui.jsx',
];

// Comments, string bodies and JSX text are not code; words inside them
// ("password", "created") must not read as identifier references.
function stripNonCode(source) {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/(^|[^:])\/\/[^\n]*/g, '$1')
    .replace(/'(?:[^'\\\n]|\\.)*'/g, "''")
    .replace(/"(?:[^"\\\n]|\\.)*"/g, '""')
    // Template literals: keep the ${…} expressions, drop the literal text — a
    // `warn ${c.warn_threshold}` label otherwise reads as a `warn` reference.
    .replace(/`(?:[^`\\]|\\.)*`/g, (literal) => '`' + (literal.match(/\$\{[^{}]*\}/g) || []).join('') + '`')
    // JSX text: from a tag-closing '>' or an expression-closing '}' up to the
    // next '<' or '{'. The lookbehind keeps '=>' (and comparisons) intact, which
    // would otherwise swallow real code.
    // The lookbehind protects `=>`, `>>` and `->`. It must NOT protect `<`: the
    // only `>` preceded by one is a JSX fragment (`<>`), whose text is prose and
    // has to go the same way as any other.
    .replace(/(?<![=>!-])>[^<>{}]*/g, '>')
    .replace(/\}[^<>{}]*</g, '}<')
    // Prose between two JSX expressions: `{n} selected · {m}`. Anything with
    // punctuation that code uses is left alone, so `} catch (e) {` survives.
    .replace(/\}[^<>{}()=;]*\{/g, '}{');
}

function identifiersIn(fragment) {
  const out = new Set();
  for (const part of fragment.split(',')) {
    const name = part.replace(/[[\]{}.]/g, ' ').split(/[:=]/)[0].trim();
    if (/^[A-Za-z_$][A-Za-z0-9_$]*$/.test(name)) out.add(name);
  }
  return out;
}

// Every binding form the screens actually use. Over-collecting only costs a
// missed report; under-collecting produces false failures, so params of nested
// arrows and callbacks are included too.
function declaredIn(body) {
  const names = new Set();
  const add = (fragment) => { for (const n of identifiersIn(fragment)) names.add(n); };
  const patterns = [
    /(?:const|let|var)\s*\[([^\]]*)\]/g,          // const [a, setA] = useState()
    /(?:const|let|var)\s*\{([^}]*)\}/g,           // const { can } = useAuth()
    /(?:const|let|var)\s+([A-Za-z0-9_$]+)/g,      // const x =
    // Extra declarators after a comma: `const u = a?.user, role = a?.role;`
    // binds role too, and missing it reads as a reference to someone else's.
    /,\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*=(?!=)/g,
    /function\s+([A-Za-z0-9_$]+)/g,               // function x()
    /function\s*[A-Za-z0-9_$]*\s*\(([^)]*)\)/g,   // parameters
    /\(([^()]*)\)\s*=>/g,                         // (a, b) =>
    /(?:^|[^\w$.])([A-Za-z_$][A-Za-z0-9_$]*)\s*=>/g, // a =>
    /catch\s*\(([^)]*)\)/g,
  ];
  for (const re of patterns) {
    let m;
    while ((m = re.exec(body))) add(m[1] || '');
  }
  return names;
}

// True when `name` is read as a value somewhere in `body`. Excludes the places
// that merely spell the same word: property access (`u.role`), object keys
// (`role:`), and JSX attribute names — both `status={…}` and the valueless
// boolean form (`<Drawer open onClose={…}>`), which share their vocabulary with
// state variables without referring to any.
function references(body, name) {
  const pattern = new RegExp(`(?<![.\\w$])${name}(?![\\w$:]|\\s*=[^=])`, 'g');
  for (const match of body.matchAll(pattern)) {
    const after = body.slice(match.index + name.length);
    const bareAttribute = /^\s*\/?>/.test(after) || /^\s+[A-Za-z_$][\w$]*\s*=[^=]/.test(after);
    if (!bareAttribute) return true;
  }
  return false;
}

test('no component references another component\'s useState bindings', async () => {
  const leaks = [];
  for (const rel of SCREEN_SOURCES) {
    const lines = (await readFile(path.join(root, rel), 'utf8')).split('\n');
    const heads = [];
    lines.forEach((line, i) => {
      const m = /^(?:export\s+)?function\s+([A-Za-z0-9_$]+)\s*\(/.exec(line);
      if (m) heads.push({ name: m[1], line: i });
    });
    const blocks = heads.map((h, i) => ({
      ...h,
      body: stripNonCode(lines.slice(h.line, i + 1 < heads.length ? heads[i + 1].line : lines.length).join('\n')),
    }));
    // Names declared above the first function belong to the whole file block.
    const moduleScope = declaredIn(stripNonCode(lines.slice(0, heads.length ? heads[0].line : lines.length).join('\n')));
    const scopes = new Map(blocks.map((b) => [b.name, declaredIn(b.body)]));

    for (const block of blocks) {
      for (const other of blocks) {
        if (other.name === block.name) continue;
        // Only useState-style array bindings: those are unambiguously local
        // React state, so a reference from elsewhere is always a mistake.
        const stateBindings = [...(other.body.matchAll(/(?:const|let)\s*\[([^\]]*)\]\s*=\s*useState/g))]
          .flatMap((m) => [...identifiersIn(m[1])]);
        for (const name of stateBindings) {
          if (scopes.get(block.name).has(name) || moduleScope.has(name)) continue;
          if (references(block.body, name)) {
            leaks.push(`${rel}: ${block.name}() references '${name}', which only ${other.name}() declares`);
          }
        }
      }
    }
  }
  assert.deepEqual(leaks, [], 'components must not reference state they do not own:\n' + leaks.join('\n'));
});

// "Restricted to…" with nothing selected serializes to the same empty scope list
// as "Full access", so saving it silently grants the whole fleet — the console
// reported "Scope updated · full access" while widening the account. The picker
// cannot decide this alone (the payload is identical), so the mode is owned by
// the caller and every caller has to refuse the empty-restricted save.
test('an empty "restricted" scope selection cannot be saved as full access', async () => {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');

  // The picker must not own its mode privately again.
  assert.match(source, /function ScopePicker\(\{[^}]*\bmode\b[^}]*\bsetMode\b[^}]*\}\)/,
    'ScopePicker must take mode/setMode from its caller');
  assert.doesNotMatch(source, /const \[mode, setMode\] = useState/,
    'ScopePicker must not hold the mode privately — the caller needs it to block the save');

  // Both call sites pass it through.
  const callSites = source.match(/<ScopePicker[^/]*\/>/g) || [];
  assert.equal(callSites.length, 2, 'expected the create form and the edit modal');
  for (const site of callSites) {
    assert.match(site, /mode=\{/, `ScopePicker call site missing mode: ${site}`);
    assert.match(site, /setMode=\{/, `ScopePicker call site missing setMode: ${site}`);
  }

  // And the guard exists and gates both submit buttons.
  assert.match(source, /const scopeIncomplete = \(mode, list\) => mode === 'restricted' && list\.length === 0;/);
  // The <Button …> element whose label is t(key), back to its opening tag.
  const button = (key) => {
    const end = source.indexOf(`>{t('${key}')}</Button>`);
    assert.notEqual(end, -1, `could not find the ${key} button`);
    return source.slice(source.lastIndexOf('<Button', end), end);
  };
  assert.match(button('users.create'), /disabled=\{[^}]*scopeIncomplete\(scopeMode, scopes\)/,
    'Create user must be disabled while the scope is restricted-but-empty');
  assert.match(button('users.saveScope'), /disabled=\{[^}]*scopeIncomplete\(editScopeMode, editScopes\)/,
    'Save scope must be disabled while the scope is restricted-but-empty');
});

// Row actions live behind one kebab. Remove used to sit inline, one slip away
// from Disable, on every row.
test('user row actions are grouped into a single kebab menu', async () => {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const usersPanel = source.slice(source.indexOf('function UsersPanel('), source.indexOf('function RolesPanel('));
  const row = usersPanel.slice(usersPanel.indexOf('<tbody'), usersPanel.indexOf('</tbody>'));

  assert.match(row, /<Dropdown[^>]*trigger=/, 'the row needs a Dropdown trigger');
  assert.match(row, /Icon name="dots"/, 'the trigger is the three-dot icon');
  // Arrow functions in the props mean `[^>]*` cannot span a MenuItem's
  // attributes; match the label as the element's child instead.
  for (const key of ['users.emailAddress', 'users.accessScope', 'users.reset2fa', 'users.remove', 'users.enableSignIn', 'users.disableSignIn']) {
    assert.ok(row.includes(`>{t('${key}')}</MenuItem>`), `missing menu item: ${key}`);
  }
  // No action may stay inline — that is the layout being replaced.
  assert.doesNotMatch(row, /<Button[^>]*>\{t\('users\./,
    'row actions must be inside the menu, not inline buttons');
  // The kebab is a control, so it needs a name for anyone not using a mouse.
  assert.match(row, /aria-label=\{t\('users\.actionsFor', \{ user: u\.username \}\)\}/);
});

// These menus open from rows inside cards that clip their overflow, so an
// absolutely positioned menu is cut off — the last row's was invisible. Fixed
// positioning is the reason it works; a revert to `absolute` brings the bug back
// on every table in the console at once.
test('dropdown menus escape the overflow of the card they open from', async () => {
  const core = await readFile(path.join(root, 'src/screens-core.jsx'), 'utf8');
  const dropdown = core.slice(core.indexOf('function Dropdown('), core.indexOf('function MenuItem('));
  assert.match(dropdown, /position: 'fixed'/, 'the menu must be positioned fixed');
  assert.doesNotMatch(dropdown, /className=\{cx\('absolute/, 'an absolutely positioned menu is clipped by the card');
  // Fixed elements do not follow their trigger, so movement has to dismiss them.
  assert.match(dropdown, /addEventListener\('scroll'/);
  assert.match(dropdown, /addEventListener\('resize'/);
  // And a trigger near the bottom of the window has to open upward.
  assert.match(dropdown, /const up = /);
  // Flip horizontally when opening toward the preferred side would clip.
  assert.match(dropdown, /closest\?\.\('main'\)/);
  assert.match(dropdown, /const alignRight = /);
  assert.match(dropdown, /max-w-\[calc\(100vw-2rem\)\]/);
});

test('ColumnPicker flips to left-0 when near the left edge of main', async () => {
  const reports = await readFile(path.join(root, 'src/screens-reports.jsx'), 'utf8');
  const picker = reports.slice(reports.indexOf('function ColumnPicker('), reports.indexOf('function ReportsScreen('));
  assert.match(picker, /closest\?\.\('main'\)/);
  assert.match(picker, /leftSpace < 240 && rightSpace > leftSpace \? 'left' : 'right'/);
  assert.match(picker, /menuAlign === 'left' \? 'left-0' : 'right-0'/);
  assert.match(picker, /addEventListener\('resize', locate\)/);
  assert.match(picker, /max-w-\[calc\(100vw-2rem\)\]/);
});

// Dropdown and ColumnPicker run outside the browser: the hooks are stubs, and
// the trigger and <main> report the positions each case gives them. Returns the
// open menu's element.
async function openMenu(name, { trigger, main, innerWidth = 1280, props = {} }) {
  const [file, next] = name === 'Dropdown' ? ['screens-core.jsx', 'MenuItem'] : ['screens-reports.jsx', 'ReportsScreen'];
  const source = await readFile(path.join(root, 'src', file), 'utf8');
  const from = name === 'Dropdown' ? 'const DROPDOWN_GAP' : 'function ColumnPicker(';
  const code = source.slice(source.indexOf(from), source.indexOf(`function ${next}(`));
  assert.ok(code.includes(`function ${name}(`), `could not locate ${name}`);
  const states = [];
  let cursor = 0;
  const element = { getBoundingClientRect: () => ({ top: 100, bottom: 136, ...trigger }),
    closest: (selector) => (selector === 'main' && main ? { getBoundingClientRect: () => main } : null) };
  const sandbox = {
    React: { createElement: (type, p, ...children) => ({ type, props: p || {}, children: children.flat() }) },
    useState: (initial) => { const i = cursor++; if (!(i in states)) states[i] = initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useRef: () => ({ current: element }),
    useEffect() {},
    window: { innerWidth, innerHeight: 800 },
    Button: 'Button', Icon: 'Icon', t: (key) => key, colLabel: (c) => c.key,
    cx: (...parts) => parts.filter(Boolean).join(' '),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox, { filename: file });
  const render = () => { cursor = 0; return sandbox[name](props); };
  render().children[0].props.onClick();
  const menu = render().children[1];
  assert.ok(menu, `${name} did not open`);
  return menu;
}

// <main> starts at 232, after the sidebar, and scrolls, so it cuts off a menu
// that reaches past its edges.
const MAIN = { left: 232, right: 780 };

test('a drop-down menu lines up with the side of its trigger that has room', async () => {
  const side = async (trigger, props, main = MAIN, innerWidth = 780) => {
    const { style } = (await openMenu('Dropdown', { trigger, main, innerWidth, props: { width: 'w-52', ...props } })).props;
    assert.ok((style.left === undefined) !== (style.right === undefined), 'the menu is anchored on exactly one side');
    return style.left === undefined ? { right: style.right } : { left: style.left };
  };
  // w-52 is 208px. Lined up with the trigger's right edge it would start at 92.
  assert.deepEqual(await side({ left: 260, right: 300 }, { align: 'right' }), { left: 260 });
  assert.deepEqual(await side({ left: 700, right: 740 }, { align: 'right' }), { right: 40 }, 'it keeps the side it prefers when it fits');
  assert.deepEqual(await side({ left: 700, right: 740 }, { align: 'left' }), { right: 40 });
  assert.deepEqual(await side({ left: 260, right: 300 }, { align: 'left' }), { left: 260 });
  // Room is measured inside <main>, not the window: 300 - 16 would fit.
  assert.deepEqual(await side({ left: 400, right: 440 }, { align: 'right', width: 'w-64' }), { left: 400 });
  // Outside <main> (the top bar) only the window limits it.
  assert.deepEqual(await side({ left: 400, right: 440 }, { align: 'right', width: 'w-64' }, null), { right: 340 });
});

test('the Columns menu opens inside main on a narrow window', async () => {
  const classes = async (trigger) => (await openMenu('ColumnPicker', { trigger, main: MAIN, innerWidth: 780,
    props: { columns: [{ key: 'hostname' }], hidden: [], onToggle() {} } })).props.className.split(/\s+/);
  const wrapped = await classes({ left: 267, right: 430 });
  assert.ok(wrapped.includes('left-0') && !wrapped.includes('right-0'), 'near the sidebar it opens to the right');
  const usual = await classes({ left: 600, right: 763 });
  assert.ok(usual.includes('right-0') && !usual.includes('left-0'), 'at the end of the bar it opens to the left');
});

// The dialog and the state that drives it have to live in the same component;
// this is the specific pairing the leak check above generalizes.
test('the user disable confirmation lives in the panel that owns its state', async () => {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const usersPanel = source.slice(source.indexOf('function UsersPanel('), source.indexOf('function RolesPanel('));
  assert.match(usersPanel, /const \[confirmDisable, setConfirmDisable\] = useState/);
  assert.match(usersPanel, /open=\{!!confirmDisable\}/,
    'the "Disable this user?" dialog must render inside UsersPanel');
  assert.match(usersPanel, /onConfirm=\{\(\) => toggleDisabled\(confirmDisable\)\}/);

  const tokensPanel = source.slice(source.indexOf('function APITokensPanel('), source.indexOf('function SettingsScreen('));
  assert.doesNotMatch(tokensPanel, /confirmDisable/,
    'APITokensPanel must not reference the users panel state');
});

test('user creation validation helpers mirror backend password and email rules', async () => {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const start = source.indexOf('// Mirrors passwordProblem');
  const end = source.indexOf('function UsersPanel(');
  assert.ok(start > 0 && end > start, 'could not locate user validation helpers');
  const sandbox = { t: (key) => key };
  vm.createContext(sandbox);
  vm.runInContext(source.slice(start, end), sandbox, { filename: 'user-validation.js' });
  const { isCommonPassword, passwordChecks, passwordProblem, emailProblem } = sandbox;

  assert.equal(passwordProblem(''), 'pw.enter');
  assert.equal(passwordProblem('Ab!45678901'), 'pw.min');
  assert.equal(passwordProblem('A!' + '😀'.repeat(9)), 'pw.min');
  assert.equal(passwordProblem('A!' + '😀'.repeat(10)), '');
  assert.equal(passwordProblem('alllowercase!1'), 'pw.upper');
  assert.equal(passwordProblem('žlowercase123!'), 'pw.upper');
  assert.equal(passwordProblem('Žlowercase123!'), '');
  assert.equal(passwordProblem('Дlowercase123!'), '');
  assert.equal(passwordProblem('NoSymbolHere12'), 'pw.symbol');
  assert.equal(passwordProblem('NoSymbolHere²'), '', 'superscripts are symbols to the server');
  assert.equal(passwordProblem('NoSymbolHere\u0085'), 'pw.symbol', 'every space the server knows is not a symbol');
  assert.equal(passwordProblem('NoSymbolHere٣'), 'pw.symbol', 'digits of any script are not symbols');
  assert.equal(passwordProblem('Tech@Company1', 'tech@company1'), 'pw.notUsername');
  assert.equal(passwordProblem('Tech@Company1', 'other@company1'), '');
  assert.equal(passwordProblem('StrongPass!12'), '');

  for (const common of ['passwordpassword', 'PasswordPassword', '123456789012', 'QWERTYUIOP12']) {
    assert.equal(isCommonPassword(common), true, `expected common password: ${common}`);
  }
  assert.equal(isCommonPassword('StrongPass!12'), false);

  assert.deepEqual(JSON.parse(JSON.stringify(passwordChecks('Short1'))), [
    { key: 'min', label: 'pw.min', ok: false },
    { key: 'upper', label: 'pw.reqUpper', ok: true },
    { key: 'symbol', label: 'pw.reqSymbol', ok: false },
  ]);
  assert.deepEqual(JSON.parse(JSON.stringify(passwordChecks('StrongPass!12').map((r) => r.ok))), [true, true, true]);

  for (const ok of ['', '   ', 'ops@example.test', 'ops+alerts@example.test', '  ops@company.com.br  ',
    // An internal mail server's name has no dot, and the server takes it.
    'admin@mailserver', 'ops@localhost']) {
    assert.equal(emailProblem(ok), '', `expected valid/optional email: ${JSON.stringify(ok)}`);
  }
  for (const bad of [
    'ops', 'ops@', '@example.com', 'ops@a@example.test',
    'Ops <ops@example.test>', 'ops@example.test\r\nBcc: attacker@evil.test',
    'ops @example.test', '.ops@example.com', 'ops.@example.com', 'ops..a@example.com',
    'ops@.example.com', 'ops@example.com.', 'ops@example..com',
    'ops@example.com:443', 'ops@example.com:', 'ops:a@example.com', 'ops@[example.com]', 'ops\\a@example.com',
    'a'.repeat(65) + '@example.com', 'a@' + 'b'.repeat(250) + '.com',
  ]) {
    assert.equal(emailProblem(bad), 'users.invalidEmail', `expected invalid email: ${JSON.stringify(bad)}`);
  }
});

test('create user modal shows readable inline feedback, checklist and server errors', async () => {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const usersPanel = source.slice(source.indexOf('function UsersPanel('), source.indexOf('function RolesPanel('));
  const modal = usersPanel.slice(usersPanel.indexOf('<Modal open={creating}'), usersPanel.indexOf('</Modal>') + 8);

  assert.doesNotMatch(modal, /\btext-faint\b/, 'create user modal feedback must not use low-contrast text-faint');
  assert.match(modal, /role="alert"[^>]*border-bad\/30 bg-badsoft[^>]*text-bad/);
  assert.match(modal, /aria-invalid=\{showUsernameErr\}/);
  assert.match(modal, /aria-invalid=\{showPasswordErr\}/);
  assert.match(modal, /aria-invalid=\{showEmailErr\}/);
  assert.match(modal, /create-user-password-hint/);
  assert.match(modal, /<PasswordRules id="create-user-password-hint" password=\{password\} username=\{trimmedUsername\} active=\{pwActive\} \/>/);
  const scopePicker = source.slice(source.indexOf('function ScopePicker('));
  assert.doesNotMatch(modal, /users\.selectScope/, 'ScopePicker already renders scope.mustSelect in text-bad');
  assert.match(scopePicker, /text-bad[^"]*flex[^>]*><Icon name="alert" size=\{14\} className="mt-0\.5 shrink-0" \/>.*scope\.mustSelect/);
  assert.match(scopePicker, /text-\[11\.5px\] text-muted">\{t\('scope\.union'\)\}/);
  assert.match(modal, /if \(e\.key === 'Enter'\) create\(\);/);
  assert.match(modal, /loading=\{createBusy\}/);
  assert.match(modal, /disabled=\{[^}]*createBusy[^}]*usernameErr[^}]*pwErr[^}]*emailErr[^}]*scopeIncomplete\(scopeMode, scopes\)/);
  assert.match(usersPanel, /username: trimmedUsername/);
  assert.match(usersPanel, /setCreateError\(e\.message[\s\S]*?usersQ\.refetch\(\)/);
});

// The password rules component, run outside the browser: React.createElement
// builds a plain tree that the assertions walk.
async function passwordRules() {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const helpers = source.slice(source.indexOf('// Mirrors passwordProblem'), source.indexOf('function UsersPanel('));
  const ui = source.slice(source.indexOf('// PasswordFieldLabel is'), source.indexOf('// ChangePasswordCard lets'));
  assert.ok(helpers.length > 0 && ui.length > 0, 'could not locate the password helpers and components');
  const { code } = transformSync(helpers + ui, { loader: 'jsx' });
  const sandbox = {
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children: children.flat() }) },
    Icon: 'Icon',
    t: (key) => key,
    cx: (...parts) => parts.filter(Boolean).join(' '),
  };
  vm.createContext(sandbox);
  vm.runInContext(code, sandbox, { filename: 'password-rules.js' });
  return sandbox;
}
const textOf = (node) => (node == null || node === false ? '' : typeof node !== 'object' ? String(node) : node.children.map(textOf).join(''));
const items = (tree) => tree.children.filter((c) => c && c.type === 'li');

test('the password rules stay grey until used, then tick or cross each rule', async () => {
  const { PasswordRules, PasswordFieldLabel } = await passwordRules();

  const idle = PasswordRules({ id: 'rules', password: '', active: false });
  assert.equal(idle.props.id, 'rules');
  assert.equal(idle.props['aria-live'], 'polite');
  assert.deepEqual(items(idle).map((li) => li.props.className.includes('text-muted')), [true, true, true]);
  assert.deepEqual(items(idle).map(textOf), ['pw.min', 'pw.reqUpper', 'pw.reqSymbol']);

  const short = items(PasswordRules({ password: 'Short1', active: true }));
  assert.deepEqual(short.map((li) => li.props.className.match(/text-(ok|bad)/)[1]), ['bad', 'ok', 'bad']);
  assert.equal(textOf(short[0]), 'pw.min(6/12)');

  const strong = items(PasswordRules({ password: 'StrongPass!12', active: true }));
  assert.deepEqual(strong.map((li) => li.props.className.includes('text-ok')), [true, true, true]);
  assert.equal(strong.length, 3, 'a password that breaks no rule shows no extra line');

  const asUser = items(PasswordRules({ password: 'Tech@Company1', username: 'tech@company1', active: true }));
  assert.equal(textOf(asUser[3]), 'pw.notUsername');
  assert.equal(items(PasswordRules({ password: 'Tech@Company1', active: true })).length, 3,
    'without a username (Change password, the reset screen) that rule cannot apply');
  assert.equal(textOf(items(PasswordRules({ password: 'PasswordPassword', active: true }))[3]), 'pw.common');

  assert.match(textOf(PasswordFieldLabel({ children: 'label', met: true })), /pw\.ok/);
  assert.doesNotMatch(textOf(PasswordFieldLabel({ children: 'label', met: false })), /pw\.ok/);
});

// Change password and the signed-out reset screen are held to the same rules
// as a new account. Checking only the length let a password the server
// refuses through, and the error came back in English after the click.
test('changing or resetting a password lists the rules and marks the fields invalid', async () => {
  const rmm2 = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const app = await readFile(path.join(root, 'src/app.jsx'), 'utf8');
  const change = rmm2.slice(rmm2.indexOf('function ChangePasswordCard('), rmm2.indexOf('function TwoFactorCard('));
  const reset = app.slice(app.indexOf('function ResetPasswordScreen('), app.indexOf('function VerifyEmailScreen('));
  assert.ok(change.length > 0 && reset.length > 0, 'could not locate the password forms');

  assert.match(change, /const nextErr = passwordProblem\(next\);/);
  assert.match(change, /const canSubmit = cur && !nextErr && next === confirm && !busy;/);
  assert.match(change, /<PasswordRules id="change-password-rules" password=\{next\} active=\{nextActive\} \/>/);
  assert.match(change, /aria-invalid=\{!!nextErr && nextActive\} aria-describedby="change-password-rules"/);
  assert.match(change, /aria-invalid=\{mismatch\}/);
  assert.match(change, /id="change-password-mismatch"[^>]*text-bad/);

  assert.match(reset, /const \{ passwordProblem, PasswordFieldLabel, PasswordRules \} = window;/);
  assert.match(reset, /const canSubmit = !problem && password === confirm && !busy;/);
  assert.match(reset, /<PasswordRules id="reset-password-rules" password=\{password\} active=\{active\} \/>/);
  assert.match(reset, /aria-invalid=\{!!problem && active\} aria-describedby="reset-password-rules"/);
  assert.match(reset, /aria-invalid=\{mismatch\}/);
  assert.match(reset, /id="reset-password-mismatch"[^>]*text-bad/);
  for (const exported of ['passwordProblem', 'PasswordFieldLabel', 'PasswordRules']) {
    assert.match(rmm2, new RegExp(`^window\\.${exported} = ${exported};$`, 'm'), `${exported} must reach app.jsx`);
  }

  // An empty field is not an error, even after leaving it: red needs something typed.
  assert.match(change, /const nextActive = next\.length > 0;/);
  assert.match(reset, /const active = password\.length > 0;/);
  const usersPanel = rmm2.slice(rmm2.indexOf('function UsersPanel('), rmm2.indexOf('function RolesPanel('));
  assert.doesNotMatch(usersPanel, /touchCreate\('password'\)/, 'leaving an empty password field must not turn it red');
  assert.match(usersPanel, /const pwActive = password\.length > 0 \|\| createTouched\.password;/);
  for (const [name, form] of [['Change password', change], ['reset screen', reset]]) {
    assert.doesNotMatch(form, /[Tt]ouched/, `${name} must not turn an empty field red on blur`);
    assert.doesNotMatch(form, /length >= 12/, `${name} must check every rule, not only the length`);
    // Input ignores a border-bad class (Tailwind emits border-line2 after it);
    // aria-invalid is what turns the border red.
    assert.doesNotMatch(form, /'border-bad'/, `${name} must mark errors with aria-invalid`);
    assert.doesNotMatch(form, /\bhint=/, `${name} must not show its errors as a faint Field hint`);
  }
});

test('editing a user email checks the address before saving', async () => {
  const source = await readFile(path.join(root, 'src/screens-rmm2.jsx'), 'utf8');
  const usersPanel = source.slice(source.indexOf('function UsersPanel('), source.indexOf('function RolesPanel('));
  const start = usersPanel.indexOf('<Modal open={!!editEmail}');
  const modal = usersPanel.slice(start, usersPanel.indexOf('</Modal>', start) + 8);
  assert.ok(start > 0, 'could not locate the edit email modal');

  // Same rules as the create form; the user's own address is not "taken".
  assert.match(usersPanel, /const editEmailErr = editEmailChanged \? \(emailProblem\(editEmailValue\) \|\| \(editEmailTaken \? t\('users\.emailTaken'\) : ''\)\) : '';/);
  // An address the user already has is never flagged, even one the console's
  // stricter check would refuse: saving it unchanged must not be blocked.
  assert.match(usersPanel, /const editEmailChanged = !!editEmail && editEmailValue\.toLowerCase\(\) !== \(editEmail\.user\?\.email \|\| ''\)\.toLowerCase\(\);/);
  assert.match(usersPanel, /users\.some\(\(u\) => u\.id !== editEmail\.user\.id && \(u\.email \|\| ''\)\.toLowerCase\(\) === editEmailValue\.toLowerCase\(\)\)/);
  assert.match(usersPanel, /const saveEmail = async \(\) => \{\s*if \(!editEmail \|\| emailBusy\) return;\s*if \(editEmailErr\) \{ setEditEmail\(\(s\) => \(\{ \.\.\.s, touched: true \}\)\); return; \}/);

  assert.match(modal, /aria-invalid=\{showEditEmailErr\} aria-describedby="edit-user-email-hint"/);
  assert.match(modal, /id="edit-user-email-hint"[^>]*showEditEmailErr \? 'flex items-center gap-1\.5 text-bad' : 'text-muted'/);
  assert.match(modal, /showEditEmailErr \? editEmailErr : t\('users\.emailResetHint'\)/);
  assert.match(modal, /disabled=\{emailBusy \|\| showEditEmailErr\}/);
  assert.doesNotMatch(modal, /\btext-faint\b/);
});
