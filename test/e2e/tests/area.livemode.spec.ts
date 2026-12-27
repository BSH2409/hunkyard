import { test, expect } from '@playwright/test';
import { publishFixtureReview } from './helpers';
import { clearAllLivePins, getIframe, setViewportPreset, waitForAgentReady } from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('draws an area over elements and whitespace and reopens its captured evidence', async ({ page, request }) => {
  await waitForAgentReady(page);
  const area = page.getByRole('button', { name: 'Area', exact: true });
  await area.click();
  const frame = page.locator('#hunkyardLiveIframe');
  const box = (await frame.boundingBox())!;
  await page.mouse.move(box.x + 36, box.y + 80);
  await page.mouse.down();
  await page.mouse.move(box.x + 278, box.y + 203, { steps: 6 });
  await expect(getIframe(page).locator('.hunkyard-area-outline')).toBeVisible();
  await page.mouse.up();
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('The spacing across this area should be consistent.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);
  const [pin] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(pin.dom_anchor.area.bounds).toEqual({ x: 36, y: 80, width: 242, height: 123 });
  expect(pin.dom_anchor.css_selector).toBe('');
  expect(pin.pin_screenshot.marker_rect).toEqual(pin.dom_anchor.area.bounds);
  await setViewportPreset(page, 'mobile');
  const attachment = page.getByRole('button', { name: 'View area', exact: true });
  await expect(attachment.locator('.hunkyard-live-evidence-eye svg')).toBeVisible();
  await expect(attachment.locator('.hunkyard-live-thumbnail-crop')).toHaveCSS('aspect-ratio', '274 / 155');
  await expect(attachment).toHaveCSS('height', '120px');
  await page.getByRole('button', { name: 'Collapse all', exact: true }).click();
  await expect(attachment).toBeHidden();
  await page.getByRole('button', { name: 'Expand all', exact: true }).click();
  await expect(attachment).toBeVisible();
  await attachment.click();
  const evidence = page.getByRole('dialog', { name: 'Area evidence' });
  await expect(evidence.getByRole('img', { name: 'Captured review area' })).toBeVisible();
  await expect(evidence.getByRole('img', { name: 'Captured review area' }))
    .toHaveJSProperty('naturalWidth', pin.pin_screenshot.width);
  await expect(evidence.getByText(/242 × 123/)).toBeVisible();
  await evidence.getByRole('img').click();
  await expect(evidence).toBeVisible();
  await page.mouse.click(4, 4);
  await expect(evidence).toBeHidden();
  await expect(attachment).toBeFocused();
  await attachment.click();
  await expect(getIframe(page).locator('.hunkyard-area-outline')).toHaveCount(0);
  await page.reload();
  await expect(evidence.getByRole('img', { name: 'Captured review area' })).toBeVisible();

  const publication = await publishFixtureReview(request);
  await expect(publication).toBeOK();
  const { batch } = await publication.json();
  expect(batch.comments[0].pin.area).toEqual(pin.dom_anchor.area);
});

test('supports keyboard corners, restores Browse on Escape, and keeps bounds if capture fails', async ({ page, request }) => {
  await waitForAgentReady(page);
  const app = getIframe(page);
  const area = page.getByRole('button', { name: 'Area', exact: true });
  const browse = page.getByRole('button', { name: 'Browse', exact: true });
  const picker = app.locator('.hunkyard-area-picker');
  await browse.click();
  await area.press('Enter');
  await expect(picker).toBeFocused();
  await picker.press('Enter');
  await picker.press('ArrowRight');
  await picker.press('Escape');
  await expect(picker).toHaveCount(0);
  await expect(browse).toHaveAttribute('aria-pressed', 'true');
  await expect(area).toBeFocused();
  await expect(page.getByRole('textbox', { name: 'Live comment' })).toHaveCount(0);

  await app.locator('body').evaluate(() => Reflect.deleteProperty(window, 'snapdom'));
  await area.press('Enter');
  await picker.press('Enter');
  await picker.press('Shift+ArrowRight');
  await picker.press('Shift+ArrowDown');
  await picker.press('Enter');
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Keep the area even if the screenshot cannot be captured.');
  await expect(page.getByText('Screenshot unavailable', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);
  const [pin] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(pin.dom_anchor.area.bounds).toEqual(expect.objectContaining({ width: 32, height: 32 }));
  expect(pin.screenshot_status).toBe('failed');
  await page.getByRole('button', { name: 'View area', exact: true }).click();
  const evidence = page.getByRole('dialog', { name: 'Area evidence' });
  await expect(evidence.getByText(/32 × 32/)).toBeVisible();
  await expect(evidence.getByText(/Screenshot unavailable/)).toBeVisible();
});

test('keeps the focus in thread search when the page handles the mode change late', async ({ page }) => {
  await page.addInitScript(() => {
    if (window === window.top) return;
    const modes: string[] = [];
    Object.assign(window, { handledModes: modes });
    const listen = window.addEventListener.bind(window) as (type: string, listener: EventListener, options?: unknown) => void;
    window.addEventListener = ((type: string, listener: EventListener, options?: unknown) => {
      if (type !== 'message') return listen(type, listener, options);
      listen(type, event => setTimeout(() => {
        listener(event);
        const message = (event as MessageEvent).data;
        if (message?.type === 'set-mode') modes.push(message.value);
      }, 150), options);
    }) as typeof window.addEventListener;
  });
  await waitForAgentReady(page);
  const area = page.getByRole('button', { name: 'Area', exact: true });
  await expect(area).toBeEnabled();
  await page.keyboard.press('a');
  await expect(area).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await expect(area).toHaveAttribute('aria-pressed', 'false');
  await page.keyboard.press('/');
  const search = page.getByRole('searchbox', { name: 'Search threads' });
  await expect(search).toBeFocused();
  await expect.poll(() => getIframe(page).locator('body').evaluate(() =>
    (window as unknown as { handledModes: string[] }).handledModes.slice(-2).join())).toMatch(/^area,/);
  await expect(search).toBeFocused();
});

test('captures the visible pixels of a fixed header on a scrolled page', async ({ page, request }) => {
  await waitForAgentReady(page);
  const app = getIframe(page);
  await app.locator('body').evaluate(body => {
    body.style.minHeight = '2400px';
    const header = document.createElement('div');
    header.style.cssText = 'position:fixed;inset:0 0 auto;height:120px;background:#b026ff';
    body.appendChild(header);
    window.scrollTo(0, 640);
  });
  await expect.poll(() => app.locator('body').evaluate(() => window.scrollY)).toBe(640);
  await page.getByRole('button', { name: 'Area', exact: true }).click();
  const picker = app.locator('.hunkyard-area-picker');
  await picker.click({ position: { x: 28, y: 28 } });
  await picker.click({ position: { x: 180, y: 90 } });
  await page.getByRole('textbox', { name: 'Live comment' }).fill('Check the fixed header.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(page.getByRole('button', { name: 'View area' })).toBeVisible();
  const [pin] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(pin.dom_anchor.area.scroll_y).toBe(640);
  expect(pin.pin_screenshot.marker_rect).toEqual(pin.dom_anchor.area.bounds);
  const pixel = await page.evaluate(async shot => {
    const response = await fetch('/api/attachments/' + shot.file);
    const image = await createImageBitmap(await response.blob());
    const canvas = document.createElement('canvas');
    const context = canvas.getContext('2d')!;
    context.drawImage(image, -100, -60);
    return Array.from(context.getImageData(0, 0, 1, 1).data);
  }, pin.pin_screenshot);
  expect(pixel).toEqual([176, 38, 255, 255]);
});

test.describe('touch area drawing', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test('uses two corners in a scrolled panel and retains its screenshot offset', async ({ page, request }) => {
    await waitForAgentReady(page);
    const app = getIframe(page);
    await app.locator('body').evaluate(body => {
      const panel = document.createElement('section');
      panel.id = 'area-scroll-panel';
      panel.style.cssText = 'position:absolute;z-index:2;top:60px;left:20px;width:270px;height:130px;overflow:auto';
      const content = document.createElement('div');
      content.style.cssText = 'height:400px;background:repeating-linear-gradient(white 0 24px,#264782 24px 48px)';
      content.textContent = 'Scrollable area fixture';
      panel.appendChild(content);
      body.appendChild(panel);
      panel.scrollTop = 96;
    });
    await page.getByRole('button', { name: 'Area', exact: true }).tap();
    const picker = app.locator('.hunkyard-area-picker');
    await picker.tap({ position: { x: 35, y: 75 } });
    await expect(page.getByRole('textbox', { name: 'Live comment' })).toHaveCount(0);
    await picker.tap({ position: { x: 200, y: 145 } });
    const draft = page.getByRole('textbox', { name: 'Live comment' });
    await draft.fill('Check spacing inside the panel.');
    await page.getByRole('button', { name: 'Comment', exact: true }).tap();
    await expect(draft).toHaveCount(0);
    const [pin] = await (await request.get('/api/file/comments?path=%2F')).json();
    expect(pin.dom_anchor.area).toEqual(expect.objectContaining({
      bounds: { x: 35, y: 75, width: 165, height: 70 },
      scroll_container: expect.objectContaining({ selector: '#area-scroll-panel', scroll_y: 96 }),
    }));
    expect(pin.pin_screenshot.marker_rect).toEqual(pin.dom_anchor.area.bounds);
    await expect(app.locator('#area-scroll-panel')).toHaveJSProperty('scrollTop', 96);
  });
});
