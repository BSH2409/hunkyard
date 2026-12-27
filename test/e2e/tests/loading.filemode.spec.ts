import { test, expect, type Page } from '@playwright/test';
import { loadPage, revealFile, mdSection, diffLine } from './helpers';

async function expectAllFilesRender(page: Page) {
  await expect(page.locator('.tree-file')).toHaveCount(3);
  const md = await mdSection(page);
  await expect(md.locator('.document-wrapper .line-block').first()).toBeVisible();
  const go = await revealFile(page, 'server.go');
  await expect(diffLine(go, 1)).toContainText('package main');
  const js = await revealFile(page, 'handler.js');
  await expect(diffLine(js, 1)).toContainText('Request handler');
}

test.describe('File Mode — Page Loading', () => {
  test('page loads file sections with file-mode header chrome', async ({ page }) => {
    await loadPage(page);
    await expectAllFilesRender(page);

    await expect(page.locator('#branchContext')).toBeHidden();
    await expect(page).toHaveTitle(/Hunkyard — .*plan\.md/);
    await expect(page.locator('#diffModeToggle')).toBeHidden();
    await expect(page.locator('.file-header-badge')).toHaveCount(0);
    await expect(page.locator('#stackChipExit')).toBeHidden();
  });
});

test.describe('File Mode — Scope Cookie Resilience', () => {
  test('renders files even when git scope cookie is set', async ({ page }) => {
    await page.context().addCookies([
      { name: 'hunkyard-diff-scope', value: 'staged', domain: 'localhost', path: '/' },
    ]);
    await page.goto('/');
    await expect(page.locator('.loading')).toBeHidden({ timeout: 10_000 });
    await expectAllFilesRender(page);
  });
});
