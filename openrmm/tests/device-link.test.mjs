import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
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
    location: { search, href },
    sessionStorage: { setItem: (k, v) => values.set(k, v), getItem: (k) => values.get(k), removeItem: (k) => values.delete(k) },
    values,
    history: { replaceState(_state, _title, url) { this.url = url; } },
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

test('the use-another-account handler clears a pending id', () => {
  const b = browser('');
  b.sessionStorage.setItem(key, validId);
  const handler = source.match(/const anotherAccount = \(\) => \{[^\n]+\}/)?.[0];
  assert.ok(handler, 'anotherAccount handler is present');
  const context = { sessionStorage: b.sessionStorage, setStep() {}, setPassword() {}, setCode() {}, setNeed2fa() {}, setErr() {} };
  vm.runInNewContext(`const DEVICE_LINK_KEY = '${key}'; ${handler}; anotherAccount();`, context);
  assert.equal(b.sessionStorage.getItem(key), undefined);
});

test('the auth-expired handler clears a pending id', () => {
  const b = browser('');
  b.sessionStorage.setItem(key, validId);
  const handler = source.match(/const expired = \(\) => \{[^\n]+\}/)?.[0];
  assert.ok(handler, 'auth-expired handler is present');
  vm.runInNewContext(`const DEVICE_LINK_KEY = '${key}'; ${handler}; expired();`, { window: b, setAuth() {} });
  assert.equal(b.sessionStorage.getItem(key), undefined);
});
