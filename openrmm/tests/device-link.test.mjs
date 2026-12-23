import assert from 'node:assert/strict';
import { readdir, readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';

const source = await readFile(new URL('../src/app.jsx', import.meta.url), 'utf8');
const functionSource = (name) => {
  const match = source.match(new RegExp(`function ${name}\\([\\s\\S]*?\\n\\}`, 'm'));
  assert.ok(match, `${name} is present`);
  return match[0];
};
const key = 'rmm-pending-device-link';
const validId = 'abcdef01-2345-4678-9abc-def012345678';
const sandbox = { URL, URLSearchParams };
vm.createContext(sandbox);
vm.runInContext([`const DEVICE_LINK_KEY = '${key}';`, functionSource('validDeviceLink'), functionSource('savePendingDeviceLink'), functionSource('deviceLinkRoute'), functionSource('removeDeviceLink')].join('\n'), sandbox);

function browser(search, href = `https://console.invalid${search}`) {
  const values = new Map();
  return {
    location: { search, href, hash: new URL(href).hash },
    sessionStorage: { setItem: (k, v) => values.set(k, v), getItem: (k) => values.get(k), removeItem: (k) => values.delete(k) },
    values,
    // Like the browser, refuse an address on another origin.
    history: { replaceState(_state, _title, url) {
      const next = new URL(url, href);
      if (next.origin !== new URL(href).origin) throw new Error(`SecurityError: ${next.href}`);
      this.url = next.pathname + next.search + next.hash;
    } },
  };
}

test('a valid UUID link opens the device route and normalizes its id', () => {
  assert.deepEqual(JSON.parse(JSON.stringify(sandbox.deviceLinkRoute(`?device=${validId.toUpperCase()}`, null))), {
    name: 'devices', params: { deviceId: validId },
  });
});

test('saving a valid device link lowercases it in session storage', () => {
  const b = browser(`?device=${validId.toUpperCase()}`);
  sandbox.savePendingDeviceLink(b);
  assert.equal(b.sessionStorage.getItem(key), validId);
});

test('an invalid device URL clears an older pending id', () => {
  const b = browser('?device=not-a-uuid');
  b.sessionStorage.setItem(key, validId);
  sandbox.savePendingDeviceLink(b);
  assert.equal(b.sessionStorage.getItem(key), undefined);
  assert.equal(sandbox.deviceLinkRoute(b.location.search, b.sessionStorage).name, 'dashboard');
});

test('only an exact UUID is a device link', () => {
  const rejected = [`${validId}/remote`, `${validId}/../../jobs`, `../${validId}`, `${validId}?x=1`, `${validId}#x`, `{${validId}}`,
    ` ${validId}`, `${validId} `, `${validId}\n`, `x\n${validId}`, `${validId}\0`, `${validId}0`, validId.slice(1), validId.replaceAll('-', ''),
    validId.replace('a', 'g'), validId.replace('a', '\uff41'), '', '<img src=x>', 'javascript:alert(1)'];
  for (const value of rejected) {
    const b = browser(`?device=${encodeURIComponent(value)}`);
    sandbox.savePendingDeviceLink(b);
    assert.equal(b.values.size, 0, `${JSON.stringify(value)} is not stored`);
    assert.equal(sandbox.deviceLinkRoute(b.location.search, b.sessionStorage).name, 'dashboard', `${JSON.stringify(value)} opens no device`);
  }
  // Only the first value counts, so a second one cannot replace it.
  assert.equal(sandbox.deviceLinkRoute(`?device=x&device=${validId}`, null).name, 'dashboard');
  assert.equal(sandbox.deviceLinkRoute(`?device=${validId}&device=x`, null).params.deviceId, validId);
});

test('reset and verify-email URLs clear an older pending device id', () => {
  for (const search of ['?reset=reset-token&device=' + validId, '?verify-email=verify-token&device=' + validId]) {
    const b = browser(search);
    b.sessionStorage.setItem(key, validId);
    sandbox.savePendingDeviceLink(b);
    assert.equal(b.sessionStorage.getItem(key), undefined, search);
  }
});

test('removing the link keeps other query parameters, the pathname, and the hash', () => {
  const b = browser(`?keep=yes&device=${validId}#device-panel`, `https://console.invalid/base/?keep=yes&device=${validId}#device-panel`);
  b.location.pathname = '/base/';
  b.location.hash = '#device-panel';
  sandbox.removeDeviceLink(b);
  assert.equal(b.history.url, '/base/?keep=yes#device-panel');
});

test('removing the link accepts a path that looks like another host', () => {
  const b = browser(`?device=${validId}`, `https://console.invalid//other.invalid/?device=${validId}`);
  sandbox.removeDeviceLink(b);
  assert.equal(b.history.url, '//other.invalid/');
});

test('an empty account link still wins over the device', () => {
  for (const name of ['reset', 'verify-email']) assert.equal(sandbox.deviceLinkRoute(`?${name}=&device=${validId}`, null).name, 'dashboard', name);
});

test('a copied link outlives only the way back from the provider', () => {
  const kept = (search, hash) => {
    const b = browser(search, `https://console.invalid/${search}${hash}`);
    b.sessionStorage.setItem(key, validId);
    sandbox.savePendingDeviceLink(b);
    return b.values.has(key);
  };
  assert.equal(kept('', '#sso_error=sso_denied'), true, 'a refused sign-in can be tried again');
  assert.equal(kept('', '#sso_code=code'), true);
  assert.equal(kept('', ''), false, 'opening the console again drops an abandoned link');
  assert.equal(kept('?keep=yes', '#other'), false);
  assert.equal(kept('?device=x', '#sso_code=code'), false);
  assert.equal(kept('?reset=token', '#sso_error=sso_denied'), false);
});

// A path can start with "//", which replaceState reads as another host and
// refuses with an exception: the page would be left blank.
test('no screen rewrites the address from its path alone', async () => {
  const dir = new URL('../src/', import.meta.url);
  for (const name of (await readdir(dir)).filter((file) => file.endsWith('.jsx'))) {
    const calls = (await readFile(new URL(name, dir), 'utf8')).match(/replaceState\([^\n]*/g) || [];
    for (const call of calls) assert.doesNotMatch(call, /pathname/, `${name}: ${call}`);
  }
});

test('the use-another-account handler clears the link from the tab and the address', () => {
  const b = browser(`?keep=yes&device=${validId}`, `https://console.invalid/?keep=yes&device=${validId}`);
  b.sessionStorage.setItem(key, validId);
  const handler = source.match(/const anotherAccount = \(\) => \{[^\n]+\}/)?.[0];
  assert.ok(handler, 'anotherAccount handler is present');
  const context = { URL, window: b, sessionStorage: b.sessionStorage, setStep() {}, setPassword() {}, setCode() {}, setNeed2fa() {}, setErr() {} };
  vm.runInNewContext(`const DEVICE_LINK_KEY = '${key}'; ${functionSource('removeDeviceLink')}; ${handler}; anotherAccount();`, context);
  assert.equal(b.sessionStorage.getItem(key), undefined);
  assert.equal(b.history.url, '/?keep=yes');
});

test('the auth-expired handler clears a pending id', () => {
  const b = browser('');
  b.sessionStorage.setItem(key, validId);
  const handler = source.match(/const expired = \(\) => \{[^\n]+\}/)?.[0];
  assert.ok(handler, 'auth-expired handler is present');
  vm.runInNewContext(`const DEVICE_LINK_KEY = '${key}'; ${handler}; expired();`, { window: b, setAuth() {} });
  assert.equal(b.sessionStorage.getItem(key), undefined);
});
