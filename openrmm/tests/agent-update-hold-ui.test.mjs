import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// A sandboxed script for a device whose agent predates execution_mode is held,
// not failed. The server marks such a job with requires_agent_version and the
// console says so on the card, next to the job, instead of leaving a pending job
// that looks stuck.
const ui = await readFile(new URL('../src/ui.jsx', import.meta.url), 'utf8');
const jobs = await readFile(new URL('../src/screens-jobs.jsx', import.meta.url), 'utf8');

function notice() {
  const start = ui.indexOf('function AgentUpdateNotice(');
  const end = ui.indexOf('// ExecutionModeField picks the tier.', start);
  const { code } = transformSync(ui.slice(start, end), { loader: 'jsx' });
  const sandbox = {
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children }) },
    cx: (...a) => a.filter(Boolean).join(' '),
    Icon: 'Icon',
    t: (key, vars) => `${key}${vars ? JSON.stringify(vars) : ''}`,
  };
  vm.createContext(sandbox);
  vm.runInContext(code, sandbox);
  return sandbox.AgentUpdateNotice;
}

test('the notice names the version the agent must reach, for one job and for a batch', () => {
  const AgentUpdateNotice = notice();
  const one = JSON.stringify(AgentUpdateNotice({ version: '0.15.0' }));
  assert.match(one, /execmode\.updateAgent\{\\"version\\":\\"0\.15\.0\\"\}/);
  const many = JSON.stringify(AgentUpdateNotice({ version: '0.15.0', count: 3 }));
  assert.match(many, /execmode\.updateAgentBatch\{\\"version\\":\\"0\.15\.0\\",\\"n\\":3\}/);
});

test('a job that is not held shows nothing: the notice would be noise on the common case', () => {
  const AgentUpdateNotice = notice();
  assert.equal(AgentUpdateNotice({ version: undefined }), null);
  assert.equal(AgentUpdateNotice({ version: '' }), null);
  assert.equal(AgentUpdateNotice({}), null);
});

test('the job card and the batch card show it on the card, outside the expander', () => {
  assert.match(jobs, /<AgentUpdateNotice version=\{job\.requires_agent_version\}/);
  assert.match(jobs, /<AgentUpdateNotice version=\{jobs\.find\(\(j\) => j\.requires_agent_version\)\?\.requires_agent_version\} count=\{jobs\.filter\(\(j\) => j\.requires_agent_version\)\.length\}/);
  const single = jobs.indexOf('<AgentUpdateNotice version={job.requires_agent_version}');
  const expander = jobs.indexOf('{open && (', jobs.indexOf('function JobCard'));
  assert.ok(single > 0 && single < expander, 'the single-job notice sits above the expanded section');
});

test('it is exported with the other execution-mode components', () => {
  assert.match(ui, /ExecutionModeNotice, AgentUpdateNotice, ExecutionModeField/);
});
