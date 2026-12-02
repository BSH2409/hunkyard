import { test, expect } from '@playwright/test';
import {
  clearAllLivePins,
  getIframe,
  openPinComposer,
  seedLivePin,
  setViewportPreset,
  waitForAgentReady,
} from './livemode-helpers';

test.describe('viewport — preset round-trip (Scenario 9)', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('marker re-resolves after viewport change', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);
    await setViewportPreset(page, 'mobile');
    // After viewport change the marker still tracks one element.
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toBeVisible();
  });
});

for (const size of [{ width: 375, height: 812 }, { width: 390, height: 844 }]) {
  test(`compact viewport control keeps the canvas usable at ${size.width}px`, async ({ page, request }) => {
    await clearAllLivePins(request);
    await seedLivePin(request, 'Check the heading.', { pathname: '/', css_selector: 'h1', tag_chain: ['H1'] });
    await page.setViewportSize(size);
    await waitForAgentReady(page);
    const viewport = page.getByRole('group', { name: 'Viewport size' });
    await expect(viewport.getByRole('button', { name: 'Fit', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(viewport).toBeInViewport({ ratio: 1 });
    await expect(page.locator('#finishBtn')).toBeInViewport({ ratio: 1 });
    const area = page.getByRole('button', { name: 'Area', exact: true });
    await expect(area).toBeInViewport({ ratio: 1 });
    await expect.poll(async () => {
      const modeBox = await area.boundingBox();
      const finishBox = await page.locator('#finishBtn').boundingBox();
      return modeBox && finishBox ? Math.abs(modeBox.y - finishBox.y) : Infinity;
    }).toBeLessThan(12);
    const frame = page.locator('.hunkyard-live-iframe-frame');
    await expect(frame).toBeInViewport({ ratio: 0.85 });
    await expect.poll(async () => (await frame.boundingBox())?.height).toBeGreaterThanOrEqual(size.width === 375 ? 280 : 310);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(size.width);

    await setViewportPreset(page, 'mobile');
    await expect(frame).toHaveCSS('width', '390px');
    const custom = viewport.getByRole('button', { name: 'Custom', exact: true });
    const presetSize = await viewport.boundingBox();
    await custom.click();
    await expect.poll(() => viewport.boundingBox()).toEqual(presetSize);
    await expect(custom).toBeHidden();
    await expect(viewport.getByText('px', { exact: true })).toBeVisible();
    const width = page.getByRole('spinbutton', { name: 'Width in pixels' });
    await expect(width).toBeFocused();
    await expect(width).toHaveValue('390');
    await width.fill('319');
    await expect(frame).toHaveCSS('width', '390px');
    await width.fill('512');
    await expect(frame).toHaveCSS('width', '512px');
    await expect(width).toBeInViewport({ ratio: 1 });
    await page.reload();
    await expect(viewport.getByRole('button', { name: 'Mobile', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(frame).toHaveCSS('width', '390px');
  });
}

test('desktop width entry preserves the side-by-side view and reports keyboard resize', async ({ page, request }) => {
  await clearAllLivePins(request);
  await page.setViewportSize({ width: 1440, height: 900 });
  await waitForAgentReady(page);
  const frame = page.locator('.hunkyard-live-iframe-frame');
  await expect(frame).toHaveCSS('width', '1280px');
  const viewport = page.getByRole('group', { name: 'Viewport size' });
  await expect(viewport).toBeInViewport({ ratio: 1 });
  const custom = viewport.getByRole('button', { name: 'Custom', exact: true });
  await custom.click();
  await expect(custom).toBeHidden();
  await expect(viewport.getByText('px', { exact: true })).toBeVisible();
  const width = page.getByRole('spinbutton', { name: 'Width in pixels' });
  await expect(width).toHaveValue('1280');
  await width.fill('640');
  await expect(frame).toHaveCSS('width', '640px');
  await expect(page.getByText('Comments', { exact: true })).toBeVisible();
  const handle = page.getByRole('separator', { name: 'Resize live viewport' });
  await handle.press('ArrowRight');
  await expect(width).toHaveValue('656');
  await expect(frame).toHaveCSS('width', '656px');
  await setViewportPreset(page, 'fit');
  await expect(width).toBeHidden();
  await expect(custom).toBeVisible();
});
