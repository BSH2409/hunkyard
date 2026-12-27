import { test, expect } from '@playwright/test';
import { clearAllLivePins, getIframe, openPinComposer } from './livemode-helpers';

test.describe('live-mode markers — resolved pin visibility', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('resolving a pin in the panel hides its marker without reload', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('soon to be resolved');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);

    await page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first().click();

    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(0);
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(1);
  });

  test('reopening a resolved pin restores its marker without reload', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('toggle resolve');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);

    const resolveBtn = page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first();
    await resolveBtn.click();
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(0);

    await page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first().click();
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);
  });
});
