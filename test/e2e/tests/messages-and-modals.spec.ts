import { test, expect } from '@playwright/test';
import { addComment, clearAllComments, getMdPath, loadPage, submitReviewDialog, switchToDocumentView } from './helpers';

test.beforeEach(async ({ request }) => { await clearAllComments(request); });

test('editing a reply in the comments panel opens the editor in the panel', async ({ page, request }) => {
  const mdPath = await getMdPath(request);
  const comment = await addComment(request, mdPath, 1, 'Needs a reply');
  await expect(await request.post(`/api/comment/${comment.id}/replies?path=${encodeURIComponent(mdPath)}`, { data: { body: 'First answer' } })).toBeOK();
  await loadPage(page);
  const inline = (await switchToDocumentView(page)).locator('.comment-card');
  await expect(inline).toContainText('First answer');
  await page.keyboard.press('Shift+C');

  const panel = page.locator('#commentsPanelBody .comment-card');
  await panel.locator('.comment-reply').getByRole('button', { name: 'Edit' }).click();

  await expect(panel.locator('textarea.comment-textarea')).toBeFocused();
  await expect(inline.locator('textarea.comment-textarea')).toHaveCount(0);
});

test('editing a chat reply keeps Save above the composer', async ({ page, request }) => {
  const thread = await (await request.post('/api/comments', { data: { body: 'Thread\n\n'.repeat(12) } })).json();
  await expect(await request.post(`/api/review-comment/${thread.id}/replies`, { data: { body: 'My reply', author: '' } })).toBeOK();
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();

  const reply = page.locator('#reviewConversation .comment-reply');
  await reply.getByRole('button', { name: 'Edit' }).click();
  await expect(reply.getByRole('button', { name: 'Save' })).toBeInViewport({ ratio: 1 });
});

test('the submit and waiting modals focus the safe action and give focus back', async ({ page }) => {
  await loadPage(page);
  const finish = page.locator('#finishBtn');
  await finish.click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('#publishReviewDialog')).toBeHidden();
  await expect(finish).toBeFocused();

  // The system closes the dialog itself, as Android's Back does.
  await finish.click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
  await page.locator('#publishReviewDialog').evaluate((dialog: HTMLDialogElement) => dialog.close());
  await expect(page.locator('#publishReviewDialog')).toBeHidden();

  await finish.click();
  await submitReviewDialog(page, 'comment');
  await expect(page.locator('#backToEditing')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.locator('#waitingOverlay')).toBeHidden();
  await expect(finish).toBeFocused();
});

test('the comment counter opens the panel over the files on a narrow screen', async ({ page, request }) => {
  await addComment(request, await getMdPath(request), 1, 'Visible on a narrow screen');
  await page.setViewportSize({ width: 600, height: 800 });
  await loadPage(page);
  await page.locator('#commentCount').click();
  await expect(page.locator('#commentsPanelBody .comment-card')).toBeInViewport();
});
