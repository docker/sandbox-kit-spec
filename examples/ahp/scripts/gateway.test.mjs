import test from 'node:test';
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtemp, mkdir, writeFile, readFile, stat, rm } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { tmpdir } from 'node:os';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { once } from 'node:events';
import { createServer } from 'node:net';
import WebSocket from 'ws';
import { SUPPORTED_PROTOCOL_VERSIONS, MessageKind } from '@microsoft/agent-host-protocol';
import { parseDocument } from 'yaml';

const here = dirname(fileURLToPath(import.meta.url));
const prefix = resolve(here, '..');
const helper = join(here, 'discover.mjs');
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));

async function availablePort() {
  const server = createServer();
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const port = server.address().port;
  await new Promise(resolve => server.close(resolve));
  return port;
}

async function connect(url, token, origin) {
  const socket = new WebSocket(url, { origin, ...(token === undefined ? {} : { headers: { authorization: `Bearer ${token}` } }) });
  await once(socket, 'open');
  let sequence = 0;
  const pending = new Map();
  const notifications = [];
  socket.on('message', data => {
    const message = JSON.parse(data);
    if (message.id !== undefined) {
      const completion = pending.get(message.id);
      if (!completion) return;
      pending.delete(message.id);
      message.error ? completion.reject(new Error(JSON.stringify(message.error))) : completion.resolve(message.result);
    } else notifications.push(message);
  });
  return { socket, notifications, rpc(method, params) {
    const id = ++sequence;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      socket.send(JSON.stringify({ jsonrpc: '2.0', id, method, params }));
    });
  } };
}

async function rejectedConnection(url, token, origin, status = 401) {
  const socket = new WebSocket(url, { origin, ...(token ? { headers: { authorization: `Bearer ${token}` } } : {}) });
  await new Promise((resolve, reject) => {
    socket.on('unexpected-response', (request, response) => {
      assert.equal(response.statusCode, status);
      response.resume();
      socket.terminate();
      resolve();
    });
    socket.on('open', () => { socket.close(); reject(new Error('unauthorized connection accepted')); });
    socket.on('error', () => {});
  });
}

async function until(predicate, description) {
  for (let attempt = 0; attempt < 200; attempt++) {
    const result = await predicate();
    if (result) return result;
    await delay(25);
  }
  throw new Error(`timed out waiting for ${description}`);
}

