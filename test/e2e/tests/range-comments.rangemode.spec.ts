import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage } from './helpers';
import { ensureRangeFocus } from './range-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
  await ensureRangeFocus(request);
});

test('comment in range mode stamps head_sha and diff_scope', async ({ request }) => {
  const post = await request.post('/api/file/comments?path=b.txt', {
    data: { start_line: 1, end_line: 1, side: 'RIGHT', body: 'hello' },
  });
  expect(post.ok()).toBeTruthy();

  const res = await request.get('/api/file/comments?path=b.txt');
  expect(res.ok()).toBeTruthy();
  const comments = await res.json();
  expect(comments.length).toBeGreaterThan(0);
  expect(comments[0].head_sha).toBeTruthy();
  expect(comments[0].diff_scope).toBe('layer');
});

test('range-mode comment seeded with side=RIGHT does not render as outdated', async ({ page, request }) => {
  await request.post('/api/file/comments?path=b.txt', {
    data: { start_line: 1, end_line: 1, side: 'RIGHT', body: 'should render inline, not outdated' },
  });

  await loadPage(page);

  const outdatedSection = page.locator('.outdated-diff-comments');
  await expect(outdatedSection).toHaveCount(0);
  await expect(page.locator('.outdated-badge')).toHaveCount(0);

  await expect(page.getByText('should render inline, not outdated')).toBeVisible();
});
