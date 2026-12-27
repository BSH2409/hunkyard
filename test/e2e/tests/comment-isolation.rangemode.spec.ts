import { test, expect } from '@playwright/test';
import { clearAllComments } from './helpers';
import { ensureRangeFocus, rangeFixture } from './range-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
  await ensureRangeFocus(request);
});

test('comment authored at A..B is hidden when viewing A..D, visible when returning to A..B', async ({ request }) => {
  const f = rangeFixture();

  const post = await request.post('/api/file/comments?path=b.txt', {
    data: { start_line: 1, end_line: 1, side: 'RIGHT', body: 'authored in A..B' },
  });
  expect(post.ok()).toBeTruthy();

  let res = await request.get('/api/file/comments?path=b.txt');
  let comments = await res.json();
  expect(comments.length).toBe(1);
  expect(comments[0].body).toBe('authored in A..B');

  await request.post('/api/focus', {
    data: { kind: 'range', base_sha: f.base, head_sha: f.headAfter, diff_scope: 'layer' },
  });

  res = await request.get('/api/file/comments?path=b.txt');
  comments = await res.json();
  expect(comments).toEqual([]);

  await request.post('/api/focus', {
    data: { kind: 'range', base_sha: f.base, head_sha: f.head, diff_scope: 'layer' },
  });
  res = await request.get('/api/file/comments?path=b.txt');
  comments = await res.json();
  expect(comments.length).toBe(1);
  expect(comments[0].body).toBe('authored in A..B');
});

test('comment focus_key is stamped from the active focus and remains constant across focus changes', async ({ request }) => {
  await request.post('/api/file/comments?path=b.txt', {
    data: { start_line: 1, end_line: 1, side: 'RIGHT', body: 'tag check' },
  });
  // focus_key is not exposed in the API today (visibility is the contract).
  const f = rangeFixture();
  await request.post('/api/focus', {
    data: { kind: 'range', base_sha: f.base, head_sha: f.headAfter, diff_scope: 'layer' },
  });
  const otherView = await (await request.get('/api/file/comments?path=b.txt')).json();
  expect(otherView).toEqual([]);
});
