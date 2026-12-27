import { test, expect, type BrowserContext, type Page } from '@playwright/test';
import { clearAllLivePins, openPinComposer, waitForAgentReady } from './livemode-helpers';

async function openSecondTab(context: BrowserContext): Promise<Page> {
  const page = await context.newPage();
  await waitForAgentReady(page);
  return page;
}

test.describe('live-mode SSE — cross-tab comment fan-out', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('a pin saved in tab A appears in tab B without reload', async ({ page, context }) => {
    const tabB = await openSecondTab(context);
    await expect(tabB.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(0);

    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('cross-tab pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    await expect(tabB.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(1);
    await expect(tabB.locator('#commentsPanelBody .comment-body')).toContainText('cross-tab pin');
    await expect(tabB.locator('#commentsPanelCountBadge')).toHaveText('1');
  });

  test('a CLI-style reply (POST /api/comment/{id}/replies) fans out live', async ({ page, request }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('parent pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    const pinId = await row.getAttribute('data-comment-id');
    expect(pinId).toBeTruthy();

    const reply = await request.post(
      `/api/comment/${pinId}/replies?path=%2F`,
      { data: { body: 'reply via CLI' } },
    );
    expect(reply.ok()).toBeTruthy();

    const replyRow = page.locator(
      '#commentsPanelBody .hunkyard-live-comment-replies .hunkyard-live-comment-reply',
    ).first();
    await expect(replyRow).toBeVisible();
    await expect(replyRow.locator('.reply-body')).toContainText('reply via CLI');
  });

  test('deleting a pin in tab A removes its row + marker in tab B', async ({ page, context }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('to be deleted');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    const tabB = await openSecondTab(context);
    await expect(tabB.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(1);
    const ifrB = tabB.frameLocator('#hunkyardLiveIframe');
    await expect(ifrB.locator('.hunkyard-live-marker')).toHaveCount(1);

    // The delete button is hover-gated; dispatchEvent bypasses hover.
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.locator('.hunkyard-live-comment-delete').dispatchEvent('click');

    await expect(tabB.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(0);
    await expect(ifrB.locator('.hunkyard-live-marker')).toHaveCount(0);
  });
});
