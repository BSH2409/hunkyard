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
});
