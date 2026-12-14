import * as path from 'path';
import { test, expect, createCliRunner } from '../../fixtures/cli.fixture';
import { StdioClient as BridgeClient, assertBinaryIsFresh } from '../../helpers/mcp-bridge-client';

/**
 * Drives `mr mcp` the way an MCP client does (see helpers/mcp-bridge-client.ts).
 * A destructive call reaches the client as an elicitation/create request from
 * the bridge, which the test answers.
 */
const binary = process.env.CLI_PATH || path.resolve(__dirname, '../../../mr');
class StdioClient extends BridgeClient {
  constructor(serverUrl: string, answer: 'accept' | 'decline') {
    super(binary, serverUrl, answer);
  }
}

test.beforeAll(() => {
  if (!process.env.CLI_PATH) assertBinaryIsFresh(binary, path.resolve(__dirname, '../../../cmd/mr'));
});

test.describe('mr mcp', () => {
  test('lists tools and forwards a read', async ({ workerServer }) => {
    const cli = createCliRunner();
    const name = `mcp-e2e-read-${Date.now()}`;
    const note = JSON.parse(cli.runOrFail('note', 'create', '--name', name, '--json').stdout);

    const client = new StdioClient(`http://127.0.0.1:${workerServer.port}`, 'accept');
    try {
      const init = await client.initialize();
      expect(init.result.serverInfo.name).toBe('mahresources');

      const list = await client.request('tools/list');
      const names = list.result.tools.map((t: any) => t.name);
      expect(names).toEqual(expect.arrayContaining(['search', 'get_note', 'delete', 'call_operation']));

      const got = await client.request('tools/call', { name: 'get_note', arguments: { id: note.ID } });
      expect(got.result.isError).toBeFalsy();
      expect(got.result.content[0].text).toContain(name);
    } finally {
      client.close();
    }
  });

  test('a delete runs only after the user confirms', async ({ workerServer }) => {
    const cli = createCliRunner();
    const declinedName = `mcp-e2e-declined-${Date.now()}`;
    const acceptedName = `mcp-e2e-accepted-${Date.now()}`;
    const declined = JSON.parse(cli.runOrFail('note', 'create', '--name', declinedName, '--json').stdout);
    const accepted = JSON.parse(cli.runOrFail('note', 'create', '--name', acceptedName, '--json').stdout);
    const url = `http://127.0.0.1:${workerServer.port}`;

    const no = new StdioClient(url, 'decline');
    try {
      await no.initialize();
      const res = await no.request('tools/call', { name: 'delete', arguments: { entity: 'note', id: declined.ID } });
      expect(res.result.content[0].text).toContain('Cancelled');
      expect(no.elicitations).toHaveLength(1);
      expect(no.elicitations[0]).toContain(declinedName);
    } finally {
      no.close();
    }
    expect(cli.run('note', 'get', String(declined.ID), '--json').exitCode).toBe(0);

    const yes = new StdioClient(url, 'accept');
    try {
      await yes.initialize();
      const res = await yes.request('tools/call', { name: 'delete', arguments: { entity: 'note', id: accepted.ID } });
      expect(res.result.isError).toBeFalsy();
      expect(yes.elicitations[0]).toContain(acceptedName);
    } finally {
      yes.close();
    }
    expect(cli.run('note', 'get', String(accepted.ID), '--json').exitCode).not.toBe(0);
  });
});
