import { test, expect } from '@playwright/test';
import {
  clearAllLivePins, getIframe, openPinComposerNoNav, setIframeRoute, setViewportPreset, waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('compares a stylesheet-only change at the saved viewport without replacing evidence', async ({ page, request }) => {
  await waitForAgentReady(page);
  const app = getIframe(page);
  const css = await app.locator('body').evaluate(() => new URL('/visual-comparison.css', location.href).href);
  await expect(await request.put(css)).toBeOK();
  await setViewportPreset(page, 'mobile');
  await setIframeRoute(page, '/visual-comparison');
  await openPinComposerNoNav(page, '#visual-target');
  const viewport = await app.locator('body').evaluate(() => ({ width: innerWidth, height: innerHeight }));
  await page.getByRole('textbox', { name: 'Live comment' }).fill('Check the save button color.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Live comment' })).toHaveCount(0);
  const [pin] = await (await request.get('/api/file/comments?path=%2Fvisual-comparison')).json();
  expect(pin.pin_screenshot.viewport).toEqual(expect.objectContaining(viewport));
  const attachment = '/api/attachments/' + pin.pin_screenshot.file;
  const originalBytes = await (await request.get(attachment)).body();

  await expect(await request.put(css + '?revision=current')).toBeOK();
  await setViewportPreset(page, 'desktop');
  await page.getByRole('button', { name: 'Compare with current' }).click();
  const comparison = page.getByRole('dialog', { name: 'Visual comparison' });
  const original = comparison.getByRole('img', { name: 'Original capture' });
  const current = comparison.getByRole('img', { name: 'Current capture' });
  await expect(original).toBeVisible();
  await expect(current).toBeVisible();
  await expect(comparison.getByText(viewport.width + ' × ' + viewport.height, { exact: false }).last()).toBeVisible();
  const colors = await comparison.locator('img').evaluateAll((images, rect) =>
    Promise.all(images.map(async (element) => {
      const image = element as HTMLImageElement;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.naturalWidth;
      canvas.height = image.naturalHeight;
      const context = canvas.getContext('2d')!;
      context.drawImage(image, 0, 0);
      return Array.from(context.getImageData(rect.x + 14, rect.y + 14, 1, 1).data);
    })), pin.pin_screenshot.marker_rect);
  expect(colors).toEqual([[24, 120, 50, 255], [35, 72, 190, 255]]);

  await page.setViewportSize({ width: 390, height: 844 });
  const showCurrent = comparison.getByRole('button', { name: 'Current', exact: true });
  await showCurrent.click();
  await expect(showCurrent).toHaveAttribute('aria-pressed', 'true');
  await expect(current).toBeVisible();
  await expect(original).toBeHidden();
  await page.keyboard.press('Escape');
  await expect(comparison).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Compare with current' })).toBeFocused();
  expect(await (await request.get(attachment)).body()).toEqual(originalBytes);
  const [saved] = await (await request.get('/api/file/comments?path=%2Fvisual-comparison')).json();
  expect(saved.pin_screenshot.file).toBe(pin.pin_screenshot.file);
  expect(saved.resolved).toBeUndefined();
  await expect(page.locator('#liveViewportToggle [data-viewport="desktop"]')).toHaveClass(/active/);
  await expect(app.locator('#visual-target')).toHaveCSS('background-color', 'rgb(24, 120, 50)');

  await expect(await request.put(css + '?revision=hidden')).toBeOK();
  await page.getByRole('button', { name: 'Compare with current' }).click();
  await expect(original).toBeVisible();
  await comparison.getByRole('button', { name: 'Current', exact: true }).click();
  await expect(comparison.getByText('The target is missing or hidden on the current page.')).toBeVisible();
  await expect(current).toBeHidden();
  await comparison.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(comparison).toHaveCount(0);
});
