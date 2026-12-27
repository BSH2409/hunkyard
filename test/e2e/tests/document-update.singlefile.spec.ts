import { test, expect, type Page } from '@playwright/test';
import { clearAllComments, loadPage } from './helpers';

const block = (page: Page, text: string) => page.locator('.document-wrapper .line-block').filter({ hasText: text }).first();

async function openFormOn(page: Page, text: string) {
  const line = block(page, text);
  await line.scrollIntoViewIfNeeded();
  await line.hover();
  await line.locator('.line-comment-gutter').click();
  await expect(page.locator('.comment-form textarea')).toBeVisible();
}

async function commentOn(page: Page, text: string, body: string) {
  await openFormOn(page, text);
  await page.locator('.comment-form textarea').fill(body);
  await page.locator('.comment-form textarea').press('Control+Enter');
  await expect(page.locator('.comment-form')).toHaveCount(0);
  await expect(page.locator('.document-wrapper .comment-card').filter({ hasText: body })).toBeVisible();
}

// What the document shows, in order, without the state of the last action.
const outline = (page: Page) => page.locator('.document-wrapper').evaluate((root) =>
  Array.from(root.querySelectorAll('.line-block, .comment-card')).map((el) =>
    el.classList.contains('comment-card')
      ? 'comment ' + el.querySelector('.comment-body')?.textContent?.trim()
      : [(el as HTMLElement).dataset.startLine, el.classList.contains('has-comment'), el.querySelector('.line-content')?.innerHTML].join(' ')));

test.describe('Updating a document — Single File Mode', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllComments(request);
    await loadPage(page);
  });

  test('a comment leaves the other blocks in place and shows what a reload shows', async ({ page }) => {
    const heading = await block(page, 'Design Decisions').elementHandle();
    const table = await page.locator('.native-table-wrapper').first().elementHandle();

    await commentOn(page, 'Create API key model', 'first comment');
    await commentOn(page, 'Add auth middleware', 'an earlier line');

    expect(await heading!.evaluate((el) => el.isConnected)).toBe(true);
    expect(await table!.evaluate((el) => el.isConnected)).toBe(true);

    const updated = await outline(page);
    await loadPage(page);
    await expect(page.locator('.document-wrapper .comment-card')).toHaveCount(2);
    expect(updated).toEqual(await outline(page));
  });

  test('a comment in a table can be edited after other comments change', async ({ page }) => {
    await commentOn(page, 'Key storage', 'about storage');
    await commentOn(page, 'Create API key model', 'about the model');

    const card = page.locator('.native-table-annotation .comment-card');
    await card.hover();
    await card.locator('button[title="Edit"]').click();
    const textarea = page.locator('.native-table-annotation textarea');
    await expect(textarea).toHaveValue('about storage');
    await textarea.fill('about storage, edited');
    await textarea.press('Control+Enter');
    await expect(card).toContainText('about storage, edited');
    await expect(page.locator('.comment-card')).toHaveCount(2);
  });

  test('text typed in one form survives a comment on another line', async ({ page }) => {
    await openFormOn(page, 'Key storage');
    await page.locator('.native-table-annotation textarea').fill('not finished');
    await block(page, 'Create API key model').hover();
    await block(page, 'Create API key model').locator('.line-comment-gutter').click();
    await expect(page.locator('.comment-form')).toHaveCount(2);
    await expect(page.locator('.native-table-annotation textarea')).toHaveValue('not finished');
  });
});
