import { test, expect, type Page } from '@playwright/test';
import { loadPage } from './helpers';

function tocLink(page: Page, text: string) {
  return page.locator('.toc-list a', { hasText: text });
}

async function blockFor(page: Page, text: string) {
  const startLine = await tocLink(page, text).getAttribute('data-start-line');
  expect(startLine, `${text} link has a start line`).toBeTruthy();
  return page.locator(`.line-block[data-start-line="${startLine}"]`);
}

test.describe('Table of Contents — Single File Mode', () => {
  test('TOC lists nested headings and clicking entries scrolls to them', async ({ page }) => {
    await loadPage(page);

    const toggle = page.locator('#tocToggle');
    await expect(toggle).toBeVisible();
    await expect(page.locator('#toc')).toHaveClass(/toc-hidden/);
    await toggle.click();
    const tocList = page.locator('.toc-list');
    await expect(tocList).toBeVisible();

    const items = tocList.locator('a');
    await expect(items).not.toHaveCount(0);
    await expect(items.first()).toContainText('Authentication Plan');

    const overviewPadding = await tocLink(page, 'Overview').evaluate(el => parseInt((el as HTMLElement).style.paddingLeft));
    const stepPadding = await tocLink(page, 'Step 1: Auth Middleware').evaluate(el => parseInt((el as HTMLElement).style.paddingLeft));
    expect(stepPadding).toBeGreaterThan(overviewPadding);

    for (const heading of ['Timeline', 'Overview', 'Open Questions']) {
      const block = await blockFor(page, heading);
      await tocLink(page, heading).click();
      await expect(block, heading).toBeInViewport();
    }
  });

  test('TOC open and closed state persist across page reload', async ({ page }) => {
    await loadPage(page);
    const toc = page.locator('#toc');

    await expect(toc).toHaveClass(/toc-hidden/);
    await page.locator('#tocToggle').click();
    await expect(toc).not.toHaveClass(/toc-hidden/);
    await page.reload();
    await expect(page.locator('.loading')).toBeHidden({ timeout: 10_000 });
    await expect(toc).not.toHaveClass(/toc-hidden/);

    await page.locator('.toc-close').click();
    await expect(toc).toHaveClass(/toc-hidden/);
    await page.reload();
    await expect(page.locator('.loading')).toBeHidden({ timeout: 10_000 });
    await expect(toc).toHaveClass(/toc-hidden/);
  });

  test('closed contents panel holds no focusable control', async ({ page }) => {
    await loadPage(page);
    const close = page.locator('.toc-close');
    await expect(close).toBeHidden();
    await page.locator('#tocToggle').click();
    await expect(close).toBeVisible();
    await close.click();
    await expect(close).toBeHidden();
  });
});
