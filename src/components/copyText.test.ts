// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from 'vitest';
import { copyText } from './copyText.js';

afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
});

describe('copyText', () => {
    it('uses the Clipboard API when it is there', async () => {
        const writeText = vi.fn().mockResolvedValue(undefined);
        vi.stubGlobal('navigator', { clipboard: { writeText } });
        await expect(copyText('SELECT 1')).resolves.toBe(true);
        expect(writeText).toHaveBeenCalledWith('SELECT 1');
    });

    it('falls back to execCommand when the Clipboard API refuses', async () => {
        vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } });
        const exec = vi.fn().mockReturnValue(true);
        (document as any).execCommand = exec;
        await expect(copyText('x')).resolves.toBe(true);
        expect(exec).toHaveBeenCalledWith('copy');
        expect(document.querySelector('textarea')).toBeNull();
    });

    it('reports failure instead of prompting', async () => {
        vi.stubGlobal('navigator', {});
        (document as any).execCommand = vi.fn().mockReturnValue(false);
        const prompt = vi.fn();
        vi.stubGlobal('prompt', prompt);
        await expect(copyText('x')).resolves.toBe(false);
        expect(prompt).not.toHaveBeenCalled();
    });
});
