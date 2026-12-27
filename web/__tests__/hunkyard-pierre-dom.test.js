'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const dom = require('../hunkyard-pierre-dom.js');

test('range selectors keep old and new sides separate and do not invent rows', () => {
  const file = { path: 'a.go' };
  global.CSS = { escape: value => value };
  assert.deepEqual(dom.pierreLineSelectors(file, [{ start: 2, end: 3, old: true }], false, false, []), [
    ':host([data-hunkyard-path="a.go"]) code[data-deletions] [data-content] > [data-line="2"]',
    ':host([data-hunkyard-path="a.go"]) code[data-deletions] [data-content] > [data-line="3"]',
  ]);
  assert.match(dom.pierreLineSelectors(file, [{ start: 1, end: 1 }], false, true, [])[0], /code\[data-code\]/);
  assert.deepEqual(dom.pierreLineSelectors(file, [{ start: 1, end: 2, old: true }], false, true, []), []);
  delete global.CSS;
});

test('compatibility styles use public spacing and separator variables', () => {
  assert.match(dom.unsafeCSS, /--diffs-gap-block: 0px/);
  assert.match(dom.unsafeCSS, /--diffs-bg-separator-override/);
  assert.match(dom.unsafeCSS, /:host\(\[data-hunkyard-stub\]\)/);
});

test('documents and placeholders shrink the empty code row; loading stubs keep theirs', () => {
  // The host only needs querySelector; answer with what the selector asks for.
  const host = classes => ({
    querySelector(selector) {
      const wantsDoc = selector.includes('.pierre-document') && classes.includes('pierre-document');
      const wantsPlaceholder = selector.includes('.diff-deleted-placeholder:not(.pierre-loading)') &&
        classes.includes('diff-deleted-placeholder') && !classes.includes('pierre-loading');
      const wantsImageDiff = selector.includes('.image-diff') && classes.includes('image-diff');
      return wantsDoc || wantsPlaceholder || wantsImageDiff ? {} : null;
    },
  });
  assert.equal(dom.isFileLevelOnly(host(['pierre-document'])), true);
  assert.equal(dom.isFileLevelOnly(host(['diff-deleted-placeholder'])), true);
  assert.equal(dom.isFileLevelOnly(host(['diff-deleted-placeholder', 'pierre-loading'])), false);
  assert.equal(dom.isFileLevelOnly(host(['image-diff'])), true);
  assert.equal(dom.isFileLevelOnly(host([])), false);
  // The rule that keeps Pierre from counting a full empty row under the
  // content while leaving the row measurable, so Pierre measures the content.
  const emptyRow = dom.unsafeCSS.match(/:host\(\[data-hunkyard-document\]\) \[data-content\] > \[data-line\] \{([^}]*)\}/);
  assert.ok(emptyRow, 'rule for the empty row');
  assert.match(emptyRow[1], /height: 1px;/);
  assert.match(emptyRow[1], /visibility: hidden;/);
  assert.doesNotMatch(emptyRow[1], /display: none/);
});

test('cached rendering retains quotes when the returned host attaches in the same task', async t => {
  const globals = ['CSSStyleSheet', 'CSS', 'Highlight', 'Range', 'document', 'NodeFilter'];
  const original = globals.map(key => Object.getOwnPropertyDescriptor(global, key));
  t.after(() => globals.forEach((key, index) => {
    if (original[index]) Object.defineProperty(global, key, original[index]);
    else delete global[key];
  }));
  global.CSSStyleSheet = class { replaceSync() {} };
  global.CSS = { highlights: new Map() };
  global.Highlight = class extends Set { constructor(...ranges) { super(ranges); } };
  global.Range = class {
    setStart(node, offset) { this.startContainer = node; this.startOffset = offset; }
    setEnd(node, offset) { this.endContainer = node; this.endOffset = offset; }
    toString() { return this.startContainer.textContent.slice(this.startOffset, this.endOffset); }
  };
  global.NodeFilter = { SHOW_TEXT: 4 };
  global.document = { createTreeWalker(line) {
    let visited = false;
    return { nextNode() { if (visited) return null; visited = true; return line.text; } };
  } };
  const line = { text: { textContent: 'const selectedWord = true;' } };
  const host = {
    dataset: {}, isConnected: false, querySelector: () => null,
    shadowRoot: { adoptedStyleSheets: [], querySelector: () => line, querySelectorAll: () => [] },
  };
  const quoted = [{ start: 1, end: 1, quote: 'selectedWord', offset: 6 }];
  const decorations = dom.createDecorations();

  // A cached FileDiff invokes onPostRender before its caller appends the
  // host. Connection happens later in the same JS task.
  decorations.mount(host, 'example.js', quoted);
  host.isConnected = true;
  await Promise.resolve();
  assert.deepEqual([...(CSS.highlights.get('hunkyard-quote') || [])].map(range => range.toString()), ['selectedWord']);

  // Unmounting the host releases its registered quote.
  decorations.unmount(host);
  host.isConnected = false;
  await Promise.resolve();
  assert.equal(CSS.highlights.has('hunkyard-quote'), false);

  // A render abandoned before attachment must never leave a stale range.
  decorations.mount(host, 'example.js', quoted);
  decorations.unmount(host);
  await Promise.resolve();
  assert.equal(CSS.highlights.has('hunkyard-quote'), false);

  // If a host detaches without an explicit unmount, mounting another host
  // prunes the detached host's quote.
  host.isConnected = true;
  decorations.mount(host, 'example.js', quoted);
  await Promise.resolve();
  assert.equal(CSS.highlights.has('hunkyard-quote'), true);
  host.isConnected = false;
  const replacement = { ...host, dataset: {}, isConnected: true };
  decorations.mount(replacement, 'unquoted.js', []);
  await Promise.resolve();
  assert.equal(CSS.highlights.has('hunkyard-quote'), false);
});

test('hidden-context expanders take focus and expand on Enter or Space', () => {
  let clicks = 0;
  const attrs = {};
  const listeners = {};
  const button = {
    hasAttribute: name => name === 'data-expand-up',
    setAttribute: (name, value) => { attrs[name] = value; },
    addEventListener: (name, fn) => { listeners[name] = fn; },
    click: () => { clicks++; },
  };
  dom.labelPierreControls({ querySelectorAll: selector => selector.startsWith('[data-expand-button]') ? [button] : [] });
  assert.equal(attrs.tabindex, '0');
  assert.equal(attrs['aria-label'], 'Expand up');
  const press = key => listeners.keydown({ key, preventDefault() {}, stopPropagation() {} });
  press('Enter');
  press(' ');
  press('a');
  assert.equal(clicks, 2);
});
