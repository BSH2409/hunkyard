import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { askFixtureDecision, clearAllComments, fileItem, goSection, loadPage, openLineComment, reviewScroller, submitReviewDialog, getReviewFilePath, readFixtureState } from './helpers';

test.beforeEach(async ({ request }) => { await clearAllComments(request); });

test('conversation code references navigate to the reviewed file and line', async ({ page, request }) => {
  await expect(await request.post('/api/comments', { data: { body: 'Please inspect `server.go:5` and @utils.go:3.' } })).toBeOK();
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  const reference = page.locator('#reviewConversation .code-reference').filter({ hasText: 'server.go:5' });
  await expect(reference).toHaveCount(1);
  await expect(reference).toBeVisible();
  await reference.click();
  await expect(page.locator('.tree-file.active')).toHaveAttribute('data-tree-path', 'server.go');
  await expect(page.locator('.pierre-file-header[data-file-path="server.go"]')).toBeVisible();
  const second = page.locator('#reviewConversation .code-reference').filter({ hasText: '@utils.go:3' });
  await second.focus();
  await second.press('Enter');
  await expect(page.locator('.tree-file.active')).toHaveAttribute('data-tree-path', 'utils.go');
});

test('conversation fits a narrow viewport and closes with Escape', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  const panel = page.locator('#reviewChatPanel');
  await expect(panel).toBeVisible();
  const box = await panel.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(375);
  await page.locator('.review-chat-close').focus();
  await page.keyboard.press('Escape');
  await expect(panel).toBeHidden();
  await expect(page.locator('#reviewChatToggle')).toBeFocused();
});

test('the launcher leaves the page while a comment is written, and the open chat stays', async ({ page }) => {
  await loadPage(page);
  const launcher = page.locator('#reviewChatToggle');
  const form = await openLineComment(page, await goSection(page), 5);
  await form.locator('textarea').focus();
  await expect(launcher).toBeHidden();
  await form.getByRole('button', { name: 'Cancel' }).click();
  await expect(launcher).toBeVisible();
  const textarea = (await openLineComment(page, await goSection(page), 5)).locator('textarea');
  await page.locator('#fileTreeToggle').focus();
  await launcher.click();
  await textarea.focus();
  await expect(page.locator('#reviewChatPanel')).toBeVisible();
});

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`beside a question from the agent, the chat fits at ${viewport.width}px and the last file is not covered`, async ({ page, request }) => {
    await page.setViewportSize(viewport);
    await askFixtureDecision(request, { question: 'Rename the package?', options: ['yes', 'no'] });
    await loadPage(page);
    await page.locator('#decisionDock').getByRole('button', { name: 'Minimise questions' }).click();
    const launcher = (await page.locator('#reviewChatToggle').boundingBox())!;
    const files = await page.locator('.tree-file').evaluateAll(rows => rows.map(row => (row as HTMLElement).dataset.treePath!));
    const scroller = reviewScroller(page);
    await expect(async () => {
      await scroller.evaluate(el => { el.scrollTop = el.scrollHeight; });
      const last = (await fileItem(page, files[files.length - 1]).boundingBox({ timeout: 500 }))!;
      expect(last.y + last.height).toBeLessThanOrEqual(launcher.y);
    }).toPass({ timeout: 10_000 });

    await page.locator('#reviewChatToggle').click();
    const header = (await page.locator('.header').first().boundingBox())!;
    const panel = (await page.locator('#reviewChatPanel').boundingBox())!;
    expect(panel.y).toBeGreaterThanOrEqual(header.y + header.height);
  });
}

test('reviewing changes reveals and focuses a draft in the closed chat', async ({ page }) => {
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  const composer = page.locator('#reviewConversation .review-chat-composer textarea');
  await composer.fill('Keep this draft');
  await page.locator('.review-chat-close').click();
  await expect(page.locator('#reviewChatPanel')).toBeHidden();
  await page.locator('#finishBtn').click();
  await expect(page.locator('#reviewChatPanel')).toBeVisible();
  await expect(composer).toHaveValue('Keep this draft');
  await expect(composer).toBeFocused();
  await expect(page.locator('#publishReviewDialog')).toBeHidden();
});

test('conversation sends through the existing review publication flow', async ({ page, request }) => {
  await expect(await request.post('/api/comments', { data: { body: 'Please check the dependency' } })).toBeOK();
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  await page.locator('#reviewChatSend').click();
  const response = page.waitForResponse(r => r.url().includes('/api/finish') && r.request().method() === 'POST');
  await submitReviewDialog(page, 'comment');
  const publication = await (await response).json();
  expect(publication.batch.comments.some((c: {body: string}) => c.body === 'Please check the dependency')).toBe(true);
  await expect(page.locator('#reviewChatSend')).toBeEnabled();
  await page.locator('#backToEditing').click();
  await page.locator('#reviewChatSend').click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
  await page.locator('#publishReviewCancel').click();
});

test('pressing Enter twice sends a message once', async ({ page, request }) => {
  await loadPage(page);
  await page.getByRole('button', { name: /Open review conversation/ }).click();
  const composer = page.locator('.review-chat-composer textarea');
  await composer.fill('Only once.');
  const sent = page.waitForResponse((r) => r.url().endsWith('/api/finish') && r.request().method() === 'POST');
  // A second send would pass its trust check only after the first was sent.
  let checks = 0;
  await page.route('**/api/config', async (route) => {
    if (++checks > 1) await sent;
    await route.continue();
  });
  await composer.evaluate((textarea) => {
    for (let i = 0; i < 2; i++) textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  });
  await sent;
  await expect(composer).toHaveValue('');
  await expect(page.locator('#reviewConversation').getByText('Only once.', { exact: true })).toHaveCount(1);
  expect(checks).toBe(1);
  expect((await request.get('/api/comments').then((r) => r.json())).map((c: { body: string }) => c.body)).toEqual(['Only once.']);
});

