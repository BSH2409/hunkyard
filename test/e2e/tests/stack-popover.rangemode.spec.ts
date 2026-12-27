import { test, expect } from '@playwright/test';
import { loadPage, clearAllComments } from './helpers';
import { ensureStackedFocus } from './range-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
  await ensureStackedFocus(request);
});

test('chip is visible in stacked focus and shows current entry label', async ({ page }) => {
  await loadPage(page);
  const chip = page.locator('#stackChip');
  await expect(chip).toBeVisible({ timeout: 5_000 });
  await expect(page.locator('#stackChipLabel')).not.toHaveText(/^$/);
});

test('popover toggles from the chip and closes on Escape and outside click', async ({ page }) => {
  await loadPage(page);
  const chipBtn = page.locator('#stackChipBtn');
  const popover = page.locator('#stackPopover');
  await expect(chipBtn).toBeVisible({ timeout: 5_000 });
  await expect(popover).toBeHidden();

  await chipBtn.click();
  await expect(popover).toBeVisible();
  await chipBtn.click();
  await expect(popover).toBeHidden();

  await chipBtn.click();
  await expect(popover).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(popover).toBeHidden();

  await chipBtn.click();
  await expect(popover).toBeVisible();
  await page.locator('body').click({ position: { x: 5, y: 5 } });
  await expect(popover).toBeHidden();
});

test('current entry is a non-clickable span marked aria-current', async ({ page }) => {
  await loadPage(page);
  await page.locator('#stackChipBtn').click();
  // The current row is a <span> (not a <button>) so it can't be clicked through
  // to itself.
  const current = page.locator('#stackPopover .stack-popover-current').filter({ hasNotText: /full stack/i });
  await expect(current).toBeVisible();
  const tag = await current.evaluate((el) => el.tagName.toLowerCase());
  expect(tag).toBe('span');
  await expect(current).toHaveAttribute('aria-current', 'page');
});

test('default-branch entry is a non-interactive root marker (no click action)', async ({ page, request }) => {
  await loadPage(page);
  await page.locator('#stackChipBtn').click();
  const db = page.locator('#stackPopover .stack-popover-default');
  await expect(db).toBeVisible();
  // It must NOT be a button — scope switching is the diff-area toggle's job.
  const tag = await db.evaluate((el) => el.tagName.toLowerCase());
  expect(tag).toBe('span');
  const before = await (await request.get('/api/session')).json();
  const beforeScope = before.focus.diff_scope;
  await db.click();
  await expect.poll(async () => {
    const r = await request.get('/api/session');
    return (await r.json()).focus.diff_scope;
  }, { timeout: 1_500 }).toBe(beforeScope);
});

test('default branch is rendered ONCE (no ghost duplicate stack entry)', async ({ page }) => {
  await loadPage(page);
  await page.locator('#stackChipBtn').click();
  // Popover initially renders "Loading…"; wait for real items so allTextContents()
  // doesn't snapshot the empty pre-fetch DOM.
  await expect(page.locator('#stackPopover .stack-popover-item').first()).toBeVisible();
  const allLabels = await page.locator('#stackPopover .stack-popover-label').allTextContents();
  const mainCount = allLabels.filter((s) => s.trim() === 'stack root: main').length;
  expect(mainCount).toBe(1);
});

test('popover shows target/base markers and range highlighting in layer scope', async ({ page }) => {
  await loadPage(page);
  await page.locator('#stackChipBtn').click();
  await expect(page.locator('#stackPopover .stack-popover-item').first()).toBeVisible();

  await expect(page.locator('#stackPopover .stack-popover-marker-target')).toHaveCount(1);
  await expect(page.locator('#stackPopover .stack-popover-marker-base')).toHaveCount(1);
  await expect(page.locator('#stackPopover .stack-popover-in-range')).toHaveCount(2);
});

test('full stack mode highlights stack root in compare range', async ({ page, request }) => {
  await loadPage(page);
  await page.locator('#stackChipBtn').click();
  const fullStack = page.locator('#stackPopover [data-action="scope"][data-diff-scope="full_stack"]');
  await expect(fullStack).toBeVisible();
  await fullStack.click();

  await expect.poll(async () => {
    const r = await request.get('/api/session');
    return (await r.json()).focus.diff_scope;
  }, { timeout: 5_000 }).toBe('full_stack');

  await page.locator('#stackChipBtn').click();
  await expect(page.locator('#stackPopover .stack-popover-default')).toHaveClass(/stack-popover-in-range/);
  await expect(page.locator('#stackPopover .stack-popover-default .stack-popover-marker-base')).toHaveCount(0);
});

test('stack entries display short commit hashes', async ({ page }) => {
  await loadPage(page);
  await page.locator('#stackChipBtn').click();
  await expect(page.locator('#stackPopover .stack-popover-item .stack-popover-sha').first()).toHaveText(/^[0-9a-f]{7}$/i);
});
