import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, goSection } from './helpers';

// F5 + F6: mobile diff and file-header layout. At ≤768px the diff renders in
// unified mode only, the file header has room for the filename, and nothing
// (long lines, long paths, the viewed checkbox) scrolls the page sideways.
test.describe('Mobile diff and file-header layout (F5, F6)', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllComments(request);
    await loadPage(page);
  });

  test('file header: Viewed is a 44px target that leaves the filename its room, and it lays out as two rows', async ({ page }) => {
    const section = await goSection(page);
    const header = section.locator('.pierre-file-header');

    await page.setViewportSize({ width: 320, height: 700 });
    const viewed = header.locator('.file-header-viewed');
    await expect(viewed).toBeInViewport({ ratio: 1 });
    await expect.poll(async () => (await viewed.boundingBox())?.height ?? 0).toBeGreaterThanOrEqual(44);

    const filename = header.locator('.file-header-name');
    await expect(filename).toBeVisible();
    await expect.poll(async () => (await filename.boundingBox())?.width ?? 0).toBeGreaterThanOrEqual(160);

    await viewed.click();
    await expect(viewed.getByRole('checkbox', { name: 'Viewed' })).toBeChecked();
    // A viewed file collapses; opening it again brings the two-row header back.
    await viewed.click();
    await header.locator('.file-header-chevron').click();

    // Source controls stay below the filename, leaving room for long paths.
    const commentBtn = header.locator('.file-comment-btn');
    const toggle = header.locator('.file-header-toggle');
    await expect(commentBtn).toBeVisible();
    await expect(toggle).toBeVisible();
    await expect.poll(async () => {
      const [b, c] = [await toggle.boundingBox(), await commentBtn.boundingBox()];
      return !!b && !!c && b.y > c.y;
    }).toBe(true);
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollHeight - innerHeight)).toBeLessThanOrEqual(1);
  });

  test('unified diff only, and no horizontal overflow — even with a very long path', async ({ page }) => {
    const section = await goSection(page);
    // Unified column present, split columns absent.
    await expect(section.locator('code[data-unified] [data-line]').first()).toBeVisible();
    await expect(section.locator('code[data-additions], code[data-deletions]')).toHaveCount(0);

    // Long code lines (and wrapping Shiki token spans) must scroll or wrap
    // inside the diff, never widen the file item, the pane or the page.
    // Allow 1px tolerance for sub-pixel rounding on some platforms.
    const widths = await section.evaluate((el) => {
      const pane = document.getElementById('filesContainer')!;
      return {
        item: { scroll: el.scrollWidth, client: el.clientWidth },
        pane: { scroll: pane.scrollWidth, client: pane.clientWidth },
        page: { scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth },
      };
    });
    expect(widths.item.scroll).toBeLessThanOrEqual(widths.item.client + 1);
    expect(widths.pane.scroll).toBeLessThanOrEqual(widths.pane.client + 1);
    expect(widths.page.scroll).toBeLessThanOrEqual(widths.page.client + 1);

    // Real sessions can have long nested paths (.claude/rules/frontend-
    // architecture.md) that, without `min-width: 0` + `overflow: hidden` on
    // .file-header-name, push the page wider than the viewport.
    // Inject and measure in one evaluate: Pierre can re-render the header at
    // any time, which would silently restore the short name before a later
    // measurement.
    const after = await section.locator('.file-header-name').evaluate((el) => {
      el.innerHTML =
        '<span class="dir">.claude/rules/very/deeply/nested/directory/structure/</span>' +
        '<span class="filename">extremely-long-filename-that-would-overflow-the-mobile-viewport.md</span>' +
        '<button class="file-header-copy-path">copy</button>';
      return {
        injected: (el.textContent || '').includes('extremely-long-filename'),
        scroll: document.documentElement.scrollWidth,
        client: document.documentElement.clientWidth,
      };
    });
    expect(after.injected).toBe(true);
    expect(after.scroll).toBeLessThanOrEqual(after.client + 1);
  });
});

test('single-file review follows the mobile file picker', async ({ page, request }) => {
  await clearAllComments(request);
  await loadPage(page);
  await goSection(page);
  await page.getByRole('button', { name: 'Single file', exact: true }).click();
  await page.locator('#mobileFilePicker').selectOption('utils.go');
  await expect(page.locator('#filesContainer diffs-container')).toHaveCount(1);
  await expect(page.locator('.pierre-file-header')).toHaveAttribute('data-file-path', 'utils.go');
  await page.locator('.pierre-file-header').getByRole('button', { name: 'File', exact: true }).click();
  await expect(page.locator('pre[data-file] [data-line]').first()).toBeVisible();
});
