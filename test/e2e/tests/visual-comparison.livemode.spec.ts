import { test, expect } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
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
  await expect(page.locator('.hunkyard-live-compare-btn + .hunkyard-live-comment-resolve')).toBeVisible();
  await page.getByRole('button', { name: 'Review changes' }).click();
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
  await comparison.getByRole('button', { name: 'Save round capture' }).click();
  const roundLink = comparison.getByRole('link', { name: 'Round 1 link' });
  await expect(roundLink).toBeVisible();
  const retainedURL = new URL((await roundLink.getAttribute('href'))!, page.url()).href;
  const historical = comparison.getByRole('img', { name: 'Retained capture' });
  const retainedImage = await historical.getAttribute('src');
  expect(retainedImage).toMatch(/^\/api\/attachments\//);

  await page.setViewportSize({ width: 390, height: 844 });
  const showCaptured = comparison.getByRole('button', { name: 'Captured', exact: true });
  await showCaptured.click();
  await expect(showCaptured).toHaveAttribute('aria-pressed', 'true');
  await expect(historical).toBeVisible();
  await expect(original).toBeHidden();
  await page.keyboard.press('Escape');
  await expect(comparison).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Review changes' })).toBeFocused();
  expect(await (await request.get(attachment)).body()).toEqual(originalBytes);
  const [saved] = await (await request.get('/api/file/comments?path=%2Fvisual-comparison')).json();
  expect(saved.pin_screenshot.file).toBe(pin.pin_screenshot.file);
  expect(saved.resolved).toBeUndefined();
  await expect(page.locator('#liveViewportToggle [data-viewport="desktop"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(app.locator('#visual-target')).toHaveCSS('background-color', 'rgb(24, 120, 50)');

  await expect(await request.put(css + '?revision=hidden')).toBeOK();
  await page.getByRole('button', { name: 'Review changes' }).click();
  await expect(original).toBeVisible();
  await comparison.getByRole('button', { name: 'Current', exact: true }).click();
  await expect(comparison.getByText('The target is missing or hidden on the current page.')).toBeVisible();
  await expect(current).toBeHidden();
  await comparison.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(comparison).toHaveCount(0);

  const publication = await publishFixtureReview(request);
  await expect(publication).toBeOK();
  const { batch } = await publication.json();
  expect(batch.comments[0].pin.captures).toEqual([expect.objectContaining({
    round: 1, current_url: new URL(retainedImage!, page.url()).href, url: retainedURL,
  })]);
  await expect(await signalRoundComplete(request)).toBeOK();
  await expect.poll(async () => {
    const [carried] = await (await request.get('/api/file/comments?path=%2Fvisual-comparison')).json();
    return carried?.carried_forward;
  }).toBe(true);

  await page.goto(retainedURL);
  await page.reload();
  await showCaptured.click();
  await expect(historical).toHaveAttribute('src', retainedImage!);
  await expect(historical).toBeVisible();
  await expect(comparison.getByRole('link', { name: 'Round 1 link' })).toBeVisible();
  await expect(page.locator('.hunkyard-live-comparison-frame')).toHaveCount(0);

  await expect(await request.put(css)).toBeOK();
  const capturePicker = comparison.getByRole('combobox', { name: 'Capture' });
  await capturePicker.selectOption({ label: 'Current page' });
  await comparison.getByRole('button', { name: 'Save round capture' }).click();
  const secondLink = comparison.getByRole('link', { name: 'Round 2 link' });
  await expect(secondLink).toBeVisible();
  expect(new URL((await secondLink.getAttribute('href'))!, page.url()).href).not.toBe(retainedURL);
  await capturePicker.selectOption({ label: 'Round 1' });
  await expect(historical).toHaveAttribute('src', retainedImage!);
});
