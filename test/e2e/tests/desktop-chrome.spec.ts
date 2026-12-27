import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, goSection, hoverLine, openLineComment, switchToDocumentView } from './helpers';

test.describe('Desktop chrome invariants', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('desktop layout keeps its sidebar, header controls, split diff and hover affordances', async ({ page }) => {
    await loadPage(page);

    await expect(page.locator('#fileTreePanel')).toBeVisible();
    await expect(page.locator('#mobileFilePickerBar')).toBeHidden();

    await expect(page.locator('#branchContext')).toBeVisible();
    await expect(page.locator('#diffModeToggle')).toBeVisible();
    await expect(page.locator('#scopeToggle')).toBeVisible();

    const goSec = await goSection(page);
    await expect(goSec.locator('code[data-additions]')).toBeVisible();
    await expect(goSec.locator('code[data-deletions]')).toBeVisible();
    await expect(goSec.locator('code[data-unified]')).toHaveCount(0);

    await expect(page.locator('.file-header-viewed').first()).toBeVisible();
    await expect(page.locator('.pierre-file-header').first().locator('.file-header-name .filename')).toHaveCount(1);

    const themeToggle = page.locator('.theme-toggle').first();
    await expect(themeToggle).toBeVisible();
    const box = await themeToggle.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.height).toBeLessThan(44);

    const btn = await hoverLine(page, goSec, 1);
    await expect(btn).toBeVisible();
    const form = await openLineComment(page, goSec, 1);
    await expect(form).toBeVisible();

    const doc = await switchToDocumentView(page);
    const lineNum = doc.locator('.line-num').first();
    await expect(lineNum).toBeAttached();
    expect(await lineNum.evaluate((el) => getComputedStyle(el, '::before').content)).toBe('none');
  });
});
