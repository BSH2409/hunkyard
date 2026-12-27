import { test, expect, type APIRequestContext, type Page } from '@playwright/test';
import {
  clearAllComments, loadPage, getMdPath, addComment, resolveComment, mdSection,
  switchToDocumentView, mdDocument, clickWhenHittable, recordClassAdditions, expectClassAddedTo,
} from './helpers';

async function seedResolvedComment(request: APIRequestContext, line = 1): Promise<string> {
  const mdPath = await getMdPath(request);
  const comment = await addComment(request, mdPath, line, 'Resolved comment');
  await resolveComment(request, mdPath, comment.id);
  return comment.id;
}

function resolvedBlocks(page: Page) {
  return page.locator('.comment-block:not(.panel-comment-block)').filter({
    has: page.locator('.resolved-card'),
  });
}

test.describe('Hide Resolved', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('settings toggle exists; h hides and shows resolved comments and their document highlight', async ({ page, request }) => {
    await seedResolvedComment(request, 1);
    await loadPage(page);

    await page.click('#settingsToggle');
    const pane = page.locator('.settings-pane[data-pane="settings"]');
    await expect(pane.locator('.settings-display-label').filter({ hasText: 'Hide resolved' })).toBeVisible();
    await expect(pane.locator('#hideResolvedToggle')).toBeAttached();
    await page.keyboard.press('Escape');
    await expect(page.locator('.settings-overlay')).not.toHaveClass(/active/);

    await mdSection(page);
    await expect(resolvedBlocks(page).first()).toBeVisible();
    await page.keyboard.press('h');
    await expect(resolvedBlocks(page).first()).toBeHidden();
    await page.keyboard.press('h');
    await expect(resolvedBlocks(page).first()).toBeVisible();

    // Under Pierre the document annotation is rebuilt on toggle, so node
    // identity is not asserted.
    await switchToDocumentView(page);
    const doc = mdDocument(page);
    await expect(doc.locator('.line-block.has-comment').first()).toBeVisible();
    await expect(doc.locator('.resolved-card').first()).toBeVisible();

    await page.keyboard.press('h');
    await expect(doc.locator('.comment-block:not(.panel-comment-block)').filter({
      has: page.locator('.resolved-card'),
    }).first()).toBeHidden();
    await expect(doc.locator('.document-wrapper')).toBeVisible();
    await expect(doc.locator('.line-block.has-comment')).toHaveCount(0);

    await page.keyboard.press('h');
    await expect(doc.locator('.line-block.has-comment').first()).toBeVisible();
    await expect(doc.locator('.resolved-card').first()).toBeVisible();
  });

  test('comment arrows skip hidden resolved comments in both directions', async ({ page, request }) => {
    const resolved = await seedResolvedComment(request, 3);
    const mdPath = await getMdPath(request);
    const openA = (await addComment(request, mdPath, 1, 'Open A')).id as string;
    const openC = (await addComment(request, mdPath, 5, 'Open C')).id as string;
    await loadPage(page);
    await mdSection(page);
    await expect(page.locator('.comment-card.resolved-card')).toBeVisible();
    await recordClassAdditions(page, 'comment-nav-highlight');

    const next = () => clickWhenHittable(page, page.locator('#commentNavNext'));
    const prev = () => clickWhenHittable(page, page.locator('#commentNavPrev'));

    await expectClassAddedTo(page, 'comment-nav-highlight', next, openA);
    await expectClassAddedTo(page, 'comment-nav-highlight', next, resolved);

    await page.keyboard.press('h');
    await expect(page.locator('.comment-card.resolved-card')).toBeHidden();
    await expectClassAddedTo(page, 'comment-nav-highlight', prev, openA);

    await page.keyboard.press('h');
    await expect(page.locator('.comment-card.resolved-card')).toBeVisible();
    await expectClassAddedTo(page, 'comment-nav-highlight', next, resolved);

    await page.keyboard.press('h');
    await expect(page.locator('.comment-card.resolved-card')).toBeHidden();
    await expectClassAddedTo(page, 'comment-nav-highlight', next, openC);
  });

  test('hide resolved persists in the settings cookie across reload', async ({ page, request }) => {
    await seedResolvedComment(request, 1);
    const mdPath = await getMdPath(request);
    await addComment(request, mdPath, 3, 'Open comment');
    await loadPage(page);
    await mdSection(page);
    await expect(resolvedBlocks(page).first()).toBeVisible();

    await page.keyboard.press('h');
    await expect(resolvedBlocks(page).first()).toBeHidden();

    await loadPage(page);
    await mdSection(page);
    // The open comment rendered, so the resolved one would have too: it is
    // hidden because the setting survived the reload.
    await expect(page.locator('.comment-card', { hasText: 'Open comment' })).toBeVisible();
    await expect(resolvedBlocks(page)).toBeHidden();
    await expect(page.locator('.comment-card.resolved-card')).toBeHidden();

    const stored = await page.evaluate(() => {
      const match = document.cookie.match(/(?:^|;\s*)hunkyard-settings=([^;]+)/);
      if (!match) return null;
      try { return JSON.parse(decodeURIComponent(match[1])).hideResolved; }
      catch { return null; }
    });
    expect(stored).toBe(true);
  });
});
