import { test, expect } from '@playwright/test';
import { loadPage, clearAllComments } from './helpers';
import { ensureRangeFocus, rangeFixture } from './range-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
  await ensureRangeFocus(request);
});

test('✕ exit leaves range mode without opening the popover; Resume restores the previous range', async ({ page, request }) => {
  await loadPage(page);
  const start = await (await request.get('/api/session')).json();
  expect(start.focus.kind).toBe('range');
  const startHead = start.focus.head_sha;

  await expect(page.locator('.tree-file', { hasText: 'b.txt' })).toBeVisible();
  const exitBtn = page.locator('#stackChipExit');
  await expect(exitBtn).toBeVisible();
  await expect(exitBtn).toHaveAttribute('aria-label', /working tree/i);
  await expect(page.locator('#resumePrPill')).toBeHidden();
  const popover = page.locator('#stackPopover');
  await expect(popover).toBeHidden();

  await exitBtn.click();
  await expect(popover).toBeHidden();
  await expect.poll(async () => {
    const s = await (await request.get('/api/session')).json();
    return s.focus && s.focus.kind;
  }, { timeout: 5_000 }).toBe('working_tree');

  await expect(page.locator('.tree-file', { hasText: 'a.txt' })).toBeVisible({ timeout: 5_000 });
  await expect(page.locator('.tree-file', { hasText: 'c.txt' })).toBeVisible();
  await expect(page.locator('#resumePrPill')).toBeVisible({ timeout: 5_000 });

  await page.locator('#resumePrPill').click();
  await expect.poll(async () => {
    const s = await (await request.get('/api/session')).json();
    return s.focus.kind === 'range' ? s.focus.head_sha : '';
  }, { timeout: 5_000 }).toBe(startHead);
});

test('remote forge metadata is rejected in the local-only review', async ({ request }) => {
  const fixture = rangeFixture();
  const response = await request.post('/api/focus', { data: {
    kind: 'range', forge: 'github', change_number: 17,
    base_sha: fixture.base, head_sha: fixture.head, diff_scope: 'layer',
  } });
  expect(response.status()).toBe(403);
});
