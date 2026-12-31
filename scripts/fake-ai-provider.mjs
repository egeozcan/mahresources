// A stand-in for an AI provider, to try a plugin's request without a key or a bill.
// It speaks Chat Completions and answers with the first example that fits the schema
// the plugin asked for, or with the contents of a file.
//
//   node scripts/fake-ai-provider.mjs [port] [file with the answer]
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';

/** A value that fits a JSON Schema, plain enough to see on the page. */
export function example(schema, root = schema, depth = 0) {
  if (schema.$ref) schema = schema.$ref.slice(2).split('/').reduce((at, key) => at[key], root);
  if (schema.examples) return schema.examples[0];
  if ('const' in schema) return schema.const;
  if (schema.enum) return schema.enum[0];
  if (schema.anyOf || schema.oneOf) return example((schema.anyOf || schema.oneOf)[0], root, depth);
  const type = [schema.type].flat()[0];
  if (type === 'array') return depth > 4 ? [] : [example(schema.items || {}, root, depth + 1)];
  if (type === 'object') {
    const names = depth > 4 ? schema.required || [] : Object.keys(schema.properties || {});
    return Object.fromEntries(names.map((name) => [name, example(schema.properties[name], root, depth + 1)]));
  }
  if (type === 'integer' || type === 'number') return schema.minimum ?? 1;
  if (type === 'boolean') return true;
  if (type === 'null') return null;
  return { date: '2026-03-14', time: '15:30:00' }[schema.format] || 'Example'.slice(0, schema.maxLength);
}

/** The answer to a request: its schema stands at the end of the system message. */
export function answer(request) {
  const [system] = request.messages;
  const at = system.content.lastIndexOf('fits this JSON Schema');
  if (at < 0) return 'This is an example of an answer.';
  return JSON.stringify(example(JSON.parse(system.content.slice(system.content.indexOf('{', at)))));
}

/** Starts the server. `reply(request, response)` returns the answer's text, or answers by itself. */
export async function serve(port, reply = answer) {
  const server = createServer(async (request, response) => {
    let body = '';
    for await (const piece of request) body += piece;
    const content = await reply(JSON.parse(body), response);
    if (response.headersSent || response.destroyed) return;
    response.setHeader('Content-Type', 'application/json');
    response.end(JSON.stringify({
      choices: [{ message: { role: 'assistant', content }, finish_reason: 'stop' }],
      usage: { prompt_tokens: Math.ceil(body.length / 4), completion_tokens: Math.ceil(String(content).length / 4) },
    }));
  });
  await new Promise((resolve) => server.listen(port, '127.0.0.1', resolve));
  return server;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  const [port = 8099, file] = process.argv.slice(2);
  await serve(Number(port), file ? () => readFile(file, 'utf8') : answer);
  console.log(`Answering at http://127.0.0.1:${port}/v1`);
}
