'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const pierreAdapter = require('../hunkyard-pierre-adapter.js');

const appJs = fs.readFileSync(path.join(__dirname, '..', 'app.js'), 'utf8');

function sourceBetween(startText, endText) {
  const start = appJs.indexOf(startText);
  const end = appJs.indexOf(endText, start);
  assert.ok(start !== -1 && end !== -1, `${startText} … ${endText} must exist`);
  return appJs.slice(start, end);
}

// Shift+V on anchor, move to focus, then c: what app.js highlights and what
// form it opens.
function select(anchor, focus) {
  const shown = [];
  const forms = [];
  new Function('window', 'document', 'pierreView', 'openForm', 'e', `
    let pierreVisualAnchor = ${JSON.stringify(anchor)}, pierreFocus = ${JSON.stringify(focus)};
    let keyboardFocusTarget, pierreSelectionShown;
    const updateTreeActive = () => {}, tryOpenFormFromSelection = () => false;
    ${sourceBetween('function markPierreDocFocus(', 'function moveReviewFocus(')}
    showPierreFocus();
    (() => { ${sourceBetween("case 'comment': {", 'if (!focusedElement) return;').slice("case 'comment': {".length)} })();
  `)(
    { hunkyard: { pierreAdapter } },
    { body: { classList: { remove() {} } }, querySelectorAll: () => [] },
    {
      viewer: { setSelectedLines: ({ range }) => shown.push(range) },
      setSelectedLine(file, line, side) {
        const s = side === 'old' ? 'deletions' : 'additions';
        shown.push({ start: line, end: line, side: s, endSide: s });
      },
      scrollToLine() {},
    },
    (form) => forms.push(form),
    { preventDefault() {} },
  );
  assert.equal(shown.length, 1);
  assert.equal(forms.length, 1);
  const [{ startLine, endLine, side }] = forms;
  assert.deepEqual(shown[0], {
    start: startLine, end: endLine,
    side: side === 'old' ? 'deletions' : 'additions', endSide: side === 'old' ? 'deletions' : 'additions',
  }, 'the highlight shows the lines the form is about');
  return { startLine, endLine, side };
}

const old = (line) => ({ path: 'x.go', line, side: 'old' });
const current = (line) => ({ path: 'x.go', line, side: '' });

test('a keyboard selection on one side covers its lines in either direction', () => {
  assert.deepEqual(select(old(101), old(103)), { startLine: 101, endLine: 103, side: 'old' });
  assert.deepEqual(select(current(12), current(10)), { startLine: 10, endLine: 12, side: undefined });
  assert.deepEqual(select(null, old(101)), { startLine: 101, endLine: 101, side: 'old' });
});

test('a keyboard selection that changes sides keeps the line it ends on, as with the mouse', () => {
  assert.deepEqual(select(old(101), current(11)), { startLine: 11, endLine: 11, side: undefined });
  assert.deepEqual(select(current(10), old(101)), { startLine: 101, endLine: 101, side: 'old' });
});

test('a selection started in another file does not reach the focused line', () => {
  assert.deepEqual(select({ path: 'other.go', line: 3, side: '' }, current(11)), { startLine: 11, endLine: 11, side: undefined });
});
