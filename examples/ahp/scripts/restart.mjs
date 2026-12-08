// Restart only this user's exact installed AHP process so saved origins load without a cloud suspend/resume.
// Run with /opt/ahp/bin/node after Bash has loaded the sandbox's BASH_ENV.
import { accessSync, closeSync, constants, openSync, readFileSync, readSync, readdirSync, statSync } from 'node:fs';
import { isAbsolute, join } from 'node:path';
import { spawn } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';

async function main() {
  if (!process.env.HOME || !isAbsolute(process.env.HOME)) throw new Error('HOME must be absolute; nothing stopped');
  const state = join(process.env.HOME, '.local/state/ahp-gateway');
  const configPath = join(state, 'config.json');
  let config;
  // JSON parser diagnostics can quote the configuration, including its token.
  try { config = JSON.parse(readFileSync(configPath, 'utf8')); }
  catch { throw new Error('Cannot read gateway configuration; nothing stopped'); }
  const workspace = config?.providers?.find(provider => provider.enabled !== false && typeof provider.cwd === 'string')?.cwd;
  const listener = config?.listener;
  if (!workspace || !isAbsolute(workspace) || !statSync(workspace).isDirectory() ||
      !['127.0.0.1', '0.0.0.0'].includes(listener?.host) || listener.path !== '/ahp' ||
      !Number.isInteger(listener.port) || listener.port < 1 || listener.port > 65535) {
    throw new Error('Unsupported gateway configuration; nothing stopped');
  }
  const executable = '/opt/ahp/bin/node';
  const gateway = '/opt/ahp/node_modules/ahp-acp-gateway/dist/src/cli.js';
  for (const path of [executable, '/usr/local/bin/ahp-gateway']) accessSync(path, constants.X_OK);
  accessSync(gateway, constants.R_OK);
  accessSync('/usr/share/sandbox/kit', constants.R_OK);
  if (readFileSync(join(state, 'token'), 'utf8').trim() !== config.auth?.token) {
    throw new Error('Saved token differs from gateway configuration; nothing stopped');
  }
  const expected = [executable, gateway, '--config', configPath].join('\0') + '\0';
  // A broad name match can stop an adapter or a gateway using other state.
  const matches = pid => {
    try { return statSync(`/proc/${pid}`).uid === process.getuid() && readFileSync(`/proc/${pid}/cmdline`, 'utf8') === expected; }
    catch (error) { if (error.code === 'ENOENT' || error.code === 'ESRCH') return false; throw error; }
  };
  const pids = readdirSync('/proc').filter(pid => /^\d+$/.test(pid)).filter(matches);
  if (pids.length !== 1) throw new Error('Expected exactly one matching AHP gateway; nothing stopped');
  const logPath = join(state, `restart-${Date.now()}-${process.pid}.log`);
  // Allocate the replacement's private output before stopping a healthy process.
  const log = openSync(logPath, 'wx+', 0o600);
  let child;
  try {
    process.kill(Number(pids[0]), 'SIGTERM');
    const stoppedBy = Date.now() + 10000;
    while (matches(pids[0])) {
      if (Date.now() >= stoppedBy) throw new Error('Gateway did not stop gracefully; no replacement started');
      await delay(50);
    }
    // The calling Bash already loaded BASH_ENV. A second shell could replace
    // the saved workspace before the launcher consumes this explicit value.
    child = spawn('/usr/local/bin/ahp-gateway', ['serve',
      '--state-dir', state, '--port', String(listener.port), '--exposure', listener.host === '127.0.0.1' ? 'loopback' : 'tls-proxy'], {
      cwd: workspace, env: { ...process.env, WORKSPACE_DIR: workspace }, detached: true, stdio: ['ignore', log, log],
    });
    await new Promise((resolve, reject) => { child.once('spawn', resolve); child.once('error', reject); });
    child.unref();
    const readyBy = Date.now() + 10000;
    const buffer = Buffer.alloc(16 * 1024);
    let position = 0;
    let previous = '';
    while (Date.now() < readyBy) {
      if (child.exitCode !== null) throw new Error(`Gateway exited; inspect ${logPath}`);
      // Require this replacement's startup message, not another port owner's health response.
      // The pinned CLI emits it only after listen succeeds. Keep the original
      // descriptor and use positioned reads so neither path replacement nor
      // reading the log can change where the child writes its next output.
      const length = readSync(log, buffer, 0, buffer.length, position);
      position += length;
      const output = previous + buffer.toString('utf8', 0, length);
      if (output.includes('AHP-ACP Gateway listening on ')) {
        console.log('Gateway restarted and listening.');
        return;
      }
      previous = output.slice(-64);
      await delay(100);
    }
    throw new Error(`Gateway did not start listening; inspect ${logPath}`);
  } finally { closeSync(log); }
}

main().catch(error => { console.error(`AHP restart: ${error.message}`); process.exitCode = 1; });
