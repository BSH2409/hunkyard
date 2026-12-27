import { test, expect, type Page, type APIRequestContext } from '@playwright/test';
import {
  addComment, clearAllComments, loadPage, revealFile, fileItem, diffLine, openLineComment,
  reviewScroller, nextFrames,
} from './helpers';

function planSection(page: Page) {
  return revealFile(page, 'plan.md');
}

function mainGoSection(page: Page) {
  return revealFile(page, 'main.go');
}

function exSection(page: Page) {
  return revealFile(page, 'handler.ex');
}

async function expectCommentOn(request: APIRequestContext, filePath: string, line: number, body: string) {
  await expect.poll(async () => {
    const comments = await (await request.get(`/api/file/comments?path=${encodeURIComponent(filePath)}`)).json();
    return comments.map((c: { start_line: number; end_line: number; body: string }) => `${c.start_line}-${c.end_line}:${c.body}`);
  }).toEqual([`${line}-${line}:${body}`]);
}

// Items mount as they scroll into view (a rendered diagram can mount a frame
// after the file below it), so each header's position within the list is
// recorded and the paths sorted by it, rather than trusting the order headers
// happen to be first seen in.
async function listOrder(page: Page): Promise<string[]> {
  const scroller = reviewScroller(page);
  const offsets = new Map<string, number>();
  await scroller.evaluate(el => el.scrollTo(0, 0));
  for (let step = 0; step < 200; step++) {
    const found = await scroller.evaluate(list => {
      const listTop = list.getBoundingClientRect().top - list.scrollTop;
      return Array.from(document.querySelectorAll('.pierre-file-header[data-file-path]')).map(el => ({
        p: el.getAttribute('data-file-path') || '',
        offset: el.getBoundingClientRect().top - listTop,
      }));
    });
    for (const { p, offset } of found) if (!offsets.has(p)) offsets.set(p, offset);
    const atEnd = await scroller.evaluate(el => {
      const before = el.scrollTop;
      el.scrollTop = before + el.clientHeight / 2;
      return el.scrollTop === before;
    });
    if (atEnd) break;
    await nextFrames(page);
  }
  return [...offsets.entries()].sort((a, b) => a[1] - b[1]).map(([p]) => p);
}

test.describe('Multi-File Mode — Loading', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllComments(request);
    await loadPage(page);
  });

  test('file tree lists all files including directory contents, with nested names and count', async ({ page, request }) => {
    await expect(page.locator('.tree-file')).toHaveCount(6);
    await expect(page.locator('.tree-file-name', { hasText: 'utils.ex' })).toBeVisible();
    await expect(page.locator('.tree-file-name', { hasText: 'config.ex' })).toBeVisible();
    await expect(page.locator('#fileTreeCount')).toHaveText('6');
    const session = await (await request.get('/api/session')).json();
    expect(session.mode).toBe('files');
  });

  test('displays all file sections', async ({ page }) => {
    await expect((await planSection(page)).locator('.document-wrapper')).toBeVisible();
    await expect(diffLine(await mainGoSection(page), 1)).toBeVisible();
    await expect(diffLine(await exSection(page), 1)).toBeVisible();
    await expect(diffLine(await revealFile(page, 'lib/utils.ex'), 1)).toBeVisible();
    await expect(diffLine(await revealFile(page, 'lib/config.ex'), 1)).toBeVisible();
  });

  test('preserves CLI argument order (does not sort alphabetically)', async ({ page }) => {
    await expect(page.locator('.pierre-file-header').first()).toBeVisible();
    expect(await listOrder(page)).toEqual([
      'plan.md',
      'main.go',
      'handler.ex',
      'flow.mmd',
      'lib/config.ex',
      'lib/utils.ex',
    ]);
  });
});

