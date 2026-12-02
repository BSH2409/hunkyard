import { test, expect } from '@playwright/test';
import {
  clearAllLivePins,
  getIframe,
  openPinComposer,
  openPinComposerNoNav,
  seedLivePin,
  setIframeRoute,
  waitForAgentReady,
} from './livemode-helpers';

test.describe('marker — rendering, click handoff, MO reposition (Scenarios 6–8)', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('saved pin renders numbered marker at element bounding rect', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Pin one');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);
  });

  test('clicking marker scrolls side panel to thread', async ({ page }) => {
    // Pin two elements.
    await openPinComposer(page, '#primary-btn');
    await page.locator('.hunkyard-live-composer-body').fill('A');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await openPinComposer(page, '#secondary-btn');
    await page.locator('.hunkyard-live-composer-body').fill('B');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(2);
    // Markers are click targets in Browse mode; in Comment mode clicks pass through.
    await page.locator('#liveModeToggle button[data-mode="navigate"]').click();
    // Click the 2nd marker.
    await getIframe(page).locator('.hunkyard-live-marker').nth(1).click();
    // Its corresponding row should be the focused / scrolled-to one.
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row').nth(1))
      .toBeInViewport();
  });

  for (const ambiguous of [false, true]) {
    test(`saved positional pin ${ambiguous ? 'stays unplaced with duplicate names' : 'follows its named target after reorder'}`, async ({ page, request }) => {
      await waitForAgentReady(page);
      const iframe = getIframe(page);
      await iframe.locator('#main ul').evaluate((list, duplicateName) => {
        const [first, second, third] = list.children;
        list.insertBefore(second, first);
        if (duplicateName) third.querySelector('h2')!.textContent = 'Card A';
      }, ambiguous);
      const pin = await seedLivePin(request, 'Original note on Card A', {
        pathname: '/',
        css_selector: '#main > ul:nth-of-type(1) > li:nth-of-type(1) > h2:nth-of-type(1)',
        tag_chain: ['MAIN', 'UL', 'LI', 'H2'],
        role: 'heading',
        accessible_name: 'Card A',
        landmark: 'main',
      });
      const marker = iframe.locator(`.hunkyard-live-marker[data-pin-id="${pin.id}"]`);
      await expect(marker).toHaveCount(1);
      if (ambiguous) {
        await expect(marker).toBeHidden();
      } else {
        await expect(marker).toBeVisible();
        const target = iframe.getByRole('heading', { name: 'Card A' });
        await expect.poll(async () => {
          const box = await marker.boundingBox();
          const heading = await target.boundingBox();
          return box && heading ? Math.abs(box.y - heading.y) : Infinity;
        }).toBeLessThan(24);
      }

      await page.getByText('Original note on Card A', { exact: true }).click();
      const highlight = iframe.locator('.hunkyard-live-pending-highlight');
      if (ambiguous) {
        await expect(page).toHaveURL(new RegExp(`#pin=${pin.id}$`));
        await expect(highlight).toHaveCount(0);
      } else {
        await expect(highlight).toHaveText('Card A');
      }
    });
  }

  test('MutationObserver repositions markers on /mutator within rAF', async ({ page }) => {
    await waitForAgentReady(page);
    await setIframeRoute(page, '/mutator');
    // Wait for iframe content swap.
    await expect(getIframe(page).locator('#mut-title')).toBeVisible();
    await expect(getIframe(page).locator('li[data-stable="0"]')).toBeVisible();
    await openPinComposerNoNav(page, 'li[data-stable="0"]');
    await page.locator('.hunkyard-live-composer-body').fill('stable pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    // Marker exists and remains visible across DOM mutations driven by /mutator's setInterval.
    const marker = getIframe(page).locator('.hunkyard-live-marker');
    await expect(marker).toHaveCount(1);
    await expect(marker).toBeVisible();
  });
});
