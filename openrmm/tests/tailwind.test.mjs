import assert from 'node:assert/strict';
import { readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/postcss';
import postcss from 'postcss';

// The stylesheet as scripts/build.mjs compiles it (Tailwind 4 through
// @tailwindcss/postcss), unminified, compiled once for every test below.
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const stylesPath = path.join(root, 'src/styles.css');
const styles = await readFile(stylesPath, 'utf8');
const css = (await postcss([tailwindcss({ base: root, optimize: { minify: false } })])
  .process(styles, { from: stylesPath })).css;
const sources = await Promise.all((await readdir(path.join(root, 'src')))
  .filter((name) => name.endsWith('.jsx'))
  .map((name) => readFile(path.join(root, 'src', name), 'utf8')));
const html = await readFile(path.join(root, 'index.html'), 'utf8');
const classTokens = new Set([...sources, html].flatMap((source) =>
  [...source.matchAll(/["'`]([^"'`\n]*)["'`]/g)].flatMap((m) => m[1].split(/\s+/)).filter(Boolean)));
const escape = (name) => name.replace(/[/:.[\]#]/g, (c) => '\\' + c);
const generated = (name) => css.includes('.' + escape(name) + ' ') || css.includes('.' + escape(name) + '{')
  || css.includes('.' + escape(name) + ':') || css.includes('.' + escape(name) + ',');

test('the console builds with Tailwind 4 and keeps its theme in the stylesheet', () => {
  assert.match(styles, /^@import "tailwindcss" source\(none\);$/m);
  assert.doesNotMatch(styles, /@tailwind (base|components|utilities)/);
  assert.match(css, /--color-panel: var\(--panel\)/);
  assert.match(css, /--radius-xl: 10px/);
  assert.ok(generated('rounded-xl') && generated('bg-panel') && generated('animate-fade-in'));
});

// The status colours are chosen at runtime (`text-${tone}`), so only the
// inline source makes Tailwind generate them.
test('the runtime status colours are generated', () => {
  for (const name of ['text-ok', 'text-warn', 'text-run', 'text-bad', 'text-muted', 'fill-ok', 'fill-warn', 'fill-bad']) {
    assert.ok(generated(name), `${name} is missing from the stylesheet`);
  }
});

// Tailwind 3 never rendered an opacity on the var() palette; those classes
// stay off so the upgrade changes nothing visible. Border colours are the
// exception, covered by the next test.
test('the palette opacity classes Tailwind 3 never rendered stay off', () => {
  for (const name of ['bg-elevated/40', 'bg-warn/[0.04]', 'text-faint/70']) {
    assert.ok(classTokens.has(name), `${name} is no longer used; drop it from the dormant list`);
    assert.ok(!generated(name), `${name} is generated, which changes how the console looks`);
  }
});

// Those border colours fall back to the gray-200 default: a neutral line on
// the light theme, which keeps it, and a near-white one on the dark theme,
// round tinted cards, status pills and badges. Each one the console uses needs
// a dark-theme rule ("Tinted borders" in src/styles.css) drawing that theme's
// line colour, as the light theme draws a neutral one, and no rule that
// reaches the light theme.
test('palette border colours with an opacity draw the line colour on the dark theme only', () => {
  const borders = [...classTokens].filter((name) => /^(?:[a-z-]+:)*border-(?:line2?|ok|warn|run|bad|brand|brandhi)\/\d+$/.test(name));
  assert.ok(borders.length > 10, 'expected the console to use opacity border colours');
  const rules = [];
  postcss.parse(css).walkRules((rule) => { rules.push(rule); });
  for (const name of borders) {
    assert.match(name, /^border-[a-z0-9]+\/\d+$/, `${name} carries a variant; give it a dark-theme rule of its own and extend this test`);
    const cls = '.' + escape(name);
    const matching = rules.filter((rule) => rule.selectors.some((s) => s.endsWith(cls)));
    assert.ok(matching.length > 0, `${name} has no dark-theme rule, so it draws a near-white line there`);
    for (const rule of matching) {
      for (const selector of rule.selectors.filter((s) => s.endsWith(cls))) {
        assert.equal(selector, ':where(html:not(.light)) ' + cls, `${name} is styled outside the dark theme by "${selector}"`);
      }
      assert.equal(rule.nodes.find((node) => node.prop === 'border-color')?.value, 'var(--color-line)', `${name} does not draw the line colour`);
    }
  }
});

// On the dark theme a soft fill (bg-oksoft, ...) shows an element's edge by
// itself, so the line is dropped there and kept where it is the only edge.
// The rule has to list every tinted border class in use: a pill or card that
// took up a new one would otherwise get a border back on the dark theme.
test('on the dark theme a soft fill takes the place of the tinted border', () => {
  const borders = [...classTokens].filter((name) => /^border-(?:ok|warn|run|bad|brand|brandhi)\/\d+$/.test(name));
  const prefix = ':where(html:not(.light)) :where(.bg-oksoft, .bg-warnsoft, .bg-badsoft, .bg-runsoft, .bg-brandsoft):is(';
  let rule;
  postcss.parse(css).walkRules((r) => { if (r.selector.startsWith(prefix)) rule = r; });
  assert.ok(rule, 'no dark-theme rule drops the tinted border on a soft fill');
  assert.match(rule.nodes.find((node) => node.prop === 'border-color')?.value ?? '', /^(?:transparent|#0000)$/);
  assert.deepEqual(rule.selector.slice(prefix.length, -1).split(/,\s*/).sort(), borders.map((name) => '.' + escape(name)).sort(),
    'the rule must list exactly the tinted border classes the console uses');
  // Same specificity as the line rule, so it has to come after it.
  const lastLine = Math.max(...borders.map((name) => css.lastIndexOf(':where(html:not(.light)) .' + escape(name))));
  assert.ok(lastLine > 0 && css.indexOf(prefix) > lastLine, 'the soft-fill rule must follow the line rule it overrides');
});

// CodeBlock, CodeEditor and OutputBlock are dark in both themes. A line inside
// one that follows the theme (border-line, a tinted border) is near-white on
// it in the light theme; only the outer edge, against the page, may follow it.
test('lines inside the always-dark code surfaces keep dark colours', async () => {
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  for (const name of ['CodeBlock', 'CodeEditor', 'OutputBlock']) {
    const start = ui.indexOf(`function ${name}(`);
    assert.ok(start >= 0, `${name} is not in src/ui.jsx`);
    const body = ui.slice(start, ui.indexOf('\n}\n', start));
    const themed = [...body.matchAll(/["'`\s](border-(?:line2?|ok|warn|run|bad|brand|brandhi)(?:\/\d+)?)(?=["'`\s])/g)].map((m) => m[1]);
    assert.deepEqual(themed, ['border-line2'], `${name} draws a theme-coloured line inside its dark surface`);
    assert.match(body, /CODE_SURFACE_LINE/, `${name} should draw its inner line with CODE_SURFACE_LINE`);
  }
  assert.match(ui, /const CODE_SURFACE_LINE = 'border-\[#24262f\]';/);
  assert.ok(generated('border-[#24262f]'), 'the code surface line colour is not generated');
});

// The browser draws native controls (checkboxes, date pickers, a select's
// list) from color-scheme, not from the palette: each theme has to declare its
// own, or the dark theme shows light ones, such as white checkboxes.
test('each theme declares its color-scheme for the native controls', () => {
  assert.match(css, /:root \{\s*color-scheme: dark;\s*\}/, 'the dark theme (the default) declares no color-scheme');
  assert.match(css, /html\.light \{\s*color-scheme: light;\s*\}/, 'the light theme declares no color-scheme');
});

// The custom properties a theme's rules declare, by the rules' exact selector.
const themeVars = (selector) => {
  const vars = {};
  postcss.parse(css).walkRules((rule) => {
    if (rule.selector === selector) rule.walkDecls(/^--/, (decl) => { vars[decl.prop] = decl.value; });
  });
  return vars;
};

// The elevated step is a fill inside a card or panel (a hover, the active
// item, a neutral pill, a skeleton, a track) and was also the surface of
// menus, lists and tooltips. Cards and panels are white on the light theme,
// where such a fill vanished: there it takes a grey step and a raised surface
// stays white. On the dark theme the two remain the one colour they were.
test('the light theme sets elevated fills apart from cards and keeps raised surfaces white', () => {
  const dark = themeVars(':root');
  const light = themeVars('html.light');
  assert.equal(dark['--raised'], 'var(--elevated)', 'on the dark theme a raised surface must keep the elevated colour');
  assert.notEqual(light['--elevated'], light['--card'], 'on the light theme an elevated fill is as white as a card');
  assert.notEqual(light['--elevated'], light['--panel'], 'on the light theme an elevated fill is as white as a panel');
  assert.equal(light['--raised'], light['--card'], 'on the light theme a raised surface must stay as white as a card');
  assert.ok(generated('bg-raised'), 'bg-raised is not generated');
});

// A menu, a list or a tooltip floats over cards and panels: an elevated fill
// would make it grey on the light theme, so it takes the raised colour.
test('floating surfaces use the raised colour, not the elevated fill', () => {
  const floating = (tokens) => tokens.some((t) => /^(?:absolute|fixed|z-\d+|shadow-(?:lg|xl|2xl))$/.test(t));
  const lists = [...sources, html].flatMap((source) =>
    [...source.matchAll(/["'`]([^"'`\n]*)["'`]/g)].map((m) => m[1].split(/\s+/).filter(Boolean)));
  const offenders = lists.filter((tokens) => tokens.includes('bg-elevated') && floating(tokens));
  assert.deepEqual(offenders.map((tokens) => tokens.join(' ')), [], 'a floating surface uses bg-elevated');
  assert.ok(lists.filter((tokens) => tokens.includes('bg-raised') && floating(tokens)).length >= 3,
    'expected the menu, the select list and the tooltip to use bg-raised');
});

// Toast notifications float over arbitrary page content: bg-elevated/95 stayed
// dormant, leaving them transparent with blurred text behind them.
test('toast notifications paint a solid raised surface without blur', async () => {
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  const start = ui.indexOf('function ToastProvider(');
  const body = ui.slice(start, ui.indexOf('\n}\n', start));
  assert.doesNotMatch(body, /bg-elevated\/95|backdrop-blur/);
  assert.match(body, /animate-slide-in[^"]*bg-raised/);
  assert.ok(!classTokens.has('bg-elevated/95'), 'bg-elevated/95 should no longer be used');
});

// Danger buttons keep their existing transparent rest look (bg-bad/15 stays
// dormant) and draw a solid red border on hover across both themes.
test('danger buttons draw a red border on hover', async () => {
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  assert.match(ui, /danger: 'bg-bad\/15 text-bad border border-bad\/30 hover:border-bad hover:bg-bad\/25'/);
  assert.ok(generated('hover:border-bad'), 'hover:border-bad is not generated');
});

test('elevated opacity hover utilities are generated for rows and navigation', () => {
  for (const name of ['hover:bg-elevated/30', 'hover:bg-elevated/40', 'hover:bg-elevated/50', 'hover:bg-elevated/60']) {
    assert.ok(classTokens.has(name), `${name} is no longer used`);
    assert.ok(generated(name), `${name} is not generated`);
  }
});

// A translucent hover replaces the fill it lands on, so on an element with a
// card fill of its own it shows the darker page through and dims the card on
// the dark theme. There those take the solid fill; the light theme keeps the
// translucent one, which reads well on white.
test('an element that rests on the card colour lights up on the dark theme', () => {
  const cards = [...sources, html].flatMap((source) => [...source.matchAll(/["'`]([^"'`\n]*)["'`]/g)].map((m) => m[1].split(/\s+/)))
    .filter((tokens) => tokens.includes('bg-card') && tokens.some((token) => token.startsWith('hover:bg-')));
  assert.ok(cards.length >= 5, 'expected the script, policy and suggestion cards, got ' + cards.length);
  assert.deepEqual(cards.filter((tokens) => tokens.some((token) => /^hover:bg-[a-z]+\//.test(token))).map((tokens) => tokens.join(' ')), [],
    'a card dims on hover on the dark theme');
  for (const opacity of [40, 50, 60]) {
    const name = `[.light_&]:hover:bg-elevated/${opacity}`;
    assert.ok(classTokens.has(name), `${name} is no longer used`);
    assert.ok(css.includes('.' + name.replace(/[^\w-]/g, '\\$&')), `${name} is not generated`);
  }
});

// The fleet tree's group rows (company, site, department) rest on the solid
// elevated fill. A device row that took the same one on hover would look like
// another group, so both tables that draw the tree use the lighter step.
test('a device under the pointer does not look like its site row', async () => {
  const read = (name) => readFile(path.join(root, 'src', name), 'utf8');
  assert.match(await read('fleet-tree.jsx'), /<tr data-fleet-group=\{node\.key\} className="bg-elevated /);
  for (const name of ['screens-devices.jsx', 'screens-patches.jsx']) {
    const row = /<tr key=\{entry\.key\} data-agent-id=[^\n]*?className="([^"]*)"/.exec(await read(name));
    assert.ok(row, `could not locate the device row of ${name}`);
    assert.deepEqual(row[1].split(/\s+/).filter((token) => /hover:bg-/.test(token)), ['hover:bg-elevated/50'], name);
  }
});

// Focus states draw a single flush 2 px blue ring from the palette's --run
// token, hiding the 1 px border so it does not render as two stacked bands.
test('focus and highlight rings use a single flush 70% blue line', async () => {
  for (const name of ['ring-brand/40', 'focus:ring-brand/25', 'focus-within:ring-brand/25', 'focus-visible:ring-brand/60']) {
    assert.ok(!classTokens.has(name), `${name} should no longer be used`);
  }
  for (const name of ['ring-run/70', 'focus:border-transparent', 'focus:ring-run/70', 'focus:ring-bad/70', 'focus-within:border-transparent', 'focus-within:ring-run/70', 'focus-visible:border-transparent', 'focus-visible:ring-run/70']) {
    assert.ok(generated(name), `${name} is not generated`);
  }
  // In Tailwind 4 .border-bad and .focus:ring-bad/70 sort before .border-line2
  // and .focus:ring-run/70, so Input must swap them out when aria-invalid is true.
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  assert.match(ui, /invalid \? 'border-bad focus:ring-bad\/70' : 'border-line2 focus:ring-run\/70'/);
  // Dark-theme :where(html:not(.light)) .border-warn/30 is emitted after
  // .border-transparent at the same specificity, so drop it while focused.
  const jobs = await readFile(path.join(root, 'src/screens-jobs.jsx'), 'utf8');
  assert.match(jobs, /isAwaiting && !focused && 'border-warn\/30'/);
});

test('header and chat composer use solid bg-panel and theme toggle has an aria-label', async () => {
  assert.ok(!classTokens.has('bg-panel/70'), 'bg-panel/70 should no longer be used');
  const app = await readFile(path.join(root, 'src/app.jsx'), 'utf8');
  assert.match(app, /onClick=\{onToggleTheme\} aria-label=/);
});

test('select filter grids in deploy and check modals have room for their labels', async () => {
  const devices = await readFile(path.join(root, 'src/screens-devices.jsx'), 'utf8');
  const deploy = devices.slice(devices.indexOf('function BulkDeployModal('), devices.indexOf('function DeviceRole('));
  assert.match(deploy, /width="max-w-5xl"/);
  assert.doesNotMatch(deploy, /\bgrid-cols-3\b/);
  assert.match(deploy, /<div className="flex flex-wrap sm:flex-nowrap gap-1\.5">\s*<div className="min-w-0 max-w-full"><Select compact value=\{companyF\}/);

  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  assert.match(ui, /compact \? 'h-8 pl-2\.5 pr-7 text-\[12px\]' : 'h-9 px-3 pr-8 text-\[13px\]'/);

  const rmm = await readFile(path.join(root, 'src/screens-rmm.jsx'), 'utf8');
  const checkStart = rmm.indexOf('function CheckEditor(');
  assert.ok(checkStart > 0);
  const checkModal = rmm.slice(checkStart, rmm.indexOf("t('checks.deletePrompt')", checkStart));
  assert.match(checkModal, /width="max-w-2xl"/);
  assert.match(checkModal, /grid-cols-2 sm:grid-cols-3 items-end gap-3/);

  for (const name of ['max-w-5xl', 'max-w-2xl', 'items-end', 'flex-wrap', 'sm:flex-nowrap', 'min-w-0', 'max-w-full', 'h-8', 'pl-2.5', 'pr-7', 'right-2', 'text-[12px]', 'left-0', 'right-0']) {
    assert.ok(generated(name), `${name} is not generated`);
  }
  assert.match(css, /\.max-w-\\\[calc\\\(100vw-2rem\\\)\\\]\s*\{/, 'max-w-[calc(100vw-2rem)] is not generated');
});

// A button rests on the raised colour, white on the light theme as it always
// was there; only an active or hovered one may take the grey elevated fill.
test('buttons rest on the raised colour, not the elevated fill', async () => {
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  assert.match(ui, /secondary: 'bg-raised /, 'the secondary (default) button should rest on bg-raised');
  // The classes a <button> always carries: its className string, or the first
  // string of its cx(...). Conditional ones (an active item) come later. An
  // arrow function in an earlier attribute (onClick={() => ...}) does not end
  // the tag.
  const resting = sources.flatMap((source) =>
    [...source.matchAll(/<button\b(?:=>|[^>])*?className=(?:"([^"]*)"|\{cx\('([^']*)')/g)].map((m) => m[1] ?? m[2]));
  assert.ok(resting.length > 90, 'expected to read the console\'s buttons, got ' + resting.length);
  assert.deepEqual(resting.filter((classes) => classes.split(/\s+/).includes('bg-elevated')), [],
    'a button rests on bg-elevated, grey on the light theme');
});

// The grey elevated fill is for what nothing else sets apart on the light
// theme's white cards. An element with a border all round (an icon box, a
// chip, a bordered pill, a chat bubble) shows by it, and stays white there as
// it always was, on the raised colour. A line on one side only, such as under
// a fleet tree group row, is a divider and does not count.
test('only fills without a border of their own use the elevated colour', () => {
  // A border all round: a width with no side, or a border colour with no side
  // width beside it (the width then sits in the cx(...) base string, as with
  // the class maps of pills and badges).
  const colour = /^border-(?:line2?|brand|brandhi|ok|warn|run|bad|ink|muted|faint|transparent|\[#[0-9a-f]+\])(?:\/[\d.]+)?$/;
  const allRound = (tokens) => tokens.some((t) => /^border(?:-[248])?$/.test(t))
    || (tokens.some((t) => colour.test(t)) && !tokens.some((t) => /^border-[trblxy](?:-[248])?$/.test(t)));
  const strings = (code) => [...code.matchAll(/["'`]([^"'`\n]*)["'`]/g)].map((m) => m[1].split(/\s+/).filter(Boolean));
  const lists = [...sources, html].flatMap(strings);
  const elevated = lists.filter((tokens) => tokens.includes('bg-elevated'));
  assert.ok(elevated.length >= 5, 'expected borderless fills (active items, pills, skeletons) on bg-elevated');
  assert.deepEqual(elevated.filter(allRound).map((tokens) => tokens.join(' ')), [],
    'a bordered element uses bg-elevated, grey on the light theme; use bg-raised');
  // The same within one cx(...): a border in one string, the fill in another.
  const calls = sources.flatMap((source) => [...source.matchAll(/\bcx\(/g)].map((m) => {
    let depth = 0, i = m.index + 2;
    do { depth += source[i] === '(' ? 1 : source[i] === ')' ? -1 : 0; i++; } while (depth > 0 && i < source.length);
    return source.slice(m.index, i);
  }));
  assert.ok(calls.length > 100, 'expected to read the console\'s cx(...) calls');
  const mixed = calls.filter((call) => {
    const parts = strings(call);
    return parts.some((tokens) => tokens.includes('bg-elevated')) && parts.some((tokens) => allRound(tokens) && !tokens.includes('bg-raised'));
  });
  assert.deepEqual(mixed, [], 'a cx(...) gives a bordered element the elevated fill');
});

// The scrollbar's hover colour was the dark theme's, fixed in the rule: on the
// light theme the thumb went from light grey to charcoal under the pointer.
test('the scrollbar takes its colours from the theme', () => {
  postcss.parse(css).walkRules((rule) => {
    if (!/::-webkit-scrollbar|\.scroll-area/.test(rule.selector)) return;
    rule.walkDecls(/^(?:background|background-color|scrollbar-color)$/, (decl) => {
      assert.doesNotMatch(decl.value, /#[0-9a-f]{3,8}\b|rgba?\(/i, `"${rule.selector}" fixes a colour: ${decl.value}`);
    });
  });
  assert.ok(themeVars(':root')['--thumbhover'] && themeVars('html.light')['--thumbhover'], 'each theme needs its own --thumbhover');
});

// A row that hovers with a faint white overlay (hover:bg-white/[0.02]) shows
// nothing on the light theme's white cards, so it adds an elevated hover for
// that theme alone. The code surfaces are dark in both themes and keep only
// the overlay.
test('hovers the light theme would hide also hover there', async () => {
  const lightHover = '[.light_&]:hover:bg-elevated';
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  const codeSurfaces = ['CodeBlock', 'CodeEditor', 'OutputBlock'].map((name) => {
    const start = ui.indexOf(`function ${name}(`);
    return ui.slice(start, ui.indexOf('\n}\n', start));
  });
  const outside = [...sources.map((source) => (source === ui ? codeSurfaces.reduce((s, body) => s.replace(body, ''), source) : source)), html];
  // Each class string, with the cx(...) call around it: a hover in one branch
  // of a condition can take its light twin from the call's base string.
  const units = outside.flatMap((source) => {
    const calls = [...source.matchAll(/\bcx\(/g)].map((m) => {
      let depth = 0, i = m.index + 2;
      do { depth += source[i] === '(' ? 1 : source[i] === ')' ? -1 : 0; i++; } while (depth > 0 && i < source.length);
      return [m.index, i];
    });
    return [...source.matchAll(/["'`]([^"'`\n]*)["'`]/g)].map((m) => {
      const call = calls.find(([from, to]) => from < m.index && m.index < to);
      return { tokens: m[1].split(/\s+/).filter(Boolean), scope: call ? source.slice(...call) : m[1] };
    });
  });
  // A white overlay shows only on the dark theme's cards, and the card and
  // page colours are white, or nearly, inside the light theme's white menus
  // and lists. A bordered button shows its hover on its border instead.
  const hidden = (tokens) => tokens.some((t) => /^hover:bg-white\//.test(t))
    || (tokens.some((t) => /^hover:bg-(?:card|app)$/.test(t)) && !tokens.includes('border'));
  const hovers = units.filter(({ tokens }) => hidden(tokens));
  assert.ok(hovers.length >= 6, 'expected the table rows, the menu items and the select options');
  assert.deepEqual(hovers.filter(({ scope }) => !scope.split(/[\s'"`]+/).includes(lightHover)).map(({ tokens }) => tokens.join(' ')), [],
    `a hover the light theme hides lacks ${lightHover}`);
  assert.match(css, /\.light \.\\\[\\\.light_\\&\\\]\\:hover\\:bg-elevated:hover(?:, [^{]*)? \{\s*background-color: var\(--color-elevated\);/,
    'the light-theme hover must be scoped to .light');
});

// A sticky table header needs a generated solid background and an inset bottom
// divider: a dormant opacity class such as bg-elevated/95 emits no CSS, leaving
// the header transparent with scrolling rows blurring through it in both themes,
// and border-b on <th> scrolls away under border-collapse.
test('sticky table headers paint a solid background and sticky divider', () => {
  const divider = '[&_th]:shadow-[inset_0_-1px_0_var(--line)]';
  const headers = sources.flatMap((source) =>
    [...source.matchAll(/<thead\b[^>]*\bclassName="([^"]*)"/g)].map((m) => m[1].split(/\s+/).filter(Boolean)));
  const sticky = headers.filter((tokens) => tokens.includes('sticky'));
  assert.ok(sticky.length >= 3, 'expected the reports and patches sticky table headers');
  for (const tokens of sticky) {
    const bg = tokens.find((t) => /^bg-[a-z0-9-]+$/.test(t));
    assert.ok(bg && generated(bg), `sticky <thead> lacks a generated solid background: ${tokens.join(' ')}`);
    assert.ok(!tokens.some((t) => /^backdrop-blur/.test(t)), `sticky <thead> should not blur rows behind it: ${tokens.join(' ')}`);
    assert.ok(tokens.includes(divider), `sticky <thead> lacks ${divider}: ${tokens.join(' ')}`);
  }
  const selector = '.' + divider.replace(/[^\w-]/g, (c) => '\\' + c) + ' th';
  let rule;
  postcss.parse(css).walkRules((r) => { if (r.selector === selector) rule = r; });
  assert.ok(rule, 'the sticky header divider rule is not generated');
  assert.equal(rule.nodes.find((n) => n.prop === '--tw-shadow')?.value, 'inset 0 -1px 0 var(--tw-shadow-color, var(--line))');
});

// WCAG 2 contrast, read from the compiled palette: Lightning CSS writes its
// colours as 3, 6 or 8 digit hex (the last pair an alpha).
const parseColour = (value) => {
  const hex = value.match(/^#([0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/i);
  if (hex) {
    const digits = hex[1].length <= 4 ? [...hex[1]].map((c) => c + c).join('') : hex[1];
    const [r, g, b, a = 255] = digits.match(/../g).map((pair) => parseInt(pair, 16));
    return { rgb: [r, g, b], alpha: a / 255 };
  }
  const fn = value.match(/^rgba?\(\s*(\d+)[\s,]+(\d+)[\s,]+(\d+)(?:\s*[,/]\s*([\d.]+))?\s*\)$/);
  assert.ok(fn, `cannot read the colour ${value}`);
  return { rgb: fn.slice(1, 4).map(Number), alpha: fn[4] === undefined ? 1 : Number(fn[4]) };
};
const over = (top, ground) => top.rgb.map((v, i) => v * top.alpha + ground[i] * (1 - top.alpha));
const luminance = (rgb) => {
  const [r, g, b] = rgb.map((v) => { const c = v / 255; return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a, b) => { const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x); return (hi + 0.05) / (lo + 0.05); };

// Status text (text-ok, text-warn, ...) has to stay readable on the light
// theme: 4.5:1, WCAG AA for small text, on a card, on the page, on an elevated
// fill and inside its own soft pill, on a card or on the page.
test('status colours are readable on the light theme', () => {
  const light = themeVars('html.light');
  const solid = (name) => parseColour(light[name]).rgb;
  for (const tone of ['ok', 'warn', 'run', 'bad']) {
    const text = solid(`--${tone}`);
    const soft = parseColour(light[`--${tone}soft`]);
    const grounds = {
      'on a card': solid('--card'), 'on the page': solid('--app'), 'on an elevated fill': solid('--elevated'),
      'in its pill on a card': over(soft, solid('--card')), 'in its pill on the page': over(soft, solid('--app')),
    };
    for (const [where, ground] of Object.entries(grounds)) {
      const ratio = contrast(text, ground);
      assert.ok(ratio >= 4.5, `text-${tone} is ${ratio.toFixed(2)}:1 ${where} on the light theme`);
    }
  }
});

// The success button sets its text on a solid ok fill: dark on the dark
// theme's light green, white on the light theme's darker one.
test('the success button text is readable on its fill in both themes', async () => {
  const dark = themeVars(':root');
  for (const [theme, vars] of [['dark', dark], ['light', { ...dark, ...themeVars('html.light') }]]) {
    const ratio = contrast(parseColour(vars['--onok']).rgb, parseColour(vars['--ok']).rgb);
    assert.ok(ratio >= 4.5, `the success button text is ${ratio.toFixed(2)}:1 on its fill on the ${theme} theme`);
  }
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  assert.match(ui, /success: 'bg-ok text-onok /, 'the success button should take its text colour from --onok');
  assert.ok(generated('text-onok'), 'text-onok is not generated');
});

// The code surfaces are dark in both themes, so status text inside one takes
// the dark palette's colours: the light theme's own are dim on them.
test('status text inside the always-dark code surfaces keeps the dark palette', async () => {
  const ui = await readFile(path.join(root, 'src/ui.jsx'), 'utf8');
  for (const name of ['CodeBlock', 'CodeEditor', 'OutputBlock']) {
    const start = ui.indexOf(`function ${name}(`);
    const body = ui.slice(start, ui.indexOf('\n}\n', start));
    const themed = [...body.matchAll(/["'`\s]((?:[a-z-]+:)*text-(?:ok|warn|run|bad))(?=["'`\s])/g)].map((m) => m[1]);
    assert.deepEqual(themed, [], `${name} sets theme status text on its dark surface`);
  }
  const [, ok, warn, bad] = ui.match(/const CODE_SURFACE_TEXT = \{ ok: 'text-\[(#[0-9a-f]{6})\]', warn: 'text-\[(#[0-9a-f]{6})\]', bad: 'text-\[(#[0-9a-f]{6})\]' \};/) || [];
  assert.ok(ok, 'CODE_SURFACE_TEXT is missing from src/ui.jsx');
  const dark = themeVars(':root');
  assert.deepEqual([ok, warn, bad], [dark['--ok'], dark['--warn'], dark['--bad']], 'CODE_SURFACE_TEXT must match the dark palette');
  for (const hex of [ok, warn, bad]) assert.ok(generated(`text-[${hex}]`), `text-[${hex}] is not generated`);
});

// Tailwind 4 spaces children with :where(> :not(:last-child)) and no
// specificity; the console keeps Tailwind 3's rule for every stack it uses.
test('every space-y and divide class in use keeps Tailwind 3 semantics', () => {
  const stacks = [...classTokens].filter((name) => /^(?:[a-z]+:)?(?:space-[xy]|divide)(?:-|$)/.test(name));
  assert.ok(stacks.length > 5, 'expected the console to use stacks');
  for (const name of stacks) {
    const v3 = '.' + escape(name) + ' > :not([hidden]) ~ :not([hidden])';
    assert.ok(css.includes(v3), `${name} has no Tailwind 3 rule in src/styles.css ("Tailwind 3 stacks")`);
    assert.ok(!css.includes(':where(.' + escape(name) + ' > :not(:last-child))'), `${name} is also generated with Tailwind 4's selector`);
  }
});

test('Tailwind 3 defaults the console relied on are kept', () => {
  assert.match(css, /border-color: #e5e7eb/, 'bare borders keep the gray-200 default');
  assert.match(css, /var\(--tw-ring-color, ?#3b82f680\)/, 'rings without a colour keep blue-500 at 50%');
  assert.match(css, /input::placeholder, textarea::placeholder \{\s*color: #9ca3af;/);
  assert.match(css, /td, th, option \{\s*padding: revert-layer;/, 'table cells keep the browser padding');
  // The skeleton sweep sits at -translate-x-full; its keyframes must animate the
  // same property or the sweep stops halfway.
  assert.match(css, /@keyframes shimmer \{\s*100% \{\s*translate: 100%;/);
});

// The console's own rules must not beat every utility: in Tailwind 3 an input
// with a utility font kept it over `textarea, input { font-family: inherit }`.
test('the console rules sit in the utilities layer, after the utilities', () => {
  const layered = styles.slice(styles.lastIndexOf('@layer utilities {'));
  assert.match(layered, /textarea, input \{ font-family: inherit; \}/);
  assert.match(layered, /:root \{/);
});

// Tailwind 4 kept some Tailwind 3 names with another meaning (shadow-sm is now
// the old bare shadow, rounded-sm the old bare rounded...), and the upgrade
// renamed every use. A class copied from a Tailwind 3 snippet would silently
// render differently, so the names that changed meaning or vanished stay out.
test('no Tailwind 3 utility name whose meaning changed comes back', () => {
  const renamed = { rounded: 'rounded-sm', shadow: 'shadow-sm', 'outline-none': 'outline-hidden', 'backdrop-blur': 'backdrop-blur-sm' };
  const found = [];
  for (const source of [...sources, html]) {
    for (const m of source.matchAll(/["'`]([^"'`\n]*)["'`]/g)) {
      const tokens = m[1].split(/\s+/).filter(Boolean);
      if (tokens.length < 2) continue; // a class list, not a word such as an event name
      for (const token of tokens) {
        const name = token.split(':').at(-1).replace(/^!/, '');
        if (Object.hasOwn(renamed, name)) found.push(`${token} (use ${renamed[name]})`);
      }
    }
  }
  assert.deepEqual(found, []);
});

// The build and the image compile the stylesheet the way these tests do.
test('the build and the image use the Tailwind 4 pipeline', async () => {
  const build = await readFile(path.join(root, 'scripts/build.mjs'), 'utf8');
  const dockerfile = await readFile(path.join(root, '..', 'Dockerfile'), 'utf8');
  const pkg = JSON.parse(await readFile(path.join(root, 'package.json'), 'utf8'));
  assert.match(build, /from '@tailwindcss\/postcss'/);
  assert.match(build, /tailwindcss\(\{[^}]*optimize: true/, 'Lightning CSS has to flatten nesting and prefix for the browser floor');
  assert.doesNotMatch(build, /from 'autoprefixer'|tailwind\.config\.cjs/, 'no Tailwind 3 config or autoprefixer in the build');
  assert.doesNotMatch(dockerfile, /tailwind\.config/);
  assert.match(pkg.devDependencies.tailwindcss, /^4\.\d+\.\d+$/, 'tailwindcss is pinned to an exact 4.x');
  assert.equal(pkg.devDependencies['@tailwindcss/postcss'], pkg.devDependencies.tailwindcss, 'the PostCSS plugin matches the engine');
  assert.equal(pkg.devDependencies.autoprefixer, undefined);
  assert.equal(pkg.dependencies.tailwindcss, undefined, 'Tailwind is build-time only');
});
