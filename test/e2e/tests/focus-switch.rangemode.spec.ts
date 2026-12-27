import { test, expect } from '@playwright/test';
import { loadPage, clearAllComments } from './helpers';
import { ensureRangeFocus } from './range-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
  await ensureRangeFocus(request);
});

test('switch to working tree refreshes file list (via API)', async ({ page, request }) => {
  await loadPage(page);
  await expect(page.locator('.tree-file', { hasText: 'b.txt' })).toBeVisible();

  // The API call exercises the same endpoint and avoids depending on dynamic
  // stack data.
  const post = await request.post('/api/focus', {
    data: { kind: 'working_tree' },
  });
  expect(post.ok()).toBeTruthy();

  await expect(page.locator('.tree-file', { hasText: 'a.txt' })).toBeVisible({ timeout: 5_000 });
  await expect(page.locator('.tree-file', { hasText: 'c.txt' })).toBeVisible();
});
