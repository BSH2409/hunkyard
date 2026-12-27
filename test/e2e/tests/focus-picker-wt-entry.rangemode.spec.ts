import { test, expect } from '@playwright/test';
import { loadPage, clearAllComments } from './helpers';

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
  await request.post('/api/focus', { data: { kind: 'working_tree' } });
});

test('stack chip and its ✕ exit are hidden in working-tree focus', async ({ page }) => {
  await loadPage(page);
  await expect(page.locator('.tree-file').first()).toBeVisible();
  await expect(page.locator('#stackChip')).toBeHidden();
  await expect(page.locator('#stackChipExit')).toBeHidden();
});
