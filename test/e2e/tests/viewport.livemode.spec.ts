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
    const viewport = page.getByRole('combobox', { name: 'Viewport size' });
    await expect(viewport).toHaveValue('fit');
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

    await viewport.selectOption('mobile');
    await expect(frame).toHaveCSS('width', '390px');
    await viewport.selectOption('edit-width');
    const editor = page.getByRole('dialog', { name: 'Custom viewport width' });
    const width = editor.getByRole('spinbutton', { name: 'Width in pixels' });
    await expect(width).toBeFocused();
    await expect(width).toHaveValue('390');
    await width.fill('319');
    await width.press('Enter');
    await expect(editor).toBeVisible();
    await expect(frame).toHaveCSS('width', '390px');
    await width.fill('512');
    await width.press('Enter');
    await expect(editor).toBeHidden();
    await expect(viewport).toBeFocused();
    await expect(viewport.locator('option:checked')).toHaveText('512 px');
    await expect(frame).toHaveCSS('width', '512px');
    await viewport.selectOption('edit-width');
    await expect(width).toHaveValue('512');
    await width.press('Escape');
    await expect(viewport).toBeFocused();
    await expect(frame).toHaveCSS('width', '512px');
    await page.reload();
    await expect(viewport).toHaveValue('mobile');
    await expect(frame).toHaveCSS('width', '390px');
  });
}

test('desktop width entry preserves the side-by-side view and reports keyboard resize', async ({ page, request }) => {
  await clearAllLivePins(request);
  await page.setViewportSize({ width: 1440, height: 900 });
  await waitForAgentReady(page);
  const frame = page.locator('.hunkyard-live-iframe-frame');
  await expect(frame).toHaveCSS('width', '1280px');
  const customWidth = page.getByRole('button', { name: 'Custom viewport width' });
  await expect(customWidth).toBeInViewport({ ratio: 1 });
  await customWidth.click();
  const editor = page.getByRole('dialog', { name: 'Custom viewport width' });
  const width = editor.getByRole('spinbutton', { name: 'Width in pixels' });
  await expect(width).toHaveValue('1280');
  await width.fill('640');
  await editor.getByRole('button', { name: 'Apply', exact: true }).click();
  await expect(customWidth).toBeFocused();
  await expect(customWidth).toHaveText('640 px');
  await expect(page.getByText('Comments', { exact: true })).toBeVisible();
  const handle = page.getByRole('separator', { name: 'Resize live viewport' });
  await handle.press('ArrowRight');
  await expect(customWidth).toHaveText('656 px');
  await expect(frame).toHaveCSS('width', '656px');
});
