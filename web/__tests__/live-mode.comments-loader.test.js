'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { create } = require('../live-mode.comments-loader.js');

function makeShared(routes) {
  const log = [];
  return {
    log,
    fetchJSON: async function (url) {
      log.push(url);
      const handler = routes[url];
      if (handler == null) {
        const err = new Error('no route for ' + url);
        err.status = 404;
        throw err;
      }
      return typeof handler === 'function' ? handler(url) : handler;
    },
  };
}

test('loadAllComments refetches /api/session so freshly-added files are picked up', async () => {
  const state = {
    session: { review_round: 1, files: [] },
    currentRound: 2,
  };
  const replyComment = {
    id: 'c_433d21',
    body: 'pin body',
    author: 'me',
    review_round: 1,
    replies: [{
      id: 'rp_4df4c7',
      body: 'Acknowledged. No changes.',
      author: 'Claude Code',
    }],
    dom_anchor: { pathname: '/' },
  };
  const shared = makeShared({
    '/api/session': { review_round: 2, files: [{ path: '/' }] },
    '/api/file/comments?path=%2F': [replyComment],
  });
  const loader = create({ state, shared });
  await loader.loadAllComments();

  assert.equal(state.comments && state.comments.length, 1,
    'state.comments must be populated from the freshly-fetched file list');
  const got = state.comments[0];
  assert.equal(got.id, 'c_433d21');
  assert.ok(Array.isArray(got.replies) && got.replies.length === 1,
    'reply must round-trip into state.comments');
  assert.equal(got.replies[0].body, 'Acknowledged. No changes.');
  assert.deepEqual(state.session.files, [{ path: '/' }]);
  assert.equal(state.session.review_round, 2);
});

test('OLD inline logic (without session refresh) misses the reply — pins down the regression', async () => {
  const state = { session: { files: [] }, currentRound: 2 };
  const shared = makeShared({
    '/api/file/comments?path=%2F': [{
      id: 'c_433d21', body: 'pin body', replies: [{ id: 'rp_4df4c7', body: 'reply' }],
      dom_anchor: { pathname: '/' },
    }],
  });
  async function brokenLoader() {
    const s = state.session || {};
    const files = (s.files || []).map((f) => f.path);
    if (!files.length) return;
    const results = await Promise.all(files.map((p) =>
      shared.fetchJSON('/api/file/comments?path=' + encodeURIComponent(p))
        .then((list) => Array.isArray(list) ? list : [])));
    state.comments = results.reduce((a, b) => a.concat(b), []);
  }
  await brokenLoader();
  assert.equal(state.comments, undefined,
    'OLD logic short-circuits with no fetch — proves the bug existed');
  assert.equal(shared.log.length, 0,
    'OLD logic never fetched /api/file/comments because files was empty');
});

test('loadAllComments tolerates a transient /api/session failure (falls back to stale)', async () => {
  const state = {
    session: { review_round: 1, files: [{ path: '/' }] },
    comments: [{ id: 'old', body: 'stale' }],
  };
  const shared = makeShared({
    '/api/session': () => { const e = new Error('503'); e.status = 503; throw e; },
    '/api/file/comments?path=%2F': [{
      id: 'c1', body: 'fresh', replies: [],
      dom_anchor: { pathname: '/' },
    }],
  });
  await create({ state, shared }).loadAllComments();
  assert.equal(state.comments.length, 1);
  assert.equal(state.comments[0].id, 'c1', 'stale session still drives a fetch');
});

test('a failed comment request keeps that page\'s comments and open forms', async () => {
  const session = { review_round: 1, files: [{ path: '/' }, { path: '/other' }] };
  const state = {
    session,
    comments: [
      { id: 'kept', path: '/', file_path: '/', _replyOpen: true, _replyDraft: 'not sent yet' },
      { id: 'deleted', path: '/other', file_path: '/other' },
    ],
  };
  const responses = {
    '/api/session': session,
    '/api/file/comments?path=%2F': () => { throw new Error('503'); },
    '/api/file/comments?path=%2Fother': [],
  };
  await create({ state, shared: makeShared(responses) }).loadAllComments();
  assert.deepEqual(state.comments.map((c) => c.id), ['kept'],
    'an empty answer removes comments, a failed request does not');

  responses['/api/file/comments?path=%2F'] = [{ id: 'kept', replies: [] }];
  await create({ state, shared: makeShared(responses) }).loadAllComments();
  assert.equal(state.comments[0]._replyDraft, 'not sent yet');
});

test('a comment deleted while another request fails stays deleted', async () => {
  const session = { review_round: 1, files: [{ path: '/' }, { path: '/slow' }] };
  const state = { session, comments: [{ id: 'deleted', path: '/', file_path: '/' }] };
  await create({ state, shared: makeShared({
    '/api/session': session,
    '/api/file/comments?path=%2F': () => { throw new Error('503'); },
    '/api/file/comments?path=%2Fslow': () => new Promise((resolve) => {
      setImmediate(() => { state.comments = []; resolve([]); });
    }),
  }) }).loadAllComments();
  assert.deepEqual(state.comments, []);
});

test('loadAllComments early-returns if even the refreshed session has no files', async () => {
  const state = { session: { files: [] }, comments: [{ id: 'optimistic' }] };
  const shared = makeShared({
    '/api/session': { files: [], review_round: 1 },
  });
  await create({ state, shared }).loadAllComments();
  assert.deepEqual(state.comments, [{ id: 'optimistic' }],
    'no-op when there are no files — preserves optimistic insertions');
  assert.equal(shared.log.length, 1, 'only /api/session is hit, no comment fetches');
});

test('a reload keeps open reply and edit composers with their drafts', async () => {
  const state = {
    session: { review_round: 1, files: [{ path: '/' }] },
    currentRound: 1,
    comments: [
      { id: 'c1', body: 'pin one', _replyOpen: true, _replyDraft: 'typing a reply' },
      { id: 'c2', body: 'pin two', _editOpen: true, _editDraft: 'revised text' },
      { id: 'c3', body: 'pin three', _replyEdits: { r3: 'reworded reply' } },
    ],
  };
  const shared = makeShared({
    '/api/session': { review_round: 1, files: [{ path: '/' }] },
    '/api/file/comments?path=%2F': [
      { id: 'c1', body: 'pin one', replies: [{ id: 'r1', body: 'agent reply' }], dom_anchor: { pathname: '/' } },
      { id: 'c2', body: 'pin two', dom_anchor: { pathname: '/' } },
      { id: 'c3', body: 'pin three', dom_anchor: { pathname: '/' } },
    ],
  });
  await create({ state, shared }).loadAllComments();
  const byId = Object.fromEntries(state.comments.map((c) => [c.id, c]));
  assert.equal(byId.c1._replyOpen, true);
  assert.equal(byId.c1._replyDraft, 'typing a reply');
  assert.equal(byId.c1.replies.length, 1);
  assert.equal(byId.c2._editOpen, true);
  assert.equal(byId.c2._editDraft, 'revised text');
  assert.deepEqual(byId.c3._replyEdits, { r3: 'reworded reply' });
});
