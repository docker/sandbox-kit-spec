import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, writeFile, rm, readFile, symlink, stat } from 'node:fs/promises';
import { execFileSync, spawnSync } from 'node:child_process';
import { join, dirname } from 'node:path';
import { tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';
import { readInstalled, makeConfig } from './discover.mjs';
import { validateConfig } from 'ahp-acp-gateway/dist/src/config.js';

const here = dirname(fileURLToPath(import.meta.url));
const helper = join(here, 'discover.mjs');
const acp = config => ({ type: 'com.docker.sandbox/acp@1', optional: true, config });
const base = { agent: 'claude', command: ['claude-agent-acp'] };
async function fixtures(t, documents) {
  const root = await mkdtemp(join(tmpdir(), 'ahp-discovery-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  for (const [name, doc] of Object.entries(documents)) {
    await mkdir(join(root, name));
    await writeFile(join(root, name, 'kit.yaml'), typeof doc === 'string' ? doc : JSON.stringify(doc));
  }
  return root;
}

test('composed provides, publication wrappers and aliases preserve one canonical launch', async t => {
  const root = await fixtures(t, {
    // Published workloads carry derived packages beside the agent provide.
    // Those unrelated namespaces cannot make an otherwise valid ACP vanish.
    workload: { provides: ['claude@2.1.0', 'deb/bash@5.2', 'apk/busybox@1.2', 'com.docker.library/libstdc++@6', 'com.docker.kit.cmd/bash'] },
    adapter: `capabilities:\n  - type: com.docker.sandbox/acp@1\n    config: &launch\n      agent: claude\n      command: [claude-agent-acp]\n      env: {Z: last, A: first}\n  - type: ignored/type@1\n    config: *launch\n`,
    set: { capabilities: [{ group: { optional: true, capabilities: [acp({
      agent: 'com.docker.kit/claude', command: ['claude-agent-acp'], env: { A: 'first', Z: 'last' }, protocolVersion: 1,
    })] } }] },
  });
  const result = await readInstalled(root);
  assert.equal(result.launches.length, 1);
  assert.equal(result.launches[0].agent, 'com.docker.kit/claude');
  assert.equal(result.launches[0].sources.length, 2);
  assert.equal(result.skipped.length, 0);
});

test('YAML merge keys preserve ACP capabilities, config overrides and environment values', async t => {
  const root = await fixtures(t, { adapter: `
provides: [claude, codex]
capabilities:
  - &launch
    type: com.docker.sandbox/acp@1
    config: &config
      agent: claude
      command: [claude-agent-acp]
      env: &env {SHARED: inherited, OVERRIDE: original}
  - <<: *launch
    config:
      <<: *config
      agent: codex
      command: [codex-acp]
      env:
        <<: *env
        OVERRIDE: replaced
` });
  const { launches, skipped } = await readInstalled(root);
  assert.deepEqual(launches.map(launch => launch.agent), ['com.docker.kit/claude', 'com.docker.kit/codex']);
  assert.deepEqual(launches[1].argv, ['codex-acp']);
  assert.deepEqual(launches[1].env, { OVERRIDE: 'replaced', SHARED: 'inherited' });
  assert.deepEqual(skipped, []);
});

test('null optional lists in unrelated mixins do not prevent discovering installed agents', async t => {
  const root = await fixtures(t, {
    empty: 'provides:\ncapabilities:\n',
    emptyProvides: 'provides: null\n',
    emptyCapabilities: 'capabilities: null\n',
    workload: { provides: ['claude'] },
    adapter: { capabilities: [acp(base)] },
  });
  const { launches, skipped } = await readInstalled(root);
  assert.deepEqual(launches.map(launch => launch.agent), ['com.docker.kit/claude']);
  assert.deepEqual(skipped, []);
});

test('provide whitespace normalizes like the spec reader before version parsing', async t => {
  for (const provide of ['claude ', ' claude@1.2.3', ' com.docker.kit/claude@1.2.3 \t']) {
    const root = await fixtures(t, {
      workload: { provides: [provide] }, adapter: { capabilities: [acp(base)] },
    });
    const { launches, skipped } = await readInstalled(root);
    assert.deepEqual(launches.map(launch => launch.agent), ['com.docker.kit/claude'], provide);
    assert.deepEqual(skipped, []);
  }
});

test('metadata uncertainty is diagnostic and unrelated placeholders do not hide concrete ACP', async t => {
  const root = await fixtures(t, {
    workload: { provides: ['claude', '${{ kit.args.agent }}@1'] },
    adapter: { capabilities: [acp(base),
      acp({ agent: 'codex', command: '${{ kit.args.command }}' }),
      { type: 'ignored/type@1', config: { value: '${{ kit.env.UNKNOWN }}' } },
      { group: { optional: true, capabilities: [acp({ agent: 'other', command: ['other'] }), { type: 'ignored/type@1' }] } },
      acp({ agent: 'absent', command: ['absent'] }),
      acp({ agent: 'future', command: ['future'], protocolVersion: 2 }),
    ] },
    future: { provides: ['future'] },
  });
  const result = await readInstalled(root);
  assert.deepEqual(result.launches.map(launch => launch.agent), ['com.docker.kit/claude']);
  assert.deepEqual(result.skipped.map(item => item.reason).sort(), [
    'unresolved provide', 'ACP config contains unresolved kit arguments or environment',
    'ACP belongs to a coupled capability group', 'agent is absent from composed provides',
    'ACP protocol 2 is unsupported; gateway supports 1',
  ].sort());
});

test('string commands use sh -c and compare equal to the same explicit argv', async t => {
  const root = await fixtures(t, {
    one: { provides: ['claude'], capabilities: [acp({ agent: 'claude', command: 'exec agent "$HOME"' })] },
    two: { capabilities: [acp({ agent: 'claude', command: ['sh', '-c', 'exec agent "$HOME"'], env: {} })] },
  });
  const { launches } = await readInstalled(root);
  assert.deepEqual(launches[0].argv, ['sh', '-c', 'exec agent "$HOME"']);
  assert.equal(launches[0].sources.length, 2);
});

test('conflicts are errors before unsupported protocol or provides filtering', async t => {
  for (const config of [{ ...base, command: ['different'] }, { ...base, protocolVersion: 2 }]) {
    const root = await fixtures(t, {
      one: { capabilities: [acp(base)] }, two: { capabilities: [acp(config)] },
    });
    await assert.rejects(readInstalled(root), error => /conflicting ACP declarations/.test(error.message) &&
      error.message.includes('one/kit.yaml') && error.message.includes('two/kit.yaml'));
  }
});

test('malformed ACP configs fail at their source instead of silently disappearing', async t => {
  for (const invalid of [null, {}, { ...base, agent: 'claude@1' }, { ...base, agent: 'Com.Example/claude' },
    { ...base, command: [] }, { ...base, command: '  ' }, { ...base, command: [''] },
    { ...base, command: ['ok', null] }, { ...base, command: ['ok', '\0'] },
    { ...base, env: null }, { ...base, env: { BAD: 1 } }, { ...base, env: { 'BAD-NAME': 'x' } },
    { ...base, env: { KEY: '\0' } }, { ...base, protocolVersion: null },
    { ...base, protocolVersion: 0 }, { ...base, unknown: true },
    { ...base, command: '${{ kit.args.command }}', env: { KEY: null } },
  ]) {
    const root = await fixtures(t, { broken: { provides: ['claude'], capabilities: [acp(invalid)] } });
    await assert.rejects(readInstalled(root), /broken\/kit.yaml:capabilities\[0\]:/);
  }
});

test('duplicate YAML keys and cyclic aliases fail with the descriptor pathname', async t => {
  for (const yaml of ['provides: [claude]\nprovides: [codex]\n', 'capabilities: &loop [*loop]\n']) {
    const root = await fixtures(t, { invalid: yaml });
    await assert.rejects(readInstalled(root), /invalid\/kit.yaml/);
  }
});

test('malformed YAML diagnostics never print credential or command source excerpts', async t => {
  for (const config of [
    '      env:\n        API_KEY: secret-first-value\n        API_KEY: secret-second-value\n',
    '      command: [agent, secret-command-first]\n      command: [agent, secret-command-second]\n',
    '      command: [agent, secret-unclosed-command\n',
  ]) {
    const root = await fixtures(t, { broken: `provides: [claude]\ncapabilities:\n  - type: com.docker.sandbox/acp@1\n    config:\n      agent: claude\n${config}` });
    const result = spawnSync(process.execPath, [helper, 'prepare', '--kit-root', root], { encoding: 'utf8' });
    assert.equal(result.status, 1);
    assert.match(result.stderr, /broken\/kit.yaml: invalid YAML/);
    assert.ok(!result.stderr.includes('secret-'), result.stderr);
    assert.equal(result.stdout, '');
  }
});

test('config disables every installed built-in and uses isolated provider IDs', async t => {
  const root = await fixtures(t, { adapter: { provides: ['claude'], capabilities: [acp(base)] } });
  const discovery = await readInstalled(root);
  const defaults = JSON.parse(await readFile(join(here, '../node_modules/ahp-acp-gateway/ahp-acp-gateway.default.json'), 'utf8'));
  for (const exposure of ['loopback', 'tls-proxy']) {
    const config = validateConfig(makeConfig(discovery, defaults, { exposure, token: 'test-secret', stateDir: '/state', workspace: '/work', port: 8765 }));
    assert.equal(config.providers.length, 1);
    assert.equal(config.providers[0].command, 'claude-agent-acp');
    assert.deepEqual(config.providers[0].args, []);
    assert.deepEqual(config.providers[0].env, {});
    assert.equal(config.providers[0].cwd, '/work');
    assert.equal(config.listener.host, exposure === 'loopback' ? '127.0.0.1' : '0.0.0.0');
    assert.equal(config.listener.tlsTerminated, exposure === 'tls-proxy');
    assert.equal(config.listener.allowAnyOrigin, false);
  }
});

test('diagnostic commands omit secrets and startup refuses empty metadata or linked tokens', async t => {
  const root = await fixtures(t, { adapter: { provides: ['claude'], capabilities: [acp({
    ...base, command: ['agent', 'secret-argument'], env: { API_KEY: 'secret-env' },
  })] } });
  const result = execFileSync(process.execPath, [helper, 'providers', '--kit-root', root], { encoding: 'utf8' });
  assert.match(result, /com\.docker\.kit\/claude/);
  assert.ok(!result.includes('secret-argument') && !result.includes('secret-env'));
  const empty = await fixtures(t, { empty: {} });
  const refused = spawnSync(process.execPath, [helper, 'prepare', '--kit-root', empty], { encoding: 'utf8' });
  assert.equal(refused.status, 1);
  assert.match(refused.stderr, /no usable installed ACP/);
  const state = join(root, 'state');
  await mkdir(state);
  const target = join(root, 'unrelated-secret');
  await writeFile(target, 'private');
  await symlink(target, join(state, 'token'));
  const linked = spawnSync(process.execPath, [helper, 'prepare', '--kit-root', root, '--state-dir', state], { encoding: 'utf8' });
  assert.equal(linked.status, 1);
  assert.equal(await readFile(target, 'utf8'), 'private');
});

// Cloud ingress assigns its Origin after creation, so the exact trust list
// must be configurable without replacing the sandbox or changing its token.
test('origin settings persist as a private exact list and prepare loads replacements', async t => {
  const root = await fixtures(t, { adapter: { provides: ['claude'], capabilities: [acp(base)] } });
  const state = join(root, 'state');
  const invoke = (...args) => spawnSync(process.execPath,
    [helper, ...args, '--kit-root', root, '--state-dir', state], { encoding: 'utf8' });
  const set = invoke('set-origins', 'HTTPS://Phone.Example:443/', 'https://phone.example', 'http://localhost:9000');
  assert.equal(set.status, 0, set.stderr);
  const settings = join(state, 'origins.json');
  const expected = ['http://localhost:9000', 'https://phone.example'];
  assert.deepEqual(JSON.parse(await readFile(settings, 'utf8')), expected);
  assert.equal((await stat(state)).mode & 0o777, 0o700);
  assert.equal((await stat(settings)).mode & 0o777, 0o600);
  assert.equal(invoke('set-origins', ...expected).status, 0);
  const prepared = invoke('prepare');
  assert.equal(prepared.status, 0, prepared.stderr);
  const first = JSON.parse(await readFile(prepared.stdout.trim(), 'utf8'));
  assert.deepEqual(first.listener.allowedOrigins, expected);
  assert.equal(first.listener.allowAnyOrigin, false);
  const token = await readFile(join(state, 'token'), 'utf8');
  assert.equal(invoke('set-origins').status, 0);
  const cleared = invoke('prepare');
  assert.equal(cleared.status, 0, cleared.stderr);
  assert.deepEqual(JSON.parse(await readFile(cleared.stdout.trim(), 'utf8')).listener.allowedOrigins, []);
  assert.equal(await readFile(join(state, 'token'), 'utf8'), token);
});

test('invalid origin input preserves the previous settings and omits rejected URL values', async t => {
  const root = await fixtures(t, {});
  const state = join(root, 'state');
  await mkdir(state);
  const target = join(state, 'origins.json');
  const original = '["https://trusted.example"]\n';
  await writeFile(target, original);
  for (const origin of ['*', 'null', 'file:///tmp', 'https://*.example', 'https://user:secret@trusted.example',
    'https://trusted.example/path', 'https://trusted.example/path/..', 'https://@trusted.example',
    'https://trusted.example/?token=secret', 'https://trusted.example/#secret', 'https://trusted.example/?', 'https://trusted.example/#']) {
    const result = spawnSync(process.execPath, [helper, 'set-origins', origin, '--state-dir', state], { encoding: 'utf8' });
    assert.equal(result.status, 1);
    assert.match(result.stderr, /origin/i);
    assert.ok(!result.stderr.includes('secret'), result.stderr);
    assert.equal(await readFile(target, 'utf8'), original);
  }
});

test('startup refuses malformed and linked origin settings without revealing their contents', async t => {
  const root = await fixtures(t, { adapter: { provides: ['claude'], capabilities: [acp(base)] } });
  const state = join(root, 'state');
  await mkdir(state);
  const settings = join(state, 'origins.json');
  for (const content of ['{secret-settings', 'null', '["https://trusted.example/secret-path"]', '{}']) {
    await writeFile(settings, content);
    const result = spawnSync(process.execPath, [helper, 'prepare', '--kit-root', root, '--state-dir', state], { encoding: 'utf8' });
    assert.equal(result.status, 1);
    assert.match(result.stderr, /origin/i);
    assert.ok(!result.stderr.includes('secret-'), result.stderr);
  }
  await rm(settings);
  const target = join(root, 'unrelated-origin-settings');
  await writeFile(target, '["https://trusted.example"]');
  await symlink(target, settings);
  const linked = spawnSync(process.execPath, [helper, 'prepare', '--kit-root', root, '--state-dir', state], { encoding: 'utf8' });
  assert.equal(linked.status, 1);
  assert.match(linked.stderr, /origin/i);
  assert.equal(await readFile(target, 'utf8'), '["https://trusted.example"]');
  await rm(settings);
  execFileSync('mkfifo', [settings]);
  const fifo = spawnSync(process.execPath, [helper, 'prepare', '--kit-root', root, '--state-dir', state],
    { encoding: 'utf8', timeout: 1000 });
  assert.ifError(fifo.error);
  assert.equal(fifo.status, 1);
  assert.match(fifo.stderr, /origin settings must be a regular file/);
});
