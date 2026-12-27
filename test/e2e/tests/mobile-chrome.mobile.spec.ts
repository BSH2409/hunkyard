import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, fileHeader, fileItem, reviewScroller } from './helpers';

// F1: mobile chrome layout — at ≤768px viewport, the file-tree and comments
// sidebars are hidden and a sticky <select> file picker takes the file-tree's
// place so multi-file reviews stay navigable on phones.
test.describe('Mobile chrome layout (F1)', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllComments(request);
    await loadPage(page);
  });

  test('sidebars and secondary controls are hidden; the file picker lists every session file', async ({ page, request }) => {
    await expect(page.locator('#fileTreePanel')).toBeHidden();
    await expect(page.locator('#commentsPanel')).toBeHidden();
    // app.js init runs style.display = '' on these unconditionally; the
    // mobile breakpoint uses !important to win.
    await expect(page.locator('#branchContext')).toBeHidden();
    await expect(page.locator('#diffModeToggle')).toBeHidden();
    await expect(page.locator('#scopeToggle')).toBeHidden();

    await expect(page.locator('#mobileFilePickerBar')).toBeVisible();
    const picker = page.locator('#mobileFilePicker');
    await expect(picker).toBeVisible();
    // renderFileTree fills the picker after the session loads.
    const session = await (await request.get('/api/session?scope=all')).json();
    await expect(picker.locator('option')).toHaveCount(session.files.length);
  });

  test('custom arrow shortcut does not hijack the mobile file picker', async ({ page }) => {
    const picker = page.locator('#mobileFilePicker');
    await expect.poll(() => picker.locator('option').count()).toBeGreaterThanOrEqual(2);

    await page.locator('#settingsToggle').click();
    await page.locator('.settings-tab[data-tab="shortcuts"]').click();
    await page.locator('[data-shortcut-id="next_block"]').click();
    await page.keyboard.press('ArrowDown');
    await page.locator('.settings-overlay').click({ position: { x: 10, y: 10 } });

    // A window bubble-phase listener runs after the app's document keydown
    // handler, so it sees whether that handler cancelled the key.
    await page.evaluate(() => {
      const w = window as typeof window & { __pickerDefaultPrevented?: boolean };
      w.__pickerDefaultPrevented = undefined;
      window.addEventListener('keydown', (event) => {
        if (event.target === document.querySelector('#mobileFilePicker')) {
          w.__pickerDefaultPrevented = event.defaultPrevented;
        }
      }, { once: true });
    });
    await picker.focus();
    await page.keyboard.press('ArrowDown');
    await expect.poll(() => page.evaluate(() =>
      (window as typeof window & { __pickerDefaultPrevented?: boolean }).__pickerDefaultPrevented,
    )).toBe(false);
    await expect(page.locator('.kb-nav.focused')).toHaveCount(0);
  });

  test('selecting a file scrolls that file section into view', async ({ page }) => {
    const picker = page.locator('#mobileFilePicker');
    await expect.poll(() => picker.locator('option').count()).toBeGreaterThanOrEqual(2);

    // Pick the LAST file in the list so it's most likely to be below the fold.
    const options = await picker.locator('option').allTextContents();
    const targetPath = options[options.length - 1];
    await picker.selectOption(targetPath);

    // The file's header should be on screen after the jump.
    await expect(fileHeader(page, targetPath)).toBeInViewport();
  });

  test('the file picker names the file scrolled to', async ({ page }) => {
    const picker = page.locator('#mobileFilePicker');
    await expect.poll(() => picker.locator('option').count()).toBeGreaterThanOrEqual(2);
    const first = await picker.inputValue();
    const scroller = reviewScroller(page);
    await expect(async () => {
      await scroller.evaluate(el => { el.scrollTop = el.scrollHeight; });
      const current = await picker.inputValue();
      expect(current).not.toBe(first);
      await expect(fileHeader(page, current)).toBeInViewport({ timeout: 500 });
    }).toPass({ timeout: 10_000 });
  });

  test('the end of the last file can be scrolled into view', async ({ page }) => {
    const last = fileItem(page, (await page.locator('#mobileFilePicker option').last().getAttribute('value'))!);
    const scroller = reviewScroller(page);
    await expect(async () => {
      await scroller.evaluate(el => { el.scrollTop = el.scrollHeight; });
      const file = (await last.boundingBox({ timeout: 500 }))!;
      const launcher = (await page.locator('#reviewChatToggle').boundingBox())!;
      expect(file.y + file.height).toBeLessThanOrEqual(launcher.y);
    }).toPass({ timeout: 10_000 });
  });
});

test('settings tabs and close control remain accessible on mobile', async ({ page, request }) => {
  await clearAllComments(request);
  await loadPage(page);
  await page.locator('#settingsToggle').click();
  await page.locator('#tab-about').click();
  await expect(page.locator('#aboutPane')).toBeVisible();
  await page.locator('#settingsClose').click();
  await expect(page.locator('#settingsOverlay')).toBeHidden();
});

test('the review overview opens full width and closes on a phone', async ({ page }) => {
  await loadPage(page);
  await page.locator('#prToggle').click();
  const panel = page.locator('#prPanel');
  await expect(panel).toBeVisible();
  await expect.poll(async () => (await panel.boundingBox())?.width).toBe(page.viewportSize()!.width);
  await panel.locator('.pr-panel-close').click();
  await expect(panel).toBeHidden();
});
