import { test, expect, createCliRunner } from '../../fixtures/cli.fixture';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

// The CLI columns of the statistics surfaces table: the three queries from the
// accepted plan through `mr mrql` (run, --json, explain, export), against five
// uploaded files of 1, 4, 6, 12 and 3 MiB. Every query filters on a name
// prefix, so other specs' data in the same worker server cannot change a number.

const MIB = 1024 * 1024;
const SIZES = [1, 4, 6, 12, 3];
const suffix = Date.now();
const prefix = `mrqlstat-${suffix}`;
const scope = `name ~ "${prefix}-*"`;

interface ColumnInfo {
  name: string;
  role: string;
  kind: string;
  binWidth?: number;
  unit?: string;
  measure?: string;
}
interface Grouped {
  mode: string;
  columns: string[];
  columnInfo: ColumnInfo[];
  rows: Record<string, number | string | null>[];
  truncated?: boolean;
}

test.describe.serial('mr mrql statistics', () => {
  let tmpDir: string;

  test.beforeAll(() => {
    const cli = createCliRunner();
    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mrql-stat-'));
    const tagA = cli.runJson<{ ID: number }>('tag', 'create', '--name', `${prefix}-a`).ID;
    const tagB = cli.runJson<{ ID: number }>('tag', 'create', '--name', `${prefix}-b`).ID;
    const tagsFor = [[], [tagA], [tagA, tagB], [], [tagB]];
    SIZES.forEach((mib, i) => {
      const file = path.join(tmpDir, `f${i}.bin`);
      fs.writeFileSync(file, Buffer.alloc(mib * MIB, i + 1));
      const created = cli.runJson<{ ID: number } | { ID: number }[]>('resource', 'upload', file, '--name', `${prefix}-${i}`, '--meta', JSON.stringify({ n: (i + 1) * 10 }));
      const id = Array.isArray(created) ? created[0].ID : created.ID;
      if (tagsFor[i].length) cli.runOrFail('resources', 'add-tags', '--ids', String(id), '--tags', tagsFor[i].join(','));
    });
  });

  test.afterAll(() => {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  });

  const run = (cli: ReturnType<typeof createCliRunner>, query: string): Grouped =>
    JSON.parse(cli.runOrFail('mrql', query, '--json').stdout);

  test('Q1 summary: one row, columns and columnInfo in query order', async ({ cli }) => {
    const out = run(cli, `type = resource AND ${scope} COUNT() MEDIAN(fileSize) STDDEV(meta.n) HAVING COUNT() >= 1`);
    expect(out.mode).toBe('aggregated');
    expect(out.columns).toEqual(['count', 'median_fileSize', 'stddev_meta.n']);
    expect(out.columnInfo.map((c) => c.name)).toEqual(out.columns);
    expect(out.columnInfo[1]).toMatchObject({ role: 'aggregate', kind: 'number', measure: 'value', unit: 'bytes' });
    expect(out.rows).toHaveLength(1);
    expect(out.rows[0].count).toBe(5);
    expect(out.rows[0]['median_fileSize']).toBe(4 * MIB);
    // sample standard deviation of 10, 20, 30, 40, 50
    expect(out.rows[0]['stddev_meta.n'] as number).toBeCloseTo(Math.sqrt(250), 9);
    expect(out.truncated).toBeFalsy();
  });

  test('Q2 bins: columnInfo carries the bin width, the table prints whole numbers', async ({ cli }) => {
    const query = `type = resource AND ${scope} GROUP BY BIN(fileSize, 5mb) COUNT() PERCENT()`;
    const out = run(cli, query);
    expect(out.columns).toEqual(['bin_fileSize', 'count', 'percent']);
    expect(out.columnInfo[0]).toMatchObject({ role: 'key', kind: 'bin', binWidth: 5 * MIB, unit: 'bytes' });
    expect(out.columnInfo[2]).toMatchObject({ measure: 'percent', unit: 'percent' });
    expect(out.rows.map((r) => [r.bin_fileSize, r.count, r.percent])).toEqual([
      [0, 3, 60],
      [5 * MIB, 1, 20],
      [10 * MIB, 1, 20],
    ]);
    const table = cli.runOrFail('mrql', query).stdout;
    expect(table).toContain(String(10 * MIB));
    expect(table).not.toMatch(/e\+\d/);
    const header = table.split('\n')[0].toLowerCase();
    expect(header.indexOf('bin_filesize')).toBeLessThan(header.indexOf('count'));
    expect(header.indexOf('count')).toBeLessThan(header.indexOf('percent'));
  });

  test('Q3 .count key with PERCENT_IF', async ({ cli }) => {
    const out = run(cli, `type = resource AND ${scope} GROUP BY tags.count COUNT() PERCENT_IF(tags IS EMPTY) ORDER BY tags.count`);
    expect(out.columns).toEqual(['tags.count', 'count', 'percent_if_tags']);
    expect(out.columnInfo[0]).toMatchObject({ role: 'key', kind: 'number' });
    expect(out.rows.map((r) => [r['tags.count'], r.count, r.percent_if_tags])).toEqual([
      [0, 2, 100],
      [1, 2, 0],
      [2, 1, 0],
    ]);
  });

  test('a NULL cell prints as (null)', async ({ cli }) => {
    const table = cli.runOrFail('mrql', `type = resource AND ${scope} GROUP BY BIN(meta.missing, 1) COUNT()`).stdout;
    expect(table).toContain('(null)');
    expect(table).not.toContain('<nil>');
  });

  test('a LIMIT that cuts rows reports truncated', async ({ cli }) => {
    const query = `type = resource AND ${scope} GROUP BY fileSize COUNT() ORDER BY fileSize LIMIT 2`;
    const out = run(cli, query);
    expect(out.rows).toHaveLength(2);
    expect(out.truncated).toBe(true);
    const exact = run(cli, `type = resource AND ${scope} GROUP BY fileSize COUNT() ORDER BY fileSize LIMIT 5`);
    expect(exact.rows).toHaveLength(5);
    expect(exact.truncated).toBeFalsy();
  });

  test('explain: a summary has no GROUP BY, a keyed query has one', async ({ cli }) => {
    const summary = cli.runOrFail('mrql', 'explain', `type = resource AND ${scope} COUNT() MEDIAN(fileSize)`).stdout;
    expect(summary).not.toContain('GROUP BY');
    const keyed = cli.runOrFail('mrql', 'explain', `type = resource AND ${scope} GROUP BY BIN(fileSize, 5mb) COUNT()`).stdout;
    expect(keyed).toContain('GROUP BY');
  });

  test('export csv: the header is the output keys in query order', async ({ cli }) => {
    const out = cli.runOrFail('mrql', 'export', `type = resource AND ${scope} GROUP BY tags.count COUNT() PERCENT()`, '--format', 'csv').stdout;
    expect(out.split('\n')[0].trim()).toBe('tags.count,count,percent');
  });
});
