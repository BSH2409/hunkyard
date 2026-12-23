import { test, expect } from '@playwright/test';
import { clearAllComments, fileItem, loadPage } from './helpers';

test.beforeEach(async ({ request }) => { await clearAllComments(request); });

for (const { fileNumber, endpoint } of [
  { fileNumber: 1, endpoint: '/api/file' },
  { fileNumber: 287, endpoint: '/api/file/diff' },
]) {
  const path = `file${fileNumber}.go`;
  test(`retries a failed ${endpoint} request for ${path}`, async ({ page }) => {
    await page.route(url => url.pathname === endpoint && url.searchParams.get('path') === path,
      route => route.abort('failed'), { times: 1 });
    await loadPage(page);
    await page.locator(`.tree-file[data-tree-path="${path}"]`).click();
    const item = fileItem(page, path);
    await expect(item.getByRole('alert')).toHaveText('Could not load this file.');
    await item.getByRole('button', { name: 'Retry' }).click();
    await expect(item.getByRole('alert')).toHaveCount(0);
    await expect(item.locator('[data-line]').filter({ hasText: `Goodbye${fileNumber}()` }).first()).toBeVisible();
  });
}

test('a stationary newly mounted lazy viewport shows loading annotations and then hydrates', async ({ page }) => {
  await loadPage(page);
  let releaseLoads: () => void = () => {};
  const loadsAllowed = new Promise<void>(resolve => { releaseLoads = resolve; });
  await page.route(/\/api\/file(?:\/diff|\/comments)?\?/, async route => {
    await loadsAllowed;
    await route.continue();
  });
  try {
    const list = page.locator('#filesContainer');
    // API loading finishes before CodeView's first layout. Wait for the
    // destination to exist so setting scrollTop cannot clamp back to zero.
    await expect.poll(() => list.evaluate(el => el.scrollHeight - el.clientHeight)).toBeGreaterThan(24000);
    await list.evaluate(el => { el.scrollTop = 24000; });
    const loading = page.locator('#filesContainer diffs-container[data-hunkyard-stub] .pierre-loading');
    await expect(loading.first()).toBeVisible();
    await expect(loading.first()).toHaveText('Loading diff…');
    const geometry = await loading.first().evaluate(el => {
      const host = el.closest('diffs-container');
      const row = host?.shadowRoot?.querySelector('code:not([data-deletions]) [data-line]');
      return { rowHeight: row?.getBoundingClientRect().height, rowVisibility: row && getComputedStyle(row).visibility };
    });
    expect(geometry.rowHeight).toBeGreaterThan(0);
    expect(geometry.rowVisibility).toBe('hidden');
    releaseLoads();
    // No second scroll event: post-render mounting must schedule hydration.
    await expect.poll(() => page.locator('#filesContainer diffs-container:not([data-hunkyard-stub]) [data-line]').evaluateAll(lines => {
      const viewport = document.getElementById('filesContainer')!.getBoundingClientRect();
      return lines.some(line => {
        const rect = line.getBoundingClientRect();
        return rect.bottom > viewport.top && rect.top < viewport.bottom && getComputedStyle(line).visibility === 'visible';
      });
    })).toBe(true);
  } finally { releaseLoads(); }
});
