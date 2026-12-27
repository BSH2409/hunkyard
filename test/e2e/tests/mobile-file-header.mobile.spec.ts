import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, goSection } from './helpers';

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
    await viewed.click();
    await header.locator('.file-header-chevron').click();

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
    await expect(section.locator('code[data-unified] [data-line]').first()).toBeVisible();
    await expect(section.locator('code[data-additions], code[data-deletions]')).toHaveCount(0);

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
