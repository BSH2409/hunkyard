import { test, expect, type Page } from '@playwright/test';
import * as fs from 'fs';
import * as path from 'path';
import {
  addComment, clearAllComments, goSection, jsSection, loadPage, mdSection, openDocLineComment, openLineComment,
  roundComplete, sessionCwd, submitReview, switchToDocumentView,
} from './helpers';

// Every test gets a fresh browser context, so localStorage starts empty.

// Number of hunkyard-draft-* entries in localStorage.
function draftCount(page: Page): Promise<number> {
  return page.evaluate(() => Object.keys(localStorage).filter(k => k.startsWith('hunkyard-draft-')).length);
}

test.describe('Draft Autosave', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('typing saves a draft that is restored on reload with a toast', async ({ page }) => {
    await loadPage(page);
    const doc = await switchToDocumentView(page);
    const textarea = await openDocLineComment(page, doc);
    await textarea.fill('Saved draft for reload');

    // The debounced save lands in localStorage.
    await expect.poll(() => draftCount(page)).toBe(1);
    const draft = await page.evaluate(() => {
      const key = Object.keys(localStorage).find(k => k.startsWith('hunkyard-draft-'));
      return key ? JSON.parse(localStorage.getItem(key)!) : null;
    });
    expect(draft).not.toBeNull();
    expect(draft.body).toBe('Saved draft for reload');
    expect(draft.startLine).toBeGreaterThan(0);
    expect(draft.savedAt).toBeGreaterThan(0);

    await page.reload();
    await expect(page.locator('.loading')).toBeHidden({ timeout: 10_000 });

    // The comment form is open on plan.md with the draft text.
    // CodeView only mounts files near the viewport, so bring plan.md in.
    const restoredSection = await mdSection(page);
    const restoredTextarea = restoredSection.locator('.comment-form textarea');
    await expect(restoredTextarea).toBeVisible();
    await expect(restoredTextarea).toHaveValue('Saved draft for reload');
    await expect(page.locator('.mini-toast')).toBeAttached();
  });

  test('a restored draft off screen survives more reloads', async ({ page }) => {
    await loadPage(page);
    const form = await openLineComment(page, await goSection(page), 5);
    await form.locator('textarea').fill('Still here');
    await expect.poll(() => draftCount(page)).toBe(1);
    for (let i = 0; i < 2; i++) {
      await page.reload();
      await expect(page.locator('.mini-toast')).toContainText('Draft restored in server.go');
      expect(await draftCount(page)).toBe(1);
    }
    await page.getByRole('button', { name: 'Show', exact: true }).click();
    await expect(page.locator('.comment-form textarea')).toBeFocused();
    await expect(page.locator('.comment-form textarea')).toHaveValue('Still here');
  });

  test('an edit scrolled out of the page is kept by a reload and holds back the review', async ({ page, request }) => {
    await addComment(request, 'server.go', 5, 'As sent');
    await loadPage(page);
    const go = await goSection(page);
    await go.locator('.comment-card').getByTitle('Edit').click();
    await go.locator('.comment-form textarea').fill('Half an edit');
    await expect.poll(() => draftCount(page)).toBe(1);
    await jsSection(page);
    await expect(page.locator('.comment-form')).toHaveCount(0);

    await page.locator('#finishBtn').click();
    await expect(page.locator('.mini-toast')).toContainText('Save or cancel your draft comment');
    await expect(page.locator('#publishReviewDialog')).toBeHidden();

    await page.reload();
    await expect(page.locator('.mini-toast')).toContainText('Draft restored in server.go');
    await expect((await goSection(page)).locator('.comment-form textarea')).toHaveValue('Half an edit');
  });

  test('cancel, Escape and submit each clear the draft', async ({ page }) => {
    await loadPage(page);
    const doc = await switchToDocumentView(page);

    // Cancel
    let textarea = await openDocLineComment(page, doc);
    await textarea.fill('Will be cancelled');
    await expect.poll(() => draftCount(page)).toBe(1);
    await doc.locator('.comment-form .btn-sm:not(.btn-primary)').filter({ hasText: 'Cancel' }).click();
    await expect(doc.locator('.comment-form')).toHaveCount(0);
    await expect.poll(() => draftCount(page)).toBe(0);

    // Escape (a non-empty draft prompts for confirmation)
    textarea = await openDocLineComment(page, doc);
    await textarea.fill('Will be escaped');
    await expect.poll(() => draftCount(page)).toBe(1);
    page.once('dialog', (dialog) => void dialog.accept());
    await textarea.press('Escape');
    await expect(doc.locator('.comment-form')).toHaveCount(0);
    await expect.poll(() => draftCount(page)).toBe(0);

    // Submit
    textarea = await openDocLineComment(page, doc);
    await textarea.fill('Will be submitted');
    await expect.poll(() => draftCount(page)).toBe(1);
    await doc.locator('.comment-form .btn-primary').click();
    await expect(doc.locator('.comment-card')).toBeVisible();
    await expect.poll(() => draftCount(page)).toBe(0);
  });

  test('stale drafts (>24h) are discarded on load while fresh ones are restored', async ({ page, request }) => {
    // Drafts are stored under the review's session key, so two reviews on one
    // port never restore each other's drafts.
    const reviewKey = (await (await request.get('/api/session')).json()).session_key;
    expect(reviewKey).toBeTruthy();
    const prefix = `hunkyard-draft-${reviewKey}:`;
    // Seed both before the page loads. The fresh draft is the proof that the
    // restore pass ran: once its form is open, a stale one would be too.
    await page.addInitScript((storagePrefix) => {
      // Different lines, so a wrongly restored stale draft adds a second form.
      const base = { filePath: 'plan.md', editingId: null, side: '' };
      localStorage.setItem(storagePrefix + 'stale', JSON.stringify({
        ...base, startLine: 3, endLine: 3, afterBlockIndex: 1, body: 'Old stale draft',
        savedAt: Date.now() - (25 * 60 * 60 * 1000), // 25 hours ago
      }));
      localStorage.setItem(storagePrefix + 'fresh', JSON.stringify({
        ...base, startLine: 1, endLine: 1, afterBlockIndex: 0, body: 'Fresh draft', savedAt: Date.now(),
      }));
      // Another review's draft on the same port: left alone, never restored.
      localStorage.setItem('hunkyard-draft-another-review:other', JSON.stringify({
        ...base, startLine: 2, endLine: 2, afterBlockIndex: 0, body: 'Another review', savedAt: Date.now(),
      }));
    }, prefix);

    await loadPage(page);
    const section = await mdSection(page);
    await expect(section.locator('.comment-form textarea')).toHaveValue('Fresh draft');
    await expect(page.locator('.comment-form')).toHaveCount(1);
    await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), prefix + 'stale')).toBeNull();
    expect(await page.evaluate(() => localStorage.getItem('hunkyard-draft-another-review:other'))).not.toBeNull();
  });
});

