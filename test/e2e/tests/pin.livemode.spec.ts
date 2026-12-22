import { test, expect } from '@playwright/test';
import {
  clearAllLivePins,
  getIframe,
  openPinComposer,
  openPinComposerNoNav,
  NAV_OTHER,
  PIN_TARGET,
  waitForAgentReady,
} from './livemode-helpers';

test.describe('choosing a parent on touch', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('retargets the same draft and saves the parent', async ({ page, request }) => {
    await waitForAgentReady(page);
    await getIframe(page).locator(PIN_TARGET).tap();
    const draft = page.locator('.hunkyard-live-composer-body');
    await draft.fill('Align the controls in this section.');
    await page.getByRole('button', { name: 'Select parent' }).tap();
    await expect(getIframe(page).locator('#main')).toHaveClass(/hunkyard-live-pending-highlight/);
    await expect(draft).toBeFocused();
    await expect(draft).toHaveValue('Align the controls in this section.');
    await page.locator('.hunkyard-live-composer-save').tap();
    await expect(draft).toHaveCount(0);
    const result = await request.get('/api/file/comments?path=%2F');
    await expect(result).toBeOK();
    expect(await result.json()).toEqual([expect.objectContaining({
      body: 'Align the controls in this section.',
      dom_anchor: expect.objectContaining({ css_selector: '#main' }),
    })]);
  });
});

test.describe('live-mode pin composer — M11 sustained highlight', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('clicking an element in Pin mode keeps it outlined while composer is open', async ({ page }) => {
    await openPinComposer(page);
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(1);
  });

  test('Cancel removes the highlight', async ({ page }) => {
    await openPinComposer(page);
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(1);
    await page.locator('.hunkyard-live-composer-cancel').click();
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(0);
  });

  test('Escape removes the highlight', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').focus();
    await page.keyboard.press('Escape');
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(0);
  });

  test('Save removes the highlight after the comment is created', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('A pin comment.');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(0);
  });

  test('route change auto-clears the highlight', async ({ page }) => {
    await openPinComposer(page);
    // Switch back to navigate mode so the link click is not suppressed by the agent.
    await page.locator('#liveModeToggle button[data-mode="navigate"]').click();
    await getIframe(page).locator(NAV_OTHER).click();
    await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(0);
  });
});

test.describe('live-mode composer — M16 keyboard shortcuts', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('Cmd/Ctrl+Enter submits the composer', async ({ page }) => {
    await openPinComposer(page);
    const ta = page.locator('.hunkyard-live-composer-body');
    await ta.fill('Submit via shortcut');
    await ta.press('Meta+Enter');
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
  });

  test('reply composer in panel honours the same shortcuts', async ({ page }) => {
    // Seed a pin, then open its reply composer in the panel.
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Top-level pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    const reply = page.locator('#commentsPanelBody .hunkyard-live-comment-reply').first();
    await expect(reply).toBeVisible();
    await reply.click();
    const ta = page.locator('#commentsPanelBody textarea').first();
    await expect(ta).toBeVisible();
    await ta.fill('A reply');
    await ta.press('Meta+Enter');
    await expect(page.locator('#commentsPanelBody textarea')).toHaveCount(0);
  });
});

test.describe('live-mode composer — M17 confirm-before-discard on Esc', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('Esc on empty composer cancels immediately', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').focus();
    await page.keyboard.press('Escape');
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
  });

  test('Esc on dirty composer triggers confirm and respects user choice', async ({ page }) => {
    await openPinComposer(page);
    const ta = page.locator('.hunkyard-live-composer-body');
    await ta.fill('partial draft');

    // Decline confirm — composer must remain.
    page.once('dialog', async (d) => { await d.dismiss(); });
    await ta.press('Escape');
    await expect(page.locator('.hunkyard-live-composer')).toBeVisible();

    // Accept confirm — composer closes, highlight cleared.
    page.once('dialog', async (d) => { await d.accept(); });
    await ta.press('Escape');
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(getIframe(page).locator('.hunkyard-live-pending-highlight')).toHaveCount(0);
  });
});