test('resizing from the upper-left keeps the room anchored on the right', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  const panel = page.locator('#reviewChatPanel');
  const before = await panel.boundingBox();
  const handle = page.getByRole('button', { name: 'Resize conversation', exact: true });
  const grip = await handle.boundingBox();
  expect(grip!.x).toBeLessThan(before!.x + 10);
  await page.mouse.move(grip!.x + grip!.width / 2, grip!.y + grip!.height / 2);
  await page.mouse.down();
  await page.mouse.move(grip!.x - 80, grip!.y - 60, { steps: 6 });
  await page.mouse.up();
  const after = await panel.boundingBox();
  expect(after!.width).toBeGreaterThan(before!.width + 50);
  expect(after!.height).toBeGreaterThan(before!.height + 30);
  expect(Math.abs(after!.x + after!.width - before!.x - before!.width)).toBeLessThan(2);
});

test('agents must be explicitly invited before a group request', async ({ page, request }) => {
  await loadPage(page);
  await page.locator('#reviewChatToggle').click();
  await expect(page.locator('.review-chat-composer-actions')).toContainText('Send to the terminal session that opened this review');
  const claude = page.getByRole('button', { name: 'Ask Claude', exact: true });
  const codex = page.getByRole('button', { name: 'Ask Codex', exact: true });
  await expect(claude).toBeVisible();
  await expect(codex).toBeVisible();
  await expect(claude.locator('img').first()).toHaveAttribute('src', 'images/integrations/claude-code-dark.svg');
  await claude.click();
  await expect.poll(async () => (await (await request.get('/api/discussion')).json()).participants).toContain('claude');
  await expect(claude).toHaveAttribute('aria-pressed', 'true');
  await codex.click();
  await expect(codex).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.review-chat-heading')).toContainText('You · Claude · Codex');
  await expect(page.locator('.review-chat-composer-actions')).toContainText('Send to Claude + Codex');
  const composer = page.getByRole('textbox', { name: 'Message the review conversation', exact: true });
  await composer.fill('@Claude can you explain this?');
  await expect(page.locator('.review-chat-composer-actions')).toContainText('Send to Claude');
  await expect(page.locator('.review-chat-composer-actions')).not.toContainText('Codex');
  await claude.click();
  await expect(claude).toHaveAttribute('aria-pressed', 'false');
  await expect(composer).toHaveValue('@Claude can you explain this?');
  await expect(page.getByRole('button', { name: 'Send message', exact: true })).toBeDisabled();
  await composer.clear();
  await expect((await (await request.get('/api/discussion')).json()).requests).toHaveLength(0);
  await page.evaluate(async () => {
    await fetch('/api/discussion', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ participants: [] }) });
  });
});

test('both agents appear on the left and unread replies badge the launcher', async ({ page, request }) => {
  const parent = await (await request.post('/api/comments', { data: { body: 'Discuss the staged dependency', author: 'Reviewer' } })).json();
  const reviewPath = await getReviewFilePath(request);
  await expect(() => { expect(fs.readFileSync(reviewPath, 'utf8')).toContain(parent.id); }).toPass();
  const fixture = readFixtureState();
  const home = fixture.FAKE_HOME;
  const key = path.basename(path.dirname(reviewPath));
  await loadPage(page);
  const replyFromAgent = (author: string, body: string) => execFileSync(fixture.HUNKYARD_BIN, ['comment', '--session', key, '--reply-to', parent.id, '--author', author, body], {
    cwd: fixture.HUNKYARD_FIXTURE_DIR,
    env: { ...process.env, HOME: home, USERPROFILE: home, HUNKYARD_OWNER_ID: `codex:e2e:${home}` },
    timeout: 10_000,
  });
  for (const author of ['Claude', 'Codex']) replyFromAgent(author, author + ' review advice');
  await expect(page.locator('#reviewChatUnread')).toHaveText('2');
  await expect(page.locator('#reviewChatUnread')).toBeVisible();
  await page.locator('#reviewChatToggle').click();
  await expect(page.locator('.review-chat-row--sent')).toHaveCount(1);
  await expect(page.locator('.review-chat-row--received')).toHaveCount(2);
  await expect(page.locator('.review-chat-agent-badge')).toHaveCount(2);
  const sent = await page.locator('.review-chat-row--sent .review-chat-message').boundingBox();
  const received = await page.locator('.review-chat-row--received .review-chat-message').first().boundingBox();
  expect(sent!.x).toBeGreaterThan(received!.x);
  await expect(page.locator('#reviewChatUnread')).toBeHidden();
  const composer = page.getByRole('textbox', { name: 'Message the review conversation', exact: true });
  await composer.fill('Draft while agents reply');
  replyFromAgent('Claude', 'A follow-up while you type');
  await expect(page.locator('.review-chat-row--received')).toHaveCount(3);
  await expect(composer).toHaveValue('Draft while agents reply');
  await expect(composer).toBeFocused();
  await page.locator('.review-chat-close').click();
  await page.reload();
  await expect(page.locator('#reviewChatUnread')).toBeHidden();
});
