const { describe, it, beforeEach } = require('node:test');
const assert = require('node:assert/strict');

const store = {};
global.localStorage = {
  getItem: (k) => store[k] ?? null,
  setItem: (k, v) => { store[k] = v; },
  removeItem: (k) => { delete store[k]; },
  get length() { return Object.keys(store).length; },
  key: (i) => Object.keys(store)[i] ?? null,
};

global.window = { hunkyard: {} };

const draft = require('../hunkyard-draft.js');

describe('hunkyard-draft', () => {
  beforeEach(() => {
    Object.keys(store).forEach(k => delete store[k]);
  });

  it('saveDraftImmediate writes to localStorage', () => {
    draft.saveDraftImmediate('test-key', { body: 'hello' });
    const loaded = draft.loadDraft('test-key');
    assert.deepEqual(loaded, { body: 'hello' });
  });

  it('clearDraft removes from localStorage', () => {
    draft.saveDraftImmediate('test-key', { body: 'hello' });
    draft.clearDraft('test-key');
    assert.equal(draft.loadDraft('test-key'), null);
  });

  it('loadDraft returns null for missing key', () => {
    assert.equal(draft.loadDraft('nonexistent'), null);
  });
});

describe('hunkyard-draft review scope', () => {
  beforeEach(() => {
    Object.keys(store).forEach(k => delete store[k]);
  });

  it('keeps two reviews on the same port apart', () => {
    draft.setScope('review-a');
    draft.saveDraftImmediate('README.md:3', { body: 'from review a' });
    assert.ok(draft.keyPrefix().startsWith('hunkyard-draft-review-a:'));
    draft.setScope('review-b');
    assert.equal(draft.loadDraft('README.md:3'), null);
    draft.saveDraftImmediate('README.md:3', { body: 'from review b' });
    draft.setScope('review-a');
    assert.deepEqual(draft.loadDraft('README.md:3'), { body: 'from review a' });
    draft.setScope('');
  });
});

describe('hunkyard-draft stored drafts', () => {
  beforeEach(() => {
    Object.keys(store).forEach(k => delete store[k]);
    draft.setScope('review');
  });

  it('lists this review\'s drafts and drops the expired and unreadable ones', () => {
    const now = Date.now();
    draft.saveDraftImmediate('fresh', { body: 'keep', savedAt: now });
    draft.saveDraftImmediate('old', { body: 'drop', savedAt: now - 25 * 60 * 60 * 1000 });
    store['hunkyard-draft-review:broken'] = '{';
    store['hunkyard-draft-other:theirs'] = JSON.stringify({ body: 'theirs', savedAt: 0 });
    assert.deepEqual(draft.storedDrafts(), [{ formKey: 'fresh', data: { body: 'keep', savedAt: now } }]);
    assert.deepEqual(Object.keys(store).sort(), ['hunkyard-draft-other:theirs', 'hunkyard-draft-review:fresh']);
  });
});

describe('hunkyard-draft following lines', () => {
  const before = ['func a() {', '\tone()', '}', '', 'func b() {', '\ttwo()', '}', '', 'func c() {', '\tthree()', '}'];
  const cases = [
    { name: 'unchanged', start: 6, end: 6, after: before, want: [6, 6] },
    { name: 'lines added above', start: 6, end: 6, after: ['// x', '// y', ...before], want: [8, 8] },
    { name: 'a repeated line is told apart by its neighbours', start: 7, end: 7, after: ['1', '2', '3', '4', ...before], want: [11, 11] },
    { name: 'the commented line itself was rewritten', start: 6, end: 6, after: ['// x', ...before.map(l => l === '\ttwo()' ? '\t2()' : l)], want: [7, 7] },
    { name: 'a range', start: 5, end: 7, after: before.slice(4), want: [1, 3] },
    { name: 'everything gone', start: 9, end: 11, after: ['new', 'text'], want: [2, 2] },
  ];
  for (const c of cases) {
    it(c.name, () => {
      const around = draft.linesAround(before.join('\n'), c.start, c.end);
      const moved = draft.followLines(around, c.start, c.end, c.after.join('\n'));
      assert.deepEqual([moved.startLine, moved.endLine], c.want);
    });
  }

  it('keeps a draft saved without its lines inside the file', () => {
    assert.deepEqual(draft.followLines(undefined, 8, 9, 'a\nb'), { startLine: 2, endLine: 2 });
  });
});
