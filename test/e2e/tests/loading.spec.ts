import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, switchToDocumentView } from './helpers';

test.describe('Page Loading', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('git-mode page loads with branch context, diff toggle, the overview button, and no mermaid', async ({ page }) => {
    const requested: string[] = [];
    page.on('request', req => requested.push(req.url()));
    await loadPage(page);

    await expect(page.locator('.pierre-file-header').first()).toBeVisible();
    await expect(page.locator('diffs-container [data-line]').first()).toBeVisible();

    await expect(page.locator('#branchContext')).toBeVisible();
    await expect(page.locator('#branchName')).toHaveText('feat/add-auth');
    await expect(page).toHaveTitle(/Hunkyard — feat\/add-auth/);

    await expect(page.locator('#diffModeToggle')).toBeVisible();
    await expect(page.locator('.pr-toggle-btn')).toBeVisible();
    await expect(page.locator('.pr-toggle-btn')).toHaveAttribute('aria-label', 'Review overview');

    const doc = await switchToDocumentView(page);
    await expect(doc.locator('.line-block').first()).toBeVisible();
    await expect(page.locator('.hunkyard-render')).toHaveCount(0);
    expect(requested.some(u => u.endsWith('/app.js'))).toBe(true);
    expect(requested.filter(u => u.includes('mermaid.min.js'))).toEqual([]);
  });
});
