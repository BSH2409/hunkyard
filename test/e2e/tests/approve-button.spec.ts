import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, mdSection, switchToDocumentView, addComment, getMdPath, resolveComment } from './helpers';

test.describe('Approve Button Text', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('shows Approve on load when all comments are resolved, and Finish Review after unresolving', async ({ page, request }) => {
    const mdPath = await getMdPath(request);
    const comment = await addComment(request, mdPath, 1, 'Fix this bug');
    await resolveComment(request, mdPath, comment.id);

    await loadPage(page);
    await expect(page.locator('#finishBtn')).toHaveText('Review changes');

    await switchToDocumentView(page);
    const section = await mdSection(page);

    await section.locator('.comment-collapse-btn').click();
    await section.locator('.comment-card').hover();
    await section.locator('.comment-actions button[aria-label="Unresolve thread"]').click();

    await expect(page.locator('#finishBtn')).toHaveText('Review changes');
  });

  test('Approve only when every comment is resolved', async ({ page, request }) => {
    const mdPath = await getMdPath(request);
    await addComment(request, mdPath, 1, 'First comment');
    await addComment(request, mdPath, 3, 'Second comment');

    await loadPage(page);

    await expect(page.locator('#finishBtn')).toHaveText('Review changes');

    await switchToDocumentView(page);
    const section = await mdSection(page);
    const cards = section.locator('.comment-card');
    await expect(cards).toHaveCount(2);

    await cards.nth(0).hover();
    await cards.nth(0).locator('.comment-actions button[aria-label="Resolve thread"]').click();

    await expect(section.locator('.comment-card.collapsed')).toHaveCount(1);

    await expect(page.locator('#finishBtn')).toHaveText('Review changes');

    const secondCard = section.locator('.comment-card:not(.collapsed)');
    await expect(secondCard).toHaveCount(1);
    await secondCard.hover();
    await secondCard.locator('.comment-actions button[aria-label="Resolve thread"]').click();

    await expect(page.locator('#finishBtn')).toHaveText('Review changes');

    const collapsedCards = section.locator('.comment-card.collapsed');
    await expect(collapsedCards).toHaveCount(2);
    await collapsedCards.nth(0).locator('.comment-collapse-btn').click();
    const expandedCard = section.locator('.comment-card:not(.collapsed)').first();
    await expandedCard.hover();
    await expandedCard.locator('.comment-actions button[aria-label="Unresolve thread"]').click();

    await expect(page.locator('#finishBtn')).toHaveText('Review changes');
  });
});

test.describe('Approve Button after server shutdown', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllComments(request);
    await page.route('**/api/events', (route) =>
      route.fulfill({
        status: 200,
        headers: { 'content-type': 'text/event-stream' },
        body: 'event: server-shutdown\ndata: {"type":"server-shutdown"}\n\n',
      }),
    );
  });

  test('shows a disabled Session complete button that stays locked when a comment changes', async ({ page, request }) => {
    const mdPath = await getMdPath(request);
    const comment = await addComment(request, mdPath, 1, 'Fix this bug');
    await resolveComment(request, mdPath, comment.id);

    await loadPage(page);
    await expect(page.locator('.disconnected-banner')).toBeVisible();
    const finishBtn = page.locator('#finishBtn');
    await expect(finishBtn).toHaveText('Session complete');
    await expect(finishBtn).toBeDisabled();
    await expect(finishBtn).not.toHaveClass(/btn-primary/);

    await switchToDocumentView(page);
    const section = await mdSection(page);
    await section.locator('.comment-collapse-btn').click();
    await section.locator('.comment-card').hover();
    await section.locator('.comment-actions button[aria-label="Unresolve thread"]').click();
    await expect(section.locator('.comment-actions button[aria-label="Resolve thread"]')).toHaveCount(1);

    await expect(finishBtn).toHaveText('Session complete');
    await expect(finishBtn).toBeDisabled();
  });
});
