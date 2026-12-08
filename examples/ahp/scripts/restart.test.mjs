import test from 'node:test';
import assert from 'node:assert/strict';
import { spawn, execFile } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdtemp, mkdir, writeFile, readFile, readdir, stat, rm } from 'node:fs/promises';
import { request } from 'node:http';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { once } from 'node:events';
import { promisify } from 'node:util';
import { fileURLToPath } from 'node:url';
import { setTimeout as delay } from 'node:timers/promises';

const here = dirname(fileURLToPath(import.meta.url));
const run = promisify(execFile);

async function availablePort() {
  const server = createServer();
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const port = server.address().port;
  await new Promise(resolve => server.close(resolve));
  return port;
}

async function handshake(port, token, origin) {
  return new Promise((resolve, reject) => {
    const headers = { Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13',
      'Sec-WebSocket-Key': 'dGhlIHNhbXBsZSBub25jZQ==', Authorization: `Bearer ${token}` };
    if (origin !== undefined) headers.Origin = origin;
    const req = request({ host: '127.0.0.1', port, path: '/ahp', headers }, response => {
      response.resume();
      resolve(response.statusCode);
    });
    req.on('upgrade', (response, socket) => { socket.destroy(); resolve(response.statusCode); });
    req.on('error', reject);
    req.setTimeout(3000, () => req.destroy(new Error('WebSocket handshake timed out')));
    req.end();
  });
}

