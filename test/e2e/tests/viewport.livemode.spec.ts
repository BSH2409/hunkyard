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

for (const font of ['the default font', 'a wide font']) {
  test(`phone headers keep the mode toggle beside the main button with ${font}`, async ({ page, request }) => {
    await clearAllLivePins(request);
    await page.setViewportSize({ width: 390, height: 844 });
    await waitForAgentReady(page);
    if (font === 'a wide font') {
      await page.addStyleTag({ content: ':root, [data-theme] { --hunkyard-font-body: "DejaVu Sans" !important; }' });
    }
    const toggle = page.locator('#liveModeToggle');
    const finish = page.locator('#finishBtn');
    for (const width of [320, 360, 375, 390]) {
      await page.setViewportSize({ width, height: 844 });
      await expect(toggle).toBeInViewport({ ratio: 1 });
      await expect(finish).toBeInViewport({ ratio: 1 });
      await expect.poll(async () => {
        const [a, b] = [await toggle.boundingBox(), await finish.boundingBox()];
        return a && b ? Math.abs(a.y + a.height / 2 - (b.y + b.height / 2)) : Infinity;
      }, `one row at ${width}px`).toBeLessThan(4);
      for (const control of [finish, ...await toggle.getByRole('button').all()]) {
        expect(await control.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    }
  });
}

test('desktop width entry preserves the side-by-side view and reports keyboard resize', async ({ page, request }) => {
  await clearAllLivePins(request);
  await page.setViewportSize({ width: 1440, height: 900 });
  await waitForAgentReady(page);
  await setViewportPreset(page, 'desktop');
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

test.describe('starting viewport without a saved size', () => {
  const pressed = (page: import('@playwright/test').Page, name: string) =>
    page.getByRole('group', { name: 'Viewport size' }).getByRole('button', { name, exact: true });

  test('a pane narrower than Desktop starts in Fit and saves no choice', async ({ page, context }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await waitForAgentReady(page);
    await expect(pressed(page, 'Fit')).toHaveAttribute('aria-pressed', 'true');
    const settings = (await context.cookies()).find((c) => c.name === 'hunkyard-settings');
    expect(decodeURIComponent(settings?.value ?? '')).not.toContain('live_viewport');
    await page.setViewportSize({ width: 2000, height: 900 });
    await page.reload();
    await expect(pressed(page, 'Desktop')).toHaveAttribute('aria-pressed', 'true');
  });

  test('a saved size wins over the pane width, and an automatic one stays put on resize', async ({ page }) => {
    await page.setViewportSize({ width: 2000, height: 900 });
    await waitForAgentReady(page);
    await expect(pressed(page, 'Desktop')).toHaveAttribute('aria-pressed', 'true');
    await page.setViewportSize({ width: 1100, height: 900 });
    await expect(page.locator('.hunkyard-live-iframe-frame')).toHaveCSS('width', '1280px');
    await setViewportPreset(page, 'desktop');
    await page.reload();
    await expect(pressed(page, 'Desktop')).toHaveAttribute('aria-pressed', 'true');
  });
});
