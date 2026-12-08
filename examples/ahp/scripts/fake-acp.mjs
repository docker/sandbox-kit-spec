import { createInterface } from 'node:readline';
import { writeFileSync } from 'node:fs';

// This stdio peer uses ACP wire messages so the test exercises the real
// gateway's SDK and subprocess transport rather than a replacement adapter.
const send = value => process.stdout.write(`${JSON.stringify({ jsonrpc: '2.0', ...value })}\n`);
createInterface({ input: process.stdin }).on('line', line => {
  const request = JSON.parse(line);
  let result;
  switch (request.method) {
    case 'initialize':
      result = { protocolVersion: 1, agentCapabilities: { loadSession: true }, authMethods: [] };
      break;
    case 'session/new':
    case 'session/load':
      result = { sessionId: 'fixture-session' };
      break;
    case 'session/prompt': {
      const observed = { prompt: request.params.prompt, cwd: process.cwd(), env: process.env.FIXTURE_VALUE,
        persistent: process.env.FIXTURE_PERSISTENT,
        argv: process.argv.slice(2), pid: process.pid };
      if (process.env.FIXTURE_REPORT) writeFileSync(process.env.FIXTURE_REPORT, JSON.stringify(observed));
      send({ method: 'session/update', params: {
        sessionId: request.params.sessionId,
        update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: JSON.stringify(observed) } },
      } });
      // Keep a real turn active while the test attempts a duplicate service.
      setTimeout(() => send({ id: request.id, result: { stopReason: 'end_turn' } }), 1000);
      return;
    }
    default: result = {};
  }
  if (request.id !== undefined) send({ id: request.id, result });
});
process.on('SIGTERM', () => {
  if (process.env.FIXTURE_STOP) writeFileSync(process.env.FIXTURE_STOP, 'SIGTERM');
  process.exit(0);
});
