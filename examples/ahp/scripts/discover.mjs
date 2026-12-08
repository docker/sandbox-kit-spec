import { constants } from 'node:fs';
import { chmod, lstat, mkdir, open, readFile, readdir, rename, stat, writeFile } from 'node:fs/promises';
import { randomBytes } from 'node:crypto';
import { dirname, isAbsolute, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { parseDocument } from 'yaml';

const prefix = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const gateway = join(prefix, 'node_modules/ahp-acp-gateway');
const acpType = 'com.docker.sandbox/acp@1';
const record = value => value !== null && typeof value === 'object' && !Array.isArray(value);
const unresolved = value => JSON.stringify(value)?.includes('${{');
const location = source => `${source.file}:${source.capabilityPath}`;

// AcpLaunch retains normalized identity and provenance. Installed descriptors
// advertise commands; they cannot reveal the host's optional selections.
// {agent, argv, env, protocolVersion, sources:[{file, capabilityPath}]}.
function agentName(value) {
  if (typeof value !== 'string') throw new Error('agent must be an unversioned provides name');
  const parts = value.split('/');
  const name = parts.at(-1);
  if (parts.length > 2 || !/^[a-z0-9]([a-z0-9+.-]{0,62}[a-z0-9+])?$/.test(name)) {
    throw new Error('agent must be an unversioned provides name');
  }
  if (parts.length === 2) {
    const namespace = parts[0];
    if (namespace.length > 253 || (!['deb', 'apk'].includes(namespace) && namespace.split('.').length < 2) ||
        !namespace.split('.').every(label => /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(label))) {
      throw new Error('agent namespace must be a reverse-DNS name');
    }
  }
  return parts.length === 1 ? `com.docker.kit/${value}` : value;
}

function launchConfig(config, source) {
  if (!record(config)) throw new Error('ACP config must be a mapping');
  for (const key of Object.keys(config)) {
    if (!['agent', 'command', 'env', 'protocolVersion'].includes(key)) throw new Error(`unknown ACP config field ${key}`);
  }
  if (typeof config.agent !== 'string') throw new Error('agent must be an unversioned provides name');
  const argv = typeof config.command === 'string' ? ['sh', '-c', config.command] : config.command;
  if (!Array.isArray(argv) || argv.length === 0 || !argv.every(arg => typeof arg === 'string' && !arg.includes('\0')) ||
      !argv[0].trim() || (typeof config.command === 'string' && !config.command.trim())) {
    throw new Error('ACP command must be a nonblank string or argv list without NUL');
  }
  const env = config.env === undefined ? {} : config.env;
  if (!record(env) || !Object.entries(env).every(([key, value]) =>
    /^[A-Za-z_][A-Za-z0-9_]*$/.test(key) && typeof value === 'string' && !value.includes('\0'))) {
    throw new Error('ACP env must map environment names to strings without NUL');
  }
  const protocolVersion = config.protocolVersion === undefined ? 1 : config.protocolVersion;
  if ((!Number.isSafeInteger(protocolVersion) || protocolVersion < 1) &&
      !(typeof protocolVersion === 'string' && unresolved(protocolVersion))) throw new Error('ACP protocolVersion must be positive');
  if (unresolved(config)) return undefined;
  const agent = agentName(config.agent);
  return { agent, argv, env: Object.fromEntries(Object.entries(env).sort()), protocolVersion, sources: [source] };
}

export async function readInstalled(root) {
  const skipped = [];
  const documents = [];
  for (const entry of (await readdir(root, { withFileTypes: true })).sort((a, b) => a.name.localeCompare(b.name))) {
    if (!entry.isDirectory()) continue;
    const file = join(root, entry.name, 'kit.yaml');
    let text;
    try { text = await readFile(file, 'utf8'); }
    catch (error) { if (error.code === 'ENOENT') continue; throw error; }
    try {
      // Parser messages can quote source lines containing adapter credentials.
      // Report only its stable error code and offset, never its excerpt.
      const yaml = parseDocument(text, { uniqueKeys: true, prettyErrors: false, merge: true });
      if (yaml.errors.length) {
        const error = yaml.errors[0];
        throw new Error(`invalid YAML (${error.code}, offset ${error.pos[0]})`);
      }
      let doc;
      try { doc = yaml.toJS({ maxAliasCount: 50 }); }
      catch { throw new Error('invalid YAML value or excessive aliases'); }
      if (!record(doc) || (doc.provides != null && !Array.isArray(doc.provides)) ||
          (doc.capabilities != null && !Array.isArray(doc.capabilities))) throw new Error('invalid descriptor metadata');
      documents.push({ file, doc });
    } catch (error) { throw new Error(`${file}: ${error.message}`); }
  }
  const provides = new Set();
  for (const { file, doc } of documents) {
    for (const [index, provide] of (doc.provides ?? []).entries()) {
      if (unresolved(provide)) {
        skipped.push({ source: { file, capabilityPath: `provides[${index}]` }, reason: 'unresolved provide' });
        continue;
      }
      if (typeof provide !== 'string') throw new Error(`${file}: provides entries must be strings`);
      // Derived package and command namespaces are irrelevant to ACP unless
      // an agent names them. Index qualified provides without revalidating
      // an unrelated publisher's evolving metadata vocabulary.
      const name = provide.trim().split('@')[0];
      provides.add(name.includes('/') ? name : `com.docker.kit/${name}`);
    }
  }
  const candidates = new Map();
  function visit(capability, source) {
    if (!record(capability)) throw new Error(`${location(source)}: capability must be a mapping`);
    if (capability.group !== undefined) {
      const group = capability.group;
      if (!record(group) || !Array.isArray(group.capabilities) || group.capabilities.length === 0) {
        throw new Error(`${location(source)}: invalid capability group`);
      }
      // A singleton published-set wrapper does not couple this command to
      // another request. A larger group's selection cannot be reconstructed.
      if (group.capabilities.length === 1 && group.capabilities[0]?.type === acpType) {
        visit(group.capabilities[0], { ...source, capabilityPath: `${source.capabilityPath}.group.capabilities[0]` });
      } else if (group.capabilities.some(member => member?.type === acpType)) {
        skipped.push({ source, reason: 'ACP belongs to a coupled capability group' });
      }
      return;
    }
    if (capability.type !== acpType) return;
    let launch;
    try { launch = launchConfig(capability.config, source); }
    catch (error) { throw new Error(`${location(source)}: ${error.message}`); }
    if (!launch) {
      skipped.push({ source, reason: 'ACP config contains unresolved kit arguments or environment' });
      return;
    }
    const previous = candidates.get(launch.agent);
    if (previous) {
      const identity = item => JSON.stringify([item.argv, item.env, item.protocolVersion]);
      if (identity(previous) !== identity(launch)) {
        throw new Error(`conflicting ACP declarations for ${launch.agent} at ${location(previous.sources[0])} and ${location(source)}`);
      }
      previous.sources.push(source);
    } else candidates.set(launch.agent, launch);
  }
  for (const { file, doc } of documents) {
    (doc.capabilities ?? []).forEach((capability, index) => visit(capability, { file, capabilityPath: `capabilities[${index}]` }));
  }
  const launches = [];
  // Compare all concrete declarations before applicability and protocol
  // filtering so unsupported variants cannot conceal conflicting commands.
  for (const launch of candidates.values()) {
    const reason = !provides.has(launch.agent) ? 'agent is absent from composed provides' :
      launch.protocolVersion !== 1 ? `ACP protocol ${launch.protocolVersion} is unsupported; gateway supports 1` : undefined;
    if (reason) skipped.push(...launch.sources.map(source => ({ source, reason })));
    else launches.push(launch);
  }
  return { launches, skipped };
}

export function makeConfig(discovery, defaults, { exposure, token, stateDir, workspace, port, allowedOrigins = [] }) {
  if (!['loopback', 'tls-proxy'].includes(exposure)) throw new Error('exposure must be loopback or tls-proxy');
  return {
    version: 1,
    listener: { host: exposure === 'loopback' ? '127.0.0.1' : '0.0.0.0', port, path: '/ahp', tlsTerminated: exposure === 'tls-proxy',
      allowAnyOrigin: false, allowedOrigins },
    auth: { token },
    database: { path: join(stateDir, 'gateway.db') },
    // Upstream overlays built-ins. Disable the installed default catalog and
    // use fresh IDs, otherwise its npx args, env and hints can survive merging.
    providers: [
      ...defaults.providers.map(({ id }) => ({ id, enabled: false })),
      ...discovery.launches.map(launch => ({
        id: `kit-${Buffer.from(launch.agent).toString('base64url')}`,
        displayName: launch.agent,
        command: launch.argv[0], args: launch.argv.slice(1), env: launch.env, cwd: workspace,
      })),
    ],
  };
}

async function privateDirectory(stateDir, create) {
  if (create) await mkdir(stateDir, { recursive: true, mode: 0o700 });
  const directory = await lstat(stateDir);
  if (!directory.isDirectory() || directory.isSymbolicLink()) throw new Error('state directory must be a real directory');
  await chmod(stateDir, 0o700);
}

async function privateToken(stateDir, create) {
  await privateDirectory(stateDir, create);
  const tokenPath = join(stateDir, 'token');
  if (create) {
    try {
      const file = await open(tokenPath, constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL, 0o600);
      try { await file.writeFile(`${randomBytes(32).toString('hex')}\n`); } finally { await file.close(); }
    } catch (error) { if (error.code !== 'EEXIST') throw error; }
  }
  // Refuse a linked token rather than following it through a reused home.
  const file = await open(tokenPath, constants.O_RDONLY | constants.O_NOFOLLOW);
  try {
    if (!(await file.stat()).isFile()) throw new Error('token must be a regular file');
    await file.chmod(0o600);
    const token = (await file.readFile('utf8')).trim();
    if (!/^[0-9a-f]{64}$/.test(token)) throw new Error('invalid existing token; refusing to rotate it');
    return token;
  } finally { await file.close(); }
}

// Origins are explicit trust settings, not request-derived hostnames. A
// pasted URL can contain a token, so every rejection omits its raw value.
function normalizeOrigins(values) {
  const invalid = () => new Error('origin settings must contain only exact HTTP(S) origins');
  if (!Array.isArray(values)) throw invalid();
  return [...new Set(values.map(value => {
    if (typeof value !== 'string' || !/^https?:\/\/[^/?#\\@\s*]+\/?$/i.test(value)) throw invalid();
    let url;
    try { url = new URL(value); } catch { throw invalid(); }
    if (url.username || url.password || url.hostname.includes('*') || url.href !== `${url.origin}/`) throw invalid();
    return url.origin;
  }))].sort();
}

async function readOrigins(stateDir) {
  let file;
  // A named pipe must reach the regular-file check without waiting for a writer.
  try { file = await open(join(stateDir, 'origins.json'), constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK); }
  catch (error) {
    if (error.code === 'ENOENT') return [];
    throw new Error('origin settings must be a readable regular file');
  }
  try {
    if (!(await file.stat()).isFile()) throw new Error('origin settings must be a regular file');
    await file.chmod(0o600);
    let values;
    try { values = JSON.parse(await file.readFile('utf8')); }
    catch { throw new Error('origin settings must be a JSON list of exact HTTP(S) origins'); }
    return normalizeOrigins(values);
  } finally { await file.close(); }
}

async function main() {
  const { positionals, values } = parseArgs({ allowPositionals: true, options: {
    'kit-root': { type: 'string', default: '/usr/share/sandbox/kit' },
    'state-dir': { type: 'string', default: join(process.env.HOME ?? '', '.local/state/ahp-gateway') },
    port: { type: 'string', default: '8765' },
    exposure: { type: 'string', default: process.env.AHP_EXPOSURE ?? 'loopback' },
  } });
  const command = positionals[0];
  if (!['lock-path', 'prepare', 'providers', 'token', 'set-origins'].includes(command) ||
      (command !== 'set-origins' && positionals.length !== 1)) {
    throw new Error('usage: ahp-gateway {serve|providers|token|set-origins [ORIGIN...]} [--kit-root PATH] [--state-dir PATH] [--port NUMBER] [--exposure loopback|tls-proxy]');
  }
  for (const key of ['kit-root', 'state-dir']) if (!isAbsolute(values[key])) throw new Error(`${key} must be absolute`);
  if (command === 'set-origins') {
    const origins = normalizeOrigins(positionals.slice(1));
    const stateDir = values['state-dir'];
    await privateDirectory(stateDir, true);
    // Replace the whole next-start list atomically. The running gateway holds
    // its lifetime lock, but these settings take effect only at its next boot.
    const target = join(stateDir, 'origins.json');
    const temporary = join(stateDir, `.origins-${process.pid}-${randomBytes(8).toString('hex')}`);
    await writeFile(temporary, `${JSON.stringify(origins)}\n`, { flag: 'wx', mode: 0o600 });
    await rename(temporary, target);
    process.stdout.write('Origin settings saved; restart the gateway to apply them.\n');
    return;
  }
  if (command === 'lock-path') {
    await privateDirectory(values['state-dir'], true);
    process.stdout.write(`${join(values['state-dir'], 'gateway.lock')}\n`);
    return;
  }
  if (command === 'token') {
    process.stdout.write(`${await privateToken(values['state-dir'], false)}\n`);
    return;
  }
  const discovery = await readInstalled(values['kit-root']);
  if (command === 'providers') {
    // Commands and environment values may contain credentials. Metadata-only
    // diagnostics deliberately exclude both, even for skipped declarations.
    process.stdout.write(`${JSON.stringify({ launches: discovery.launches.map(({ agent, protocolVersion, sources }) =>
      ({ agent, protocolVersion, sources })), skipped: discovery.skipped }, null, 2)}\n`);
    return;
  }
  for (const diagnostic of discovery.skipped) process.stderr.write(`ahp-gateway: ${location(diagnostic.source)}: ${diagnostic.reason}\n`);
  if (discovery.launches.length === 0) throw new Error('no usable installed ACP v1 launch declarations; run ahp-gateway providers');
  const workspace = process.env.WORKSPACE_DIR ?? process.cwd();
  if (!isAbsolute(workspace) || !(await stat(workspace)).isDirectory()) throw new Error('workspace must be an existing absolute directory');
  const port = Number(values.port);
  if (!/^\d+$/.test(values.port) || !Number.isInteger(port) || port < 1 || port > 65535) throw new Error('port must be 1..65535');
  const stateDir = values['state-dir'];
  const token = await privateToken(stateDir, true);
  const defaults = JSON.parse(await readFile(join(gateway, 'ahp-acp-gateway.default.json'), 'utf8'));
  const allowedOrigins = await readOrigins(stateDir);
  const config = makeConfig(discovery, defaults, { exposure: values.exposure, token, stateDir, workspace, port, allowedOrigins });
  const target = join(stateDir, 'config.json');
  const temporary = join(stateDir, `.config-${process.pid}-${randomBytes(8).toString('hex')}`);
  await writeFile(temporary, `${JSON.stringify(config)}\n`, { flag: 'wx', mode: 0o600 });
  await rename(temporary, target);
  process.stdout.write(`${target}\n`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch(error => { process.stderr.write(`ahp-gateway: ${error.message}\n`); process.exitCode = 1; });
}
