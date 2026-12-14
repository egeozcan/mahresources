import { afterEach, describe, expect, test, vi } from 'vitest';
import { settingRow } from './adminSettingsPage.js';

const GiB = 2 ** 30;

function uploadView(over: Record<string, unknown> = {}) {
  return {
    key: 'max_upload_size', label: 'Max upload size', type: 'int64', format: 'bytes', zeroMeans: 'unlimited',
    minNumeric: 1024, maxNumeric: 2 ** 40, allowZero: true, current: GiB, bootDefault: GiB, overridden: false,
    takesEffect: 'On the next upload.', ...over,
  };
}

function serve(respond: (body: any, method: string) => Response) {
  const fetcher = vi.fn(async (_url: string, options: RequestInit) => respond(JSON.parse(String(options.body)), String(options.method)));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}

afterEach(() => vi.unstubAllGlobals());

describe('settingRow', () => {
  test('shows sizes as people write them and starts clean', () => {
    const row: any = settingRow(uploadView());
    row.init();
    expect(row.value).toBe('1 GB');
    expect(row.dirty).toBe(false);
    expect(row.showReason).toBe(false);
    expect(row.currentText).toBe('1 GB');
    expect(row.inputType).toBe('text');
  });

  test('sends the normalized suffix and adopts the server view', async () => {
    const fetcher = serve(body => Response.json(uploadView({ current: 2 * GiB, overridden: true, updatedAt: new Date().toISOString(), reason: body.reason })));
    const row: any = settingRow(uploadView());
    row.init();
    row.value = '2GB';
    expect(row.dirty).toBe(true);
    expect(row.echo).toBe('= 2 GB (2,147,483,648 bytes)');
    await row.save();
    expect(JSON.parse(String(fetcher.mock.calls[0][1].body)).value).toBe('2G');
    expect(row.value).toBe('2 GB');
    expect(row.overridden).toBe(true);
    expect(row.dirty).toBe(false);
    expect(row.flash).toMatch(/^Saved at .+\. On the next upload\.$/);
  });

  test('a save that changes nothing leaves the row clean', async () => {
    serve(() => Response.json(uploadView({ overridden: true })));
    const row: any = settingRow(uploadView());
    row.init();
    row.value = '1G';
    expect(row.dirty).toBe(false);
    await row.save();
    expect(row.dirty).toBe(false);
    expect(row.value).toBe('1 GB');
  });

  test('humanizes out-of-bounds and parse errors', async () => {
    serve(() => Response.json({ error: 'value 1 out of bounds [1024, 1099511627776]' }, { status: 400 }));
    const row: any = settingRow(uploadView());
    row.init();
    row.value = '1';
    await row.save();
    expect(row.error).toBe('Out of bounds: allowed 1 KB to 1 TB, or 0 for unlimited.');
    expect(row.describeError('strconv.ParseInt: parsing "1.5": invalid syntax')).toBe('Not a size we recognise. Try 512MB or 2GB.');
    expect(row.describeError('value "9999999999T" is too large')).toBe('Too large: allowed 1 KB to 1 TB, or 0 for unlimited.');
    row.value = '2';
    expect(row.echo).toBe('= 2 bytes');
  });

  test('flags round-trip as 1/0 from a checkbox', async () => {
    const fetcher = serve(body => Response.json({ key: 'docs_links_disabled', type: 'int', current: Number(body.value), bootDefault: 0, overridden: true }));
    const row: any = settingRow({ key: 'docs_links_disabled', type: 'int', format: 'flag', current: 0, bootDefault: 0, minNumeric: 0, maxNumeric: 1 });
    row.init();
    expect(row.checked).toBe(false);
    row.checked = true;
    expect(row.dirty).toBe(true);
    await row.save();
    expect(JSON.parse(String(fetcher.mock.calls[0][1].body)).value).toBe('1');
    expect(row.checked).toBe(true);
    expect(row.dirty).toBe(false);
    expect(row.currentText).toBe('On');
  });

  test('durations show whole days, send hours, and echo', () => {
    const row: any = settingRow({ key: 'export_retention', type: 'duration', current: 24 * 3600e9, bootDefault: 24 * 3600e9, minNumeric: 60e9, maxNumeric: 30 * 24 * 3600e9 });
    row.init();
    expect(row.value).toBe('1d');
    row.value = '7d';
    expect(row.sendText).toBe('168h');
    expect(row.echo).toBe('= 7 days');
    row.value = '7 days';
    expect(row.echo).toBe('Not a duration we recognise. Try 30s, 5m, 2h or 7d.');
  });

  test('reset adopts the startup default', async () => {
    serve((_body, method) => Response.json(uploadView({ current: GiB, overridden: false })));
    const row: any = settingRow(uploadView({ current: 2 * GiB, overridden: true }));
    row.init();
    expect(row.showReason).toBe(true);
    await row.reset();
    expect(row.overridden).toBe(false);
    expect(row.value).toBe('1 GB');
    expect(row.flash).toMatch(/^Reset to the startup default at .+\.$/);
  });
});