test('source-forwarded restart retains saved workspace, token and origins and leaves other gateways running', {
  timeout: 45000,
  // The helper deliberately addresses installed absolute paths and Linux
  // process metadata. Substituting host paths would test another launcher.
  skip: !existsSync('/opt/ahp/bin/node') || !existsSync('/usr/local/bin/ahp-gateway'),
}, async t => {
  const home = await mkdtemp(join(tmpdir(), 'ahp-restart-'));
  const state = join(home, '.local/state/ahp-gateway');
  const otherState = join(home, 'other-state');
  const workspace = join(home, 'saved workspace');
  const changedWorkspace = join(home, 'workspace from BASH_ENV');
  const persistent = join(home, 'persistent env.sh');
  const metadata = join('/usr/share/sandbox/kit', `restart-fixture-${process.pid}`);
  const configPaths = [join(state, 'config.json'), join(otherState, 'config.json')];
  t.after(async () => {
    // The restarted process is detached from the forwarding shell. Scope
    // cleanup to these state files so another test's gateway stays alive.
    for (const pid of await readdir('/proc')) {
      if (!/^\d+$/.test(pid)) continue;
      const argv = await readFile(`/proc/${pid}/cmdline`, 'utf8').catch(() => '');
      if (configPaths.some(path => argv.split('\0').includes(path))) {
        try { process.kill(Number(pid), 'SIGTERM'); }
        catch (error) { if (error.code !== 'ESRCH') throw error; }
      }
    }
    await rm(metadata, { recursive: true, force: true });
    await rm(home, { recursive: true, force: true });
  });
  await Promise.all([mkdir(workspace), mkdir(changedWorkspace), mkdir(metadata, { recursive: true })]);
  await writeFile(join(metadata, 'kit.yaml'), JSON.stringify({
    provides: ['test-agent@1.0.0'], capabilities: [{ type: 'com.docker.sandbox/acp@1', config: {
      agent: 'test-agent', command: ['/opt/ahp/bin/node', join(here, 'fake-acp.mjs')],
    } }],
  }));
  await writeFile(persistent, 'export WORKSPACE_DIR="$HOME/workspace from BASH_ENV"\n');
  const env = { ...process.env, HOME: home, WORKSPACE_DIR: workspace };
  delete env.BASH_ENV;
  const launch = async (port, stateDir) => {
    const child = spawn('/usr/local/bin/ahp-gateway', ['serve', '--port', String(port), '--state-dir', stateDir], { env });
    let output = '';
    child.stdout.on('data', data => { output += data; });
    child.stderr.on('data', data => { output += data; });
    t.after(() => { if (child.exitCode === null) child.kill('SIGTERM'); });
    for (let attempt = 0; attempt < 100; attempt++) {
      assert.equal(child.exitCode, null, output);
      if (output.includes('AHP-ACP Gateway listening on ')) return child;
      await delay(50);
    }
    assert.fail(`gateway did not listen\n${output}`);
  };
  const port = await availablePort();
  const original = await launch(port, state);
  const otherPort = await availablePort();
  const other = await launch(otherPort, otherState);
  const token = (await run('/usr/local/bin/ahp-gateway', ['token'], { env })).stdout.trim();
  const otherToken = (await run('/usr/local/bin/ahp-gateway', ['token', '--state-dir', otherState], { env })).stdout.trim();
  const origin = 'https://phone.example';
  await run('/usr/local/bin/ahp-gateway', ['set-origins', origin], { env });
  assert.equal(await handshake(port, token, origin), 403, 'saved origins apply at the next start');
  const source = await readFile(join(here, 'restart.mjs'), 'utf8');
  // Match the documented host forwarding command. Bash must load the
  // environment once, while restart must retain the saved gateway workspace.
  const restartArgs = ['--norc', '-c',
    'exec /opt/ahp/bin/node --input-type=module -e "$1"', 'ahp-restart', source];
  const restarted = await run('/bin/bash', restartArgs, {
    env: { ...env, BASH_ENV: persistent }, timeout: 20000,
  });
  assert.match(restarted.stdout, /Gateway restarted and (?:healthy|listening)\./);
  assert.equal(original.exitCode, 0, 'the original gateway stopped gracefully');
  assert.equal((await run('/usr/local/bin/ahp-gateway', ['token'], { env })).stdout.trim(), token);
  const config = JSON.parse(await readFile(join(state, 'config.json'), 'utf8'));
  assert.deepEqual(config.providers.filter(provider => provider.enabled !== false).map(provider => provider.cwd),
    [workspace], 'BASH_ENV must not replace the saved workspace during restart');
  assert.equal(await handshake(port, token, origin), 101, 'the saved exact origin connects');
  assert.equal(await handshake(port, 'wrong-token', origin), 401, 'a wrong token remains rejected');
  assert.equal(await handshake(port, token, 'https://foreign.example'), 403, 'a foreign origin remains rejected');
  assert.equal(await handshake(port, token), 101, 'native clients still connect');
  assert.equal(other.exitCode, null, 'a gateway with different state remains alive');
  process.kill(other.pid, 0);
  assert.equal(await handshake(otherPort, otherToken), 101, 'the other gateway remains usable');
  const logs = (await readdir(state)).filter(name => /^restart-.*\.log$/.test(name));
  assert.equal(logs.length, 1);
  assert.equal((await stat(join(state, logs[0]))).mode & 0o777, 0o600, 'restart output stays private');
  assert.ok(!(await readFile(join(state, logs[0]), 'utf8')).includes(token), 'restart output omits the token');
  const gatewayPids = [];
  for (const pid of await readdir('/proc')) {
    if (!/^\d+$/.test(pid)) continue;
    const argv = await readFile(`/proc/${pid}/cmdline`, 'utf8').catch(() => '');
    if (argv.split('\0').includes(configPaths[0])) gatewayPids.push(Number(pid));
  }
  assert.equal(gatewayPids.length, 1, 'restart creates exactly one replacement');
  // A stopped process cannot handle SIGTERM. Exercise the shutdown deadline
  // without changing the installed gateway or shortening its real timeout.
  process.kill(gatewayPids[0], 'SIGSTOP');
  try {
    await assert.rejects(run('/bin/bash', restartArgs, {
      env: { ...env, BASH_ENV: persistent }, timeout: 20000,
    }), error => {
      assert.equal(error.code, 1, 'the helper exits before the command timeout');
      assert.match(error.stderr, /Gateway did not stop gracefully; no replacement started/);
      return true;
    });
    process.kill(gatewayPids[0], 0);
    assert.equal(await handshake(otherPort, otherToken), 101, 'shutdown failure leaves the other gateway usable');
  } finally {
    process.kill(gatewayPids[0], 'SIGCONT');
  }
});