test.describe('live-mode reply edit / delete — parity with code-review', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  // Seed pin + reply by driving the UI. Uses `button.hunkyard-live-comment-reply`
  // (the action-bar Reply button) and `.hunkyard-live-comment-replies
  // .hunkyard-live-comment-reply` (the rendered reply row) to avoid the dual
  // meaning of `.hunkyard-live-comment-reply` (matches both).
  async function seedPinWithReply(page: import('@playwright/test').Page, replyBody: string) {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Top-level pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.locator('button.hunkyard-live-comment-reply').click();
    const ta = page.locator('.hunkyard-live-reply-textarea').first();
    await ta.fill(replyBody);
    await ta.press('Meta+Enter');
    await expect(page.locator('.hunkyard-live-reply-textarea')).toHaveCount(0);
  }

  test('a reply is signed with the configured author', async ({ page, request }) => {
    const { author } = await (await request.get('/api/config')).json() as { author?: string };
    expect(author).toBeTruthy();
    await seedPinWithReply(page, 'Signed reply');
    const pins = await (await request.get('/api/file/comments?path=%2F')).json() as Array<{ replies: Array<{ author?: string }> }>;
    expect(pins[0].replies.map((reply) => reply.author)).toEqual([author]);
  });

  test('clicking the reply Edit button opens an inline textarea + Save persists', async ({ page }) => {
    await seedPinWithReply(page, 'Original reply');
    const replyRow = page.locator('#commentsPanelBody .hunkyard-live-comment-replies .hunkyard-live-comment-reply').first();
    await expect(replyRow).toBeVisible();
    // Hover-only chrome — the button is in DOM but visibility may be hover-gated.
    // dispatch click directly to bypass hover gating.
    await replyRow.locator('.hunkyard-live-reply-edit').dispatchEvent('click');
    const editTa = page.locator('textarea.hunkyard-live-reply-edit-textarea');
    await expect(editTa).toBeVisible();
    await editTa.fill('Edited reply body');
    await page.locator('#commentsPanelBody .hunkyard-live-comment-replies .hunkyard-live-comment-reply button', { hasText: 'Update Reply' }).click();
    // After refresh, the new body is rendered.
    await expect(page.locator('#commentsPanelBody .reply-body').filter({ hasText: 'Edited reply body' })).toBeVisible();
  });

  test('Reply posts the composer text while an older reply is being edited', async ({ page }) => {
    await seedPinWithReply(page, 'Older reply');
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.getByRole('button', { name: 'Reply to comment' }).click();
    const composer = row.locator('.hunkyard-live-reply-composer');
    await composer.locator('textarea').fill('Newer reply');
    await row.locator('.hunkyard-live-reply-edit').dispatchEvent('click');
    const editor = row.locator('textarea.hunkyard-live-reply-edit-textarea');
    await editor.fill('Older reply, still being edited');
    await composer.getByRole('button', { name: 'Reply', exact: true }).click();

    await expect(composer).toHaveCount(0);
    await expect(row.locator('.reply-body')).toHaveText(['Newer reply']);
    await expect(editor).toHaveValue('Older reply, still being edited');
  });

  test('opening the reply composer keeps an unsaved reply edit', async ({ page }) => {
    await seedPinWithReply(page, 'Older reply');
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.locator('.hunkyard-live-reply-edit').dispatchEvent('click');
    const editor = row.locator('textarea.hunkyard-live-reply-edit-textarea');
    await editor.fill('Older reply, still being edited');
    await row.getByRole('button', { name: 'Reply to comment' }).click();

    await expect(row.locator('.hunkyard-live-reply-composer textarea')).toBeFocused();
    await expect(editor).toHaveValue('Older reply, still being edited');
  });

  test('saving another pin on the page keeps an unsaved reply edit', async ({ page }) => {
    await seedPinWithReply(page, 'Older reply');
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row')
      .filter({ has: page.locator('.hunkyard-live-reply-edit') });
    await row.locator('.hunkyard-live-reply-edit').dispatchEvent('click');
    const editor = row.locator('textarea.hunkyard-live-reply-edit-textarea');
    await editor.fill('Older reply, still being edited');

    await openPinComposerNoNav(page, '#secondary-btn');
    await page.locator('.hunkyard-live-composer-body').fill('Second pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(2);

    await expect(page.locator('textarea.hunkyard-live-reply-edit-textarea')).toHaveValue('Older reply, still being edited');
  });

  test('clicking the reply Delete button removes the reply', async ({ page }) => {
    await seedPinWithReply(page, 'Doomed reply');
    const repliesContainer = page.locator('#commentsPanelBody .hunkyard-live-comment-replies');
    await expect(repliesContainer.locator('.hunkyard-live-comment-reply')).toHaveCount(1);
    await repliesContainer.locator('.hunkyard-live-reply-delete').first().dispatchEvent('click');
    await expect(repliesContainer.locator('.hunkyard-live-comment-reply')).toHaveCount(0);
  });
});

test.describe('live-mode comments-panel resizer — DOM order', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('resizer sits adjacent to comments panel (right of iframe pane)', async ({ page }) => {
    await openPinComposer(page); // ensures /live loaded + agent ready
    await page.locator('.hunkyard-live-composer-cancel').click();
    // Resizer's next sibling must be the comments panel — otherwise the
    // handle is stranded on the wrong edge of the iframe pane and feels
    // un-draggable.
    const order = await page.evaluate(() => {
      const r = document.getElementById('commentsPanelResizer');
      const next = r && r.nextElementSibling;
      return next ? next.id || next.className : null;
    });
    expect(order).toContain('commentsPanel');
  });
});

// Re-export PIN_TARGET so an unused-import lint never trips this spec.
void PIN_TARGET;