// The agent's round reaches a page whose reviewer went back to editing.
test.describe('Drafts across a round', () => {
  let serverFile = '';
  let original = '';

  test.beforeEach(async ({ request }) => {
    await roundComplete(request);
    await clearAllComments(request);
    serverFile = path.join(await sessionCwd(request), 'server.go');
    original = fs.readFileSync(serverFile, 'utf-8');
  });

  test.afterEach(async ({ request }) => {
    fs.writeFileSync(serverFile, original);
    await roundComplete(request);
  });

  async function backToEditing(page: Page) {
    const connected = page.waitForResponse(r => new URL(r.url()).pathname === '/api/events' && r.ok());
    await loadPage(page);
    await connected;
    await submitReview(page);
    await page.locator('#backToEditing').click();
    await expect(page.locator('#waitingOverlay')).not.toHaveClass(/active/);
  }

  test('an open comment follows its line and can be sent', async ({ page, request }) => {
    await backToEditing(page);
    const form = await openLineComment(page, await goSection(page), 5);
    await form.locator('textarea').fill('Half a thought');
    await form.locator('.comment-label-chip', { hasText: 'blocking' }).click();
    await form.locator('textarea').focus();

    fs.writeFileSync(serverFile, original.replace('package main\n', '// Added by the agent.\n// And this.\npackage main\n'));
    await roundComplete(request);

    const moved = page.locator('.comment-form', { hasText: 'Comment on Line 7' });
    await expect(moved.locator('textarea')).toHaveValue('Half a thought');
    await expect(moved.locator('.comment-label-chip', { hasText: 'blocking' })).toHaveAttribute('aria-pressed', 'true');
    await expect(moved.locator('textarea')).toBeFocused();
    await expect(page.locator('.comment-form')).toHaveCount(1);
    await page.keyboard.type(', finished');
    await moved.locator('.btn-primary').click();
    await expect(page.locator('.comment-form')).toHaveCount(0);
    const saved = await request.get('/api/file/comments?path=server.go').then(r => r.json());
    expect(saved).toEqual([expect.objectContaining({ body: 'Half a thought, finished', start_line: 7, end_line: 7, blocking: true })]);
    await expect.poll(() => draftCount(page)).toBe(0);
  });

  test('a comment that moves to where another was keeps its own text', async ({ page, request }) => {
    await backToEditing(page);
    const go = await goSection(page);
    await (await openLineComment(page, go, 5)).locator('textarea').fill('First');
    await (await openLineComment(page, go, 7)).locator('textarea').fill('Second');

    fs.writeFileSync(serverFile, '// Added by the agent.\n// And this.\n' + original);
    await roundComplete(request);

    const on = (line: number) => page.locator('.comment-form', { hasText: `Comment on Line ${line}` }).locator('textarea');
    await expect(on(9)).toHaveValue('Second');
    await expect(on(7)).toHaveValue('First');
    expect(await page.evaluate(() => Object.keys(localStorage).filter(k => k.startsWith('hunkyard-draft-'))
      .map(k => JSON.parse(localStorage.getItem(k)!)).map(d => `${d.startLine} ${d.body}`).sort())).toEqual(['7 First', '9 Second']);
  });

  test('comments whose lines become one keep both texts', async ({ page, request }) => {
    await backToEditing(page);
    const go = await goSection(page);
    await (await openLineComment(page, go, 6)).locator('textarea').fill('On the deleted line');
    await (await openLineComment(page, go, 7)).locator('textarea').fill('On the next line');

    const lines = original.split('\n');
    fs.writeFileSync(serverFile, lines.slice(0, 5).concat(lines.slice(6)).join('\n'));
    await roundComplete(request);

    const form = page.locator('.comment-form', { hasText: 'Comment on Line 6' });
    await expect(form.locator('textarea')).toHaveValue('On the deleted line\n\nOn the next line');
    await expect(page.locator('.comment-form')).toHaveCount(1);
    await page.reload();
    await expect((await goSection(page)).locator('.comment-form textarea')).toHaveValue('On the deleted line\n\nOn the next line');
  });

  test('an open reply and an edit keep their text', async ({ page, request }) => {
    const replyTo = await addComment(request, 'server.go', 5, 'Reply to me');
    await addComment(request, 'handler.js', 3, 'Edit me');
    await backToEditing(page);

    const go = await goSection(page);
    await go.locator('.reply-input').click();
    await go.locator('.reply-textarea').fill('Half a reply');
    const js = await jsSection(page);
    await js.locator('.comment-card').getByTitle('Edit').click();
    await js.locator('.comment-form textarea').fill('Half an edit');

    await roundComplete(request);
    await expect(js.locator('.comment-form textarea')).toHaveValue('Half an edit');
    await expect((await goSection(page)).locator(`.comment-card[data-comment-id="${replyTo.id}"] .reply-textarea`)).toHaveValue('Half a reply');
  });

  test('a draft left before the round is sent after a reload', async ({ page, request }) => {
    await loadPage(page);
    const form = await openLineComment(page, await goSection(page), 5);
    await form.locator('textarea').fill('Written before the round');
    await expect.poll(() => draftCount(page)).toBe(1);
    await page.goto('about:blank');

    fs.writeFileSync(serverFile, '// Added by the agent.\n' + original);
    await roundComplete(request);
    await loadPage(page);
    await goSection(page);
    const moved = page.locator('.comment-form', { hasText: 'Comment on Line 6' });
    await expect(moved.locator('textarea')).toHaveValue('Written before the round');
    await moved.locator('.btn-primary').click();
    await expect(page.locator('.comment-form')).toHaveCount(0);
    expect(await request.get('/api/file/comments?path=server.go').then(r => r.json())).toHaveLength(1);
  });
});
