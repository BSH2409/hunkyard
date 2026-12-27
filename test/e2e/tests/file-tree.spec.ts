import { test, expect, type Page } from '@playwright/test';
import { clearAllComments, loadPage, fileHeader, goSection, openLineComment, reviewScroller } from './helpers';

function treeFile(page: Page, name: string) {
  return page.locator('.tree-file', { has: page.locator('.tree-file-name', { hasText: name }) });
}

test.describe('File Tree — Git Mode', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('tree lists every session file with names, stats and status icons', async ({ page }) => {
    await loadPage(page);
    await expect(page.locator('#fileTreePanel')).toBeVisible();

    await expect(page.locator('.tree-file')).toHaveCount(10);
    const tree = page.locator('#fileTreePanel');
    for (const name of ['plan.md', 'server.go', 'handler.js', 'deleted.txt', 'utils.go', 'config.yaml']) {
      await expect(tree.locator('.tree-file-name', { hasText: name })).toBeVisible();
    }

    await expect(page.locator('#fileTreeCount')).toHaveText('10');
    await expect(page.locator('#fileTreeStats .tree-stat-add')).toHaveText(/\+\d+/);
    await expect(page.locator('#fileTreeStats .tree-stat-del')).toHaveText(/-\d+/);

    await expect(page.locator('.tree-file-status-icon.added')).toHaveCount(5);
    await expect(page.locator('.tree-file-status-icon.modified')).toHaveCount(4);
    await expect(page.locator('.tree-file-status-icon.deleted')).toHaveCount(1);
  });

  test('header toggle hides the tree, content takes the space, and the state survives a reload', async ({ page }) => {
    await loadPage(page);
    const panel = page.locator('#fileTreePanel');
    const toggle = page.locator('#fileTreeToggle');
    await expect(panel).toBeVisible();
    const openBox = (await page.locator('.main-content').boundingBox())!;

    await toggle.click();
    await expect(panel).toBeHidden();
    await expect(page.locator('#fileTreeResizer')).toBeHidden();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');

    await expect(async () => {
      const layout = await page.locator('.main-layout').boundingBox();
      const main = await page.locator('.main-content').boundingBox();
      if (!layout || !main) throw new Error('missing layout boxes');
      expect(main.width).toBeGreaterThan(openBox.width - 1);
      expect(main.x).toBeLessThan(openBox.x - 10);
      const left = main.x - layout.x;
      expect(left).toBeLessThan(2);
      const right = (layout.x + layout.width) - (main.x + main.width);
      expect(right).toBeGreaterThanOrEqual(left - 1);
    }).toPass();

    await expect(page.locator('#fileTreeResizer')).toHaveCSS('visibility', 'hidden');
    const focused = await page.evaluate(() => {
      const r = document.getElementById('fileTreeResizer');
      if (!r) return 'missing';
      r.focus();
      return document.activeElement === r ? 'focused' : 'skipped';
    });
    expect(focused).toBe('skipped');

    await loadPage(page);
    await expect(page.locator('#fileTreePanel')).toBeHidden();
    await page.locator('#fileTreeToggle').click();
    await expect(page.locator('#fileTreePanel')).toBeVisible();
  });

  test('b toggles the file tree, and is a no-op when the toggle is CSS-hidden (mobile)', async ({ page }) => {
    await loadPage(page);
    const panel = page.locator('#fileTreePanel');
    await expect(panel).toBeVisible();
    await page.locator('body').press('b');
    await expect(panel).toBeHidden();
    await page.locator('body').press('b');
    await expect(panel).toBeVisible();

    await page.setViewportSize({ width: 375, height: 812 });
    await expect(page.locator('#fileTreeToggle')).toBeHidden();
    await page.locator('body').press('b');
    await page.setViewportSize({ width: 1280, height: 800 });
    await expect(page.locator('#fileTreePanel')).toBeVisible();
    await expect(page.locator('body')).not.toHaveClass(/file-tree-collapsed/);
  });

  test('clicking a file scrolls its header to the top and marks only it active', async ({ page }) => {
    await loadPage(page);

    await treeFile(page, 'handler.js').click();
    await expect(fileHeader(page, 'handler.js')).toBeInViewport();

    const serverFile = treeFile(page, 'server.go');
    await serverFile.click();
    await expect(serverFile).toHaveClass(/active/);
    const handlerFile = treeFile(page, 'handler.js');
    await handlerFile.click();
    await expect(handlerFile).toHaveClass(/active/);
    await expect(serverFile).not.toHaveClass(/active/);

    await reviewScroller(page).evaluate(el => { el.scrollTop = el.scrollHeight; });
    await expect(fileHeader(page, 'plan.md')).not.toBeInViewport();
    await treeFile(page, 'plan.md').click();
    await expect(async () => {
      const box = await fileHeader(page, 'plan.md').boundingBox();
      expect(box).toBeTruthy();
      const listTop = await reviewScroller(page).evaluate(el => el.getBoundingClientRect().top);
      expect(box!.y).toBeGreaterThanOrEqual(listTop - 1);
      expect(box!.y - listTop).toBeLessThan(40);
    }).toPass();
  });
});

test.describe('File Tree Comment Badges — Git Mode', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('comment badge appears when a comment is added and goes when it is deleted', async ({ page }) => {
    await loadPage(page);
    await expect(page.locator('.tree-file').first()).toBeVisible();
    await expect(page.locator('.tree-comment-badge')).toHaveCount(0);

    const section = await goSection(page);
    const form = await openLineComment(page, section, 1);
    await form.locator('textarea').fill('Badge test');
    await form.locator('.btn-primary').click();
    await expect(section.locator('.comment-card')).toBeVisible();

    const badge = treeFile(page, 'server.go').locator('.tree-comment-badge');
    await expect(badge).toBeVisible();
    await expect(badge).toHaveText('1');

    await section.locator('.comment-actions .delete-btn').click();
    await expect(section.locator('.comment-card')).toHaveCount(0);
    await expect(badge).toHaveCount(0);
  });
});