test('authenticated AHP launches only installed ACP commands and preserves workspace, argv and state', { timeout: 30000 }, async t => {
  const root = await mkdtemp(join(tmpdir(), 'ahp-gateway-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  const metadata = join(root, 'kits');
  const workspace = join(root, 'workspace with spaces');
  const state = join(root, 'state');
  const stopped = join(root, 'child-stopped');
  const report = join(root, 'child-report');
  const persistent = join(root, 'persistent env.sh');
  await mkdir(join(metadata, 'adapter'), { recursive: true });
  await mkdir(workspace);
  await writeFile(persistent, 'export WORKSPACE_DIR="$HOME/workspace with spaces"\n' +
    'export FIXTURE_PERSISTENT="loaded from BASH_ENV"\n' +
    'export FIXTURE_VALUE="persistent environment"\n');
  const literalArg = 'literal ; $(touch /tmp/ahp-should-never-exist) "quoted"';
  await writeFile(join(metadata, 'adapter/kit.yaml'), JSON.stringify({
    provides: ['test-agent@1.0.0'], capabilities: [{ type: 'com.docker.sandbox/acp@1', config: {
      agent: 'test-agent', command: [process.execPath, join(here, 'fake-acp.mjs'), literalArg],
      env: { FIXTURE_VALUE: 'adapter override', FIXTURE_STOP: stopped, FIXTURE_REPORT: report },
    } }],
  }));
  const port = await availablePort();
  const args = ['--kit-root', metadata, '--state-dir', state, '--port', String(port)];
  let launcher = '/usr/local/bin/ahp-gateway';
  if (prefix !== '/opt/ahp') {
    // Run the same launcher on the host while substituting only its install
    // locations. The container runs the shipped paths without substitution.
    launcher = join(root, 'ahp-gateway');
    const source = (await readFile(join(here, 'ahp-gateway'), 'utf8'))
      .replaceAll('/opt/ahp/bin/node', process.execPath)
      .replaceAll('/opt/ahp/bin/flock', '/usr/bin/flock')
      .replaceAll('/opt/ahp', prefix)
      .replaceAll('/usr/local/bin/ahp-gateway', launcher);
    await writeFile(launcher, source, { mode: 0o755 });
  }
  const descriptor = parseDocument(await readFile(join(prefix, 'ahp.yaml'), 'utf8')).toJS();
  const startup = descriptor.capabilities.find(capability => capability.type === 'com.docker.sandbox/lifecycle@1').config.startup[0];
  assert.ok(startup.env.includes('BASH_ENV'));
  // Hooks inherit only their declared inputs and the platform baseline.
  // Shell startup settings from the test runner are outside that contract.
  const inherited = Object.fromEntries([...startup.env, 'PATH', 'HOME', 'HOSTNAME', 'TERM', 'PWD', 'OLDPWD', 'SHLVL', '_']
    .filter(name => process.env[name] !== undefined).map(name => [name, process.env[name]]));
  let output = '';
  let child;
  const launch = (extra = []) => {
    const env = { ...inherited, HOME: root, BASH_ENV: persistent, WORKSPACE_DIR: undefined,
      PATH: `${dirname(launcher)}:${process.env.PATH}` };
    const [executable, ...command] = startup.command;
    // Socket-backed stdin exercises Bash's remote-shell rc heuristic. The
    // hook must still load BASH_ENV before the gateway inherits its inputs.
    const launched = spawn(executable, [...command, ...args, ...extra], { env });
    launched.stdout.on('data', data => { output += data; });
    launched.stderr.on('data', data => { output += data; });
    return launched;
  };
  t.after(() => { if (child?.exitCode === null) child.kill('SIGKILL'); });
  child = launch();
  await until(() => {
    assert.equal(child.exitCode, null, output);
    return output.includes('listening on');
  }, 'gateway listener');
  const token = execFileSync(process.execPath, [helper, 'token', '--state-dir', state], { encoding: 'utf8' }).trim();
  assert.equal((await stat(state)).mode & 0o777, 0o700);
  assert.equal((await stat(join(state, 'token'))).mode & 0o777, 0o600);
  assert.equal((await stat(join(state, 'config.json'))).mode & 0o777, 0o600);
  assert.ok(!output.includes(token));
  const url = `ws://127.0.0.1:${port}/ahp`;
  await rejectedConnection(url);
  await rejectedConnection(url, 'wrong-token');
  const phoneOrigin = 'https://assigned-cloud.example';
  await rejectedConnection(url, token, phoneOrigin, 403);
  const client = await connect(url, token);
  t.after(() => client.socket.terminate());
  const initialized = await client.rpc('initialize', { clientId: 'example-test', protocolVersions: SUPPORTED_PROTOCOL_VERSIONS,
    initialSubscriptions: ['ahp-root://'] });
  assert.equal(initialized.defaultDirectory, pathToFileURL(workspace).href);
  assert.equal(initialized.snapshots[0].state.agents.length, 1);
  const catalog = JSON.stringify(initialized.snapshots);
  assert.match(catalog, /com\.docker\.kit\/test-agent/);
  for (const builtin of ['copilot', 'claude', 'gemini', 'codex', 'npx']) assert.ok(!catalog.includes(`"${builtin}"`));
  const provider = `kit-${Buffer.from('com.docker.kit/test-agent').toString('base64url')}`;
  const session = 'ahp-session:/example-test';
  await client.rpc('createSession', { channel: session, provider });
  const snapshot = await client.rpc('subscribe', { channel: session });
  const chat = snapshot.snapshot.state.defaultChat;
  await client.rpc('subscribe', { channel: chat });
  await client.rpc('dispatchAction', { channel: chat, clientSeq: 1, action: { type: 'chat/turnStarted',
    turnId: 'test-turn', startedAt: new Date().toISOString(), message: { text: 'hello installed adapter', origin: { kind: MessageKind.User } },
  } });
  await until(() => JSON.stringify(client.notifications).includes('adapter override'), 'ACP prompt reply');
  const originalConfig = await readFile(join(state, 'config.json'), 'utf8');
  const duplicate = launch(['--port', String(await availablePort()), '--exposure', 'tls-proxy']);
  assert.equal((await once(duplicate, 'exit'))[0], 73, output);
  assert.equal(await readFile(join(state, 'config.json'), 'utf8'), originalConfig);
  assert.ok(output.includes('failed to get lock'), output);
  const observed = JSON.parse(await readFile(report, 'utf8'));
  assert.deepEqual(observed.argv, [literalArg]);
  assert.equal(observed.cwd, workspace);
  assert.equal(observed.env, 'adapter override');
  assert.equal(observed.persistent, 'loaded from BASH_ENV');
  assert.deepEqual(observed.prompt, [{ type: 'text', text: 'hello installed adapter' }]);
  const messages = JSON.stringify(client.notifications);
  assert.ok(messages.includes('hello installed adapter'));
  await until(() => JSON.stringify(client.notifications).includes('chat/turnComplete'), 'completed ACP turn');
  const turns = await client.rpc('subscribe', { channel: chat });
  const transcript = JSON.stringify(turns);
  assert.ok(transcript.includes('adapter override'));
  assert.ok(transcript.includes('workspace with spaces'));
  assert.ok(transcript.includes('ahp-should-never-exist'));
  assert.ok(!await stat('/tmp/ahp-should-never-exist').then(() => true, () => false));
  // Updating the next-start trust list must not alter a running gateway or
  // require its lifetime lock, which stays held until its process exits.
  execFileSync(process.execPath, [helper, 'set-origins', phoneOrigin, '--state-dir', state]);
  assert.equal(await readFile(join(state, 'config.json'), 'utf8'), originalConfig);
  await rejectedConnection(url, token, phoneOrigin, 403);
  child.kill('SIGTERM');
  const [code, signal] = await once(child, 'exit');
  assert.equal(code, 0, output);
  assert.equal(signal, null);
  assert.equal(await readFile(stopped, 'utf8'), 'SIGTERM');
  output = '';
  child = launch();
  await until(() => output.includes('listening on'), 'restarted gateway');
  assert.equal(execFileSync(process.execPath, [helper, 'token', '--state-dir', state], { encoding: 'utf8' }).trim(), token);
  await rejectedConnection(url, 'wrong-token', phoneOrigin);
  await rejectedConnection(url, token, 'https://unrelated.example', 403);
  const phone = await connect(url, token, phoneOrigin);
  t.after(() => phone.socket.terminate());
  const phoneInitialized = await phone.rpc('initialize', { clientId: 'phone-restart', protocolVersions: SUPPORTED_PROTOCOL_VERSIONS });
  assert.equal(phoneInitialized.defaultDirectory, pathToFileURL(workspace).href);
  const reconnected = await connect(url, token);
  t.after(() => reconnected.socket.terminate());
  await reconnected.rpc('initialize', { clientId: 'example-restart', protocolVersions: SUPPORTED_PROTOCOL_VERSIONS });
  const sessions = await reconnected.rpc('listSessions', { channel: 'ahp-root://' });
  assert.ok(JSON.stringify(sessions).includes('example-test'));
  const retained = await reconnected.rpc('subscribe', { channel: chat });
  assert.ok(JSON.stringify(retained).includes('adapter override'));
  child.kill('SIGTERM');
  assert.equal((await once(child, 'exit'))[0], 0, output);
});
