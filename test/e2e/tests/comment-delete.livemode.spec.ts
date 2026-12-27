import { test, expect } from '@playwright/test';
import { clearAllLivePins, getIframe, openPinComposer } from './livemode-helpers';

test.describe('live-mode comment delete', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('delete button removes the row and the marker', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('to be deleted');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await expect(row).toBeVisible();
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);

    // Hover-gated affordance — dispatch directly.
    await row.locator('.hunkyard-live-comment-delete').dispatchEvent('click');

    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(0);
  });

  test('delete fires DELETE /api/comment/{id} with the right path query', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('delete API check');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    const pinId = await row.getAttribute('data-comment-id');
    expect(pinId).toBeTruthy();

    const deletePromise = page.waitForResponse((r) =>
      r.request().method() === 'DELETE'
      && r.url().includes(`/api/comment/${pinId}`)
      && r.url().includes('path=%2F'),
    );
    await row.locator('.hunkyard-live-comment-delete').dispatchEvent('click');
    const resp = await deletePromise;
    expect(resp.ok()).toBeTruthy();
  });
});
