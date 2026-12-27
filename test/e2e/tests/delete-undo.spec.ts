import { test, expect } from '@playwright/test';
import { addComment, clearAllComments, getMdPath, loadPage, switchToDocumentView } from './helpers';

test.beforeEach(async ({ request }) => { await clearAllComments(request); });

test('Undo restores a deleted comment with its replies and the same id', async ({ page, request }) => {
  const mdPath = await getMdPath(request);
  const comment = await addComment(request, mdPath, 1, 'Keep this one');
  await expect(await request.post(`/api/comment/${comment.id}/replies?path=${encodeURIComponent(mdPath)}`, { data: { body: 'An answer' } })).toBeOK();
  await loadPage(page);
  const card = (await switchToDocumentView(page)).locator(`.comment-card[data-comment-id="${comment.id}"]`);

  await card.locator('.comment-actions').getByRole('button', { name: 'Delete' }).click();
  await expect(card).toHaveCount(0);
  const toast = page.locator('.mini-toast', { hasText: 'Comment deleted' });
  await toast.getByRole('button', { name: 'Undo' }).click();

  await expect(card).toContainText('Keep this one');
  await expect(card.locator('.comment-reply')).toContainText('An answer');
});

test('deleting a reply from the keyboard moves focus to Undo and back to the reply', async ({ page, request }) => {
  const mdPath = await getMdPath(request);
  const comment = await addComment(request, mdPath, 1, 'Thread');
  await expect(await request.post(`/api/comment/${comment.id}/replies?path=${encodeURIComponent(mdPath)}`, { data: { body: 'An answer' } })).toBeOK();
  await loadPage(page);
  const reply = (await switchToDocumentView(page)).locator('.comment-reply');

  await reply.getByRole('button', { name: 'Delete' }).press('Enter');
  const undo = page.locator('.mini-toast', { hasText: 'Reply deleted' }).getByRole('button', { name: 'Undo' });
  await expect(undo).toBeFocused();
  await page.keyboard.press('Enter');

  await expect(reply).toContainText('An answer');
  await expect(reply.getByRole('button', { name: 'Delete' })).toBeFocused();
});

test('a deleted chat message can be undone', async ({ page, request }) => {
  await expect(await request.post('/api/comments', { data: { body: 'Overall note' } })).toBeOK();
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  const message = page.locator('#reviewConversation .review-chat-message');

  await message.getByRole('button', { name: 'Delete' }).click();
  await expect(message).toHaveCount(0);
  await page.locator('.mini-toast', { hasText: 'Message deleted' }).getByRole('button', { name: 'Undo' }).click();
  await expect(message).toContainText('Overall note');
});

test('a chat thread is resolved and unresolved from its first message', async ({ page, request }) => {
  const thread = await (await request.post('/api/comments', { data: { body: 'Thread' } })).json();
  await expect(await request.post(`/api/review-comment/${thread.id}/replies`, { data: { body: 'Answer' } })).toBeOK();
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  const root = page.locator('#reviewConversation .comment-card');
  await expect(page.locator('#reviewConversation .comment-reply').getByRole('button', { name: 'Resolve' })).toHaveCount(0);

  await root.getByRole('button', { name: 'Resolve' }).press('Enter');
  await expect(root.locator('.review-chat-resolved-badge')).toBeVisible();
  const unresolve = root.getByRole('button', { name: 'Unresolve' });
  await expect(unresolve).toBeFocused();
  await unresolve.press('Enter');
  await expect(root.locator('.review-chat-resolved-badge')).toHaveCount(0);
});

test('submit buttons stay disabled while there is nothing to send', async ({ page, request }) => {
  const mdPath = await getMdPath(request);
  await addComment(request, mdPath, 1, 'Thread');
  await loadPage(page);
  const section = await switchToDocumentView(page);

  await section.locator('.reply-input').focus();
  const reply = section.locator('.reply-form').getByRole('button', { name: 'Reply' });
  await expect(reply).toBeDisabled();
  await section.locator('.reply-textarea').fill('  ');
  await expect(reply).toBeDisabled();
  await section.locator('.reply-textarea').fill('Words');
  await expect(reply).toBeEnabled();
  await section.locator('.reply-textarea').fill('');

  await section.locator('.comment-actions').getByRole('button', { name: 'Edit' }).click();
  const update = section.getByRole('button', { name: 'Update' });
  await expect(update).toBeEnabled();
  await section.locator('.comment-form textarea').fill('');
  await expect(update).toBeDisabled();
});
