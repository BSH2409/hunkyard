import { test, expect } from '@playwright/test';
import { clearAllLivePins, seedLivePin } from './livemode-helpers';

test.beforeEach(async ({ request }) => { await clearAllLivePins(request); });

test('Undo restores a deleted pin and its reply', async ({ page, request }) => {
  await seedLivePin(request, 'Pinned note', { pathname: '/', css_selector: '#primary-btn', tag_chain: ['BUTTON'] });
  await page.goto('/live');
  const row = page.locator('.hunkyard-live-comment-row', { hasText: 'Pinned note' });

  await row.getByRole('button', { name: 'Reply to comment' }).click();
  const save = row.locator('.hunkyard-live-reply-save');
  await expect(save).toBeDisabled();
  await row.locator('.hunkyard-live-reply-textarea').fill('An answer');
  await save.click();

  await row.getByRole('button', { name: 'Delete reply' }).click();
  await page.locator('.mini-toast', { hasText: 'Reply deleted' }).getByRole('button', { name: 'Undo' }).click();
  await expect(row.locator('.comment-reply')).toContainText('An answer');

  await row.getByRole('button', { name: 'Delete comment' }).click();
  await expect(row).toHaveCount(0);
  await page.locator('.mini-toast', { hasText: 'Comment deleted' }).getByRole('button', { name: 'Undo' }).click();
  await expect(row.locator('.comment-reply')).toContainText('An answer');
});