test.describe('Multi-File Mode — Code File Rendering', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllComments(request);
    await loadPage(page);
  });

  test('Go file renders with syntax-highlighted code', async ({ page }) => {
    const section = await mainGoSection(page);
    await expect(diffLine(section, 1)).toContainText('package');
    await expect(section.locator('code[data-additions], code[data-deletions], code[data-unified]')).toHaveCount(0);
    await expect(section.locator('code[data-code] [data-content] span[style*="--diffs-token"]').first()).toBeVisible();
  });

  test('Elixir file renders with code content', async ({ page }) => {
    const section = await exSection(page);
    await expect(section.locator('code[data-code]')).toContainText('defmodule');
    await expect(section.locator('code[data-code]')).toContainText('def handle_request');
  });

  test('markdown file renders in document view by default', async ({ page }) => {
    const section = await planSection(page);
    const docWrapper = section.locator('.document-wrapper');
    await expect(docWrapper).toBeVisible();
    await expect(section).toContainText('Migration Plan');
  });
});

test.describe('Multi-File Mode — Comments on Code Files', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('can add a comment on a Go file line', async ({ page, request }) => {
    await loadPage(page);
    const section = await mainGoSection(page);
    const form = await openLineComment(page, section, 1);

    const textarea = form.locator('textarea');
    await textarea.fill('Comment on Go code');
    await form.locator('.btn-primary').click();

    const card = section.locator('.comment-card');
    await expect(card).toBeVisible();
    await expect(card.locator('.comment-body')).toContainText('Comment on Go code');
    await expectCommentOn(request, 'main.go', 1, 'Comment on Go code');
  });

  test('can add a comment on an Elixir file line', async ({ page, request }) => {
    await loadPage(page);
    const section = await exSection(page);
    const form = await openLineComment(page, section, 1);

    const textarea = form.locator('textarea');
    await textarea.fill('Comment on Elixir code');
    await form.locator('.btn-primary').click();

    const card = section.locator('.comment-card');
    await expect(card).toBeVisible();
    await expect(card.locator('.comment-body')).toContainText('Comment on Elixir code');
    await expectCommentOn(request, 'handler.ex', 1, 'Comment on Elixir code');
  });

  test('can add a comment on a nested directory file', async ({ page, request }) => {
    await loadPage(page);
    const section = await revealFile(page, 'lib/utils.ex');
    const form = await openLineComment(page, section, 1);

    const textarea = form.locator('textarea');
    await textarea.fill('Comment on nested file');
    await form.locator('.btn-primary').click();

    const card = section.locator('.comment-card');
    await expect(card).toBeVisible();
    await expect(card.locator('.comment-body')).toContainText('Comment on nested file');
    await expectCommentOn(request, 'lib/utils.ex', 1, 'Comment on nested file');
  });

  test('comment count reflects comments across all files', async ({ page, request }) => {
    await addComment(request, 'main.go', 1, 'Go comment');
    await addComment(request, 'handler.ex', 1, 'Elixir comment');
    await addComment(request, 'lib/utils.ex', 1, 'Nested comment');
    await loadPage(page);

    const countEl = page.locator('#commentCount');
    await expect(countEl).toBeVisible();
    await expect(countEl).toHaveAttribute('title', /3 unresolved/);
  });
});

test.describe('Multi-File Mode — File Tree Interaction', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('clicking a file in the tree scrolls to that section', async ({ page }) => {
    await loadPage(page);
    const treeFile = page.locator('.tree-file-name', { hasText: 'config.ex' });
    await treeFile.click();

    const header = page.locator('.pierre-file-header[data-file-path="lib/config.ex"]');
    await expect(header).toBeInViewport();
    await expect(diffLine(fileItem(page, 'lib/config.ex'), 1)).toBeInViewport();
  });

  test('file tree shows comment badges for files with comments', async ({ page, request }) => {
    await addComment(request, 'main.go', 1, 'Badge test');
    await loadPage(page);

    const goTreeFile = page.locator('.tree-file').filter({ hasText: 'main.go' });
    const badge = goTreeFile.locator('.tree-comment-badge');
    await expect(badge).toBeVisible();
    await expect(badge).toContainText('1');
  });
});
