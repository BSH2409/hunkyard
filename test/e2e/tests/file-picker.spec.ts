import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, switchToDocumentView, openDocLineComment } from './helpers';

function escapeRegExp(s: string) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

test.describe('File Picker Autocomplete — Git Mode', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('@ opens the picker; it filters, selects by keyboard or click, closes on Escape, and ignores mid-word @', async ({ page }) => {
    const filesListPromise = page.waitForResponse(resp =>
      resp.url().includes('/api/files/list') && resp.status() === 200
    );
    await loadPage(page);
    await filesListPromise;
    const doc = await switchToDocumentView(page);
    const textarea = await openDocLineComment(page, doc);
    await expect(textarea).toBeFocused();

    const dropdown = page.locator('.file-picker-dropdown');
    const items = dropdown.locator('.file-picker-item');

    await textarea.pressSequentially('@');
    await expect(dropdown).toBeVisible();
    await expect(items.first()).toBeVisible();
    await expect(items.first()).toHaveClass(/active/);

    await textarea.press('ArrowDown');
    await expect(items.nth(1)).toHaveClass(/active/);
    await expect(items.first()).not.toHaveClass(/active/);
    const activePath = await items.nth(1).getAttribute('data-path');
    expect(activePath).toBeTruthy();
    await textarea.press('Enter');
    await expect(dropdown).toBeHidden();
    await expect(textarea).toHaveValue(new RegExp(`@${escapeRegExp(activePath!)}`));

    await textarea.fill('');
    await textarea.pressSequentially('@');
    await expect(dropdown).toBeVisible();
    const firstItem = items.first();
    const filePath = await firstItem.getAttribute('data-path');
    expect(filePath).toBeTruthy();
    await firstItem.click();
    await expect(dropdown).toBeHidden();
    await expect(textarea).toHaveValue(new RegExp(`@${escapeRegExp(filePath!)}`));

    // pressSequentially fires a fetch per keystroke; wait for the last one
    // (q=server), or the dropdown may still show intermediate results.
    await textarea.fill('');
    const filteredResponse = page.waitForResponse(resp =>
      resp.url().includes('/api/files/list') && resp.url().includes('q=server') && resp.status() === 200
    );
    await textarea.pressSequentially('@server');
    await filteredResponse;
    await expect(dropdown).toBeVisible();
    await expect(items.first()).toBeVisible();
    await expect(async () => {
      const texts = await items.allTextContents();
      expect(texts.length).toBeGreaterThan(0);
      for (const text of texts) expect(text.toLowerCase()).toContain('server');
    }).toPass();

    await textarea.press('Escape');
    await expect(dropdown).toBeHidden();
    await expect(textarea).toHaveValue('@server');

    // The following word-start @ does, which proves the input was handled.
    await textarea.fill('');
    const lookups: string[] = [];
    page.on('request', req => {
      if (req.url().includes('/api/files/list')) lookups.push(new URL(req.url()).search);
    });
    await textarea.pressSequentially('email@');
    await textarea.pressSequentially(' @');
    await expect(dropdown).toBeVisible();
    expect(lookups).toEqual(['?q=']);
  });

  test('a slow lookup does not reopen the picker after its @ is gone', async ({ page }) => {
    await loadPage(page);
    const doc = await switchToDocumentView(page);
    const textarea = await openDocLineComment(page, doc);
    await expect(textarea).toBeFocused();

    let release: () => void = () => {};
    const held = new Promise<void>(resolve => { release = resolve; });
    let replied!: () => void;
    const answered = new Promise<void>(resolve => { replied = resolve; });
    await page.route('**/api/files/list?q=*', async route => {
      await held;
      await route.continue();
      replied();
    });

    await textarea.pressSequentially('@');
    await textarea.fill('Plain comment text');
    release();
    await answered;
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await expect(page.locator('.file-picker-dropdown')).toHaveCount(0);
    await expect(textarea).toHaveValue('Plain comment text');
  });
});
