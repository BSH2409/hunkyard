import { test, expect } from '@playwright/test';
import * as fs from 'fs';
import * as path from 'path';
import { clearAllComments, loadPage, roundComplete, sessionCwd } from './helpers';

const DOCUMENT = '# Details\n\n<details>\n<summary>More</summary>\n\nBody line.\n\n</details>\n\nAfter.\n';

test.describe('Split <details> — Single File Mode', () => {
  let planPath: string;
  let originalContent: string;

  test.beforeAll(async ({ request }) => {
    planPath = path.join(await sessionCwd(request), 'plan.md');
    originalContent = fs.readFileSync(planPath, 'utf-8');
  });

  test.afterAll(async ({ request }) => {
    fs.writeFileSync(planPath, originalContent);
    await roundComplete(request);
  });

  test('collapsing the summary hides the body lines and keeps what follows', async ({ page, request }) => {
    await clearAllComments(request);
    fs.writeFileSync(planPath, DOCUMENT);
    await roundComplete(request);
    await loadPage(page);
    const body = page.locator('.line-block[data-start-line="6"]');
    const after = page.locator('.line-block[data-start-line="10"]');
    const summary = page.locator('.document-wrapper summary');

    await expect(body).toBeVisible();
    await summary.click();
    await expect(body).toBeHidden();
    await expect(after).toBeVisible();
    await summary.click();
    await expect(body).toBeVisible();
  });

  test('commenting on a named disclosure leaves it open', async ({ page, request }) => {
    await clearAllComments(request);
    fs.writeFileSync(planPath, '# Details\n\n<details name="notes" open><summary>More</summary>Body line.</details>\n\nAfter.\n');
    await roundComplete(request);
    await loadPage(page);
    const line = page.locator('.line-block[data-start-line="3"]');
    await expect(line.locator('details')).toHaveAttribute('open', '');
    await line.hover();
    await line.locator('.line-comment-gutter').click();
    await page.locator('.comment-form textarea').fill('about these notes');
    await page.locator('.comment-form textarea').press('Control+Enter');
    await expect(page.locator('.document-wrapper .comment-card')).toBeVisible();
    await expect(line.locator('details')).toHaveAttribute('open', '');
  });
});
