import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

// Every question about which media kind a content type is, or whether the viewer opens it, is
// answered in src/components/lightbox/mediaKind.js. This scans all of src/**/*.js (not only the
// lightbox files: blockGallery.js had its own copy of the filter) for a content-type prefix test
// anywhere else, so a viewer type check cannot slip back in.

const SRC = resolve(__dirname, '../..');
const DISPATCHER = 'components/lightbox/mediaKind.js';

// A prefix test on a media type: startsWith('image/'), /^(image|video)\//, /^image\//, ...
const PREFIX_TEST = /startsWith\(\s*['"`](image|video|audio)\/|\/\^\(?(image|video|audio)\b/;

// Genuine non-viewer uses, each justified. Keys are src-relative paths; the value says why the
// file may test a prefix.
const ALLOWED: Record<string, string> = {
  // Classifies files the user pastes or drops into an upload form, before any resource exists.
  'components/pasteUpload.js': 'client-side upload classification of pasted/dropped File objects',
  // Picks an image File for the custom thumbnail uploader; has nothing to do with the viewer.
  'components/customThumbnail.js': 'custom thumbnail picker accepts image Files only',
  // Picks the image Files a page scales down before it uploads them for an AI request.
  'components/pluginAgent/pictures.js': 'client-side scaling of picked File objects',
};

function jsFiles(dir: string): string[] {
  return readdirSync(dir).flatMap(name => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return jsFiles(path);
    return path.endsWith('.js') ? [path] : [];
  });
}

describe('content-type prefix checks', () => {
  it('only the dispatcher tests media type prefixes (plus the commented allow-list)', () => {
    const offenders: string[] = [];
    for (const file of jsFiles(SRC)) {
      const rel = relative(SRC, file).split('\\').join('/');
      if (rel === DISPATCHER || rel in ALLOWED) continue;
      readFileSync(file, 'utf8').split('\n').forEach((line, i) => {
        if (/^\s*(\/\/|\*|\/\*)/.test(line)) return;
        if (PREFIX_TEST.test(line)) offenders.push(`${rel}:${i + 1}: ${line.trim()}`);
      });
    }
    expect(offenders).toEqual([]);
  });

  it('keeps the allow-list honest: every entry still has a prefix test', () => {
    for (const rel of Object.keys(ALLOWED)) {
      expect(readFileSync(join(SRC, rel), 'utf8'), rel).toMatch(PREFIX_TEST);
    }
  });
});
