import { test, expect } from '@playwright/test';
import { loadPage, clearAllComments, revealFile, fileHeader, fileItem, roundComplete } from './helpers';

// Under-threshold sessions mark no file lazy: internal/session
// TestNewSessionFromGitUnderThreshold (and TestNewSessionFromGitLazyThreshold
// for the over-threshold split).
test.describe('Lazy loading', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('all files render fully when under threshold', async ({ page, request }) => {
    const session = await (await request.get('/api/session')).json();
    // Git-mode fixture has <25 files — none should be lazy.
    expect(session.files.length).toBeLessThan(25);
    expect(session.files.filter((f: { lazy?: boolean }) => f.lazy)).toEqual([]);
    // Files with changed lines (all of the fixture's, deleted.txt included).
    const paths: string[] = session.files
      .filter((f: { additions: number; deletions: number }) => f.additions + f.deletions > 0)
      .map((f: { path: string }) => f.path);
    expect(paths.length).toBeGreaterThan(5);
    await loadPage(page);

    // Every file shows its real diff — no line-count placeholder of blank
    // rows waiting to hydrate. Visit each (CodeView mounts nearby files only)
    // and open the ones that start collapsed (deleted files do).
    for (const p of paths) {
      const item = await revealFile(page, p);
      const header = fileHeader(page, p);
      if (await header.evaluate(el => el.classList.contains('collapsed'))) {
        await header.locator('.file-header-chevron').click();
        await expect(header).not.toHaveClass(/\bcollapsed\b/);
      }
      await expect(item.locator('[data-line]').filter({ hasText: /\S/ }).first()).toBeVisible();
    }
  });

  test('generated files that load later start collapsed and keep being open after a round', async ({ page, request }) => {
    await page.route(/\/api\/session(\?|$)/, async route => {
      const response = await route.fetch();
      const session = await response.json();
      for (const file of session.files) Object.assign(file, { lazy: true, generated: true });
      await route.fulfill({ response, json: session });
    });
    await loadPage(page);

    const headers = page.locator('.pierre-file-header');
    await expect(headers.nth(1)).toHaveClass(/\bcollapsed\b/);
    await expect(headers.first()).toHaveClass(/\bcollapsed\b/);
    const path = (await headers.first().getAttribute('data-file-path'))!;
    await headers.first().locator('.file-header-chevron').click();
    const line = fileItem(page, path).locator('[data-line]').filter({ hasText: /\S/ }).first();
    await expect(line).toBeVisible();

    const { review_round: round } = await (await request.get('/api/session')).json();
    await roundComplete(request);
    await expect(page.locator('#headerNotify')).toHaveText('Round #' + (round + 1));
    await expect(line).toBeVisible();
    await expect(fileHeader(page, path)).not.toHaveClass(/\bcollapsed\b/);
  });
});
