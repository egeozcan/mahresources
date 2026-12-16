// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest';
import { reductionBulkAction } from './resourceReductionBulk.js';

it('names a reduction after the saved group even when the heading omits it', () => {
  document.body.innerHTML = '<h1 id="page-title"><inline-edit data-raw-name="My Library"><strong>Draft</strong></inline-edit></h1>';
  const action = reductionBulkAction({ ownerId: 7 });
  action.post = vi.fn();
  action.submit();
  expect(action.post).toHaveBeenCalledWith(expect.objectContaining({
    name: expect.stringMatching(/^Duplicates in My Library, /),
  }));
});
