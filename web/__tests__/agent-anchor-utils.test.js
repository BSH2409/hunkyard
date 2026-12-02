'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const u = require('../agent-anchor-utils.js');

test('implicitRole maps common tags', () => {
  assert.equal(u.implicitRole('BUTTON'), 'button');
  assert.equal(u.implicitRole('A'), 'link');
  assert.equal(u.implicitRole('NAV'), 'navigation');
  assert.equal(u.implicitRole('MAIN'), 'main');
  assert.equal(u.implicitRole('HEADER'), 'banner');
  assert.equal(u.implicitRole('FOOTER'), 'contentinfo');
  assert.equal(u.implicitRole('H1'), 'heading');
  assert.equal(u.implicitRole('UL'), 'list');
  assert.equal(u.implicitRole('LI'), 'listitem');
  assert.equal(u.implicitRole('IMG'), 'img');
});

test('implicitRole returns empty string for unknown tags', () => {
  assert.equal(u.implicitRole('DIV'), '');
  assert.equal(u.implicitRole('SPAN'), '');
});

test('implicitRole is case-insensitive', () => {
  assert.equal(u.implicitRole('button'), 'button');
});

// Minimal node-side stub: a "node" is { tagName, id, parent, children, attrs, text }.
function n(tagName, opts = {}) {
  const node = {
    tagName: tagName.toUpperCase(),
    id: opts.id || '',
    parentNode: null,
    children: [],
    attrs: opts.attrs || {},
    textContent: opts.text || '',
    ariaLabel: opts.ariaLabel || '',
    className: opts.className || '',
    outerHTML: opts.outerHTML || '',
    isContentEditable: !!opts.isContentEditable,
    getAttribute(name) { return this.attrs[name] || null; },
  };
  for (const c of opts.children || []) {
    c.parentNode = node;
    node.children.push(c);
  }
  return node;
}

test('componentKeyFor reads the nearest source hook', () => {
  const inner = n('button', { attrs: { 'data-hunkyard-component': 'Icon.Button' } });
  const plain = n('span');
  const section = n('section', { attrs: { 'data-hunkyard-component': 'Checkout' }, children: [inner, plain] });
  assert.equal(u.componentKeyFor(inner), 'Icon.Button');
  assert.equal(u.componentKeyFor(plain), 'Checkout');
  assert.equal(u.componentKeyFor(section), 'Checkout');
  assert.equal(u.componentKeyFor(n('div', { attrs: { 'data-hunkyard-component': '../outside' } })), '');
});

test('findAnchorRoot returns nearest id ancestor', () => {
  const h1 = n('h1');
  const sec = n('section', { children: [h1] });
  const main = n('main', { id: 'main', children: [sec] });
  const body = n('body', { children: [main] });
  body.parentNode = null;
  assert.equal(u.findAnchorRoot(h1), main);
});

test('findAnchorRoot falls back to BODY when no ancestor has id', () => {
  const h1 = n('h1');
  const body = n('body', { children: [h1] });
  assert.equal(u.findAnchorRoot(h1), body);
});

test('findAnchorRoot returns the element itself if it has an id', () => {
  const el = n('div', { id: 'top' });
  assert.equal(u.findAnchorRoot(el), el);
});

test('cssSelectorFor builds :nth-of-type path from anchor root', () => {
  const h1 = n('h1');
  const h2a = n('h2');
  const h2b = n('h2');
  const sec = n('section', { children: [h1, h2a, h2b] });
  const main = n('main', { id: 'main', children: [sec] });
  const root = u.findAnchorRoot(h2b);
  assert.equal(root, main);
  assert.equal(
    u.cssSelectorFor(h2b, root),
    '#main > section:nth-of-type(1) > h2:nth-of-type(2)',
  );
});

test('cssSelectorFor uses body fallback when no id', () => {
  const span = n('span');
  const div = n('div', { children: [span] });
  const body = n('body', { children: [div] });
  const root = u.findAnchorRoot(span);
  assert.equal(root, body);
  assert.equal(u.cssSelectorFor(span, root), 'body > div:nth-of-type(1) > span:nth-of-type(1)');
});

test('tagChainFor returns uppercase tag names from root to element', () => {
  const h1 = n('h1');
  const sec = n('section', { children: [h1] });
  const main = n('main', { id: 'main', children: [sec] });
  assert.deepEqual(u.tagChainFor(h1, main), ['MAIN', 'SECTION', 'H1']);
});

test('accessibleNameFor prefers ariaLabel', () => {
  const el = n('button', { ariaLabel: 'Save changes', text: 'Save' });
  assert.equal(u.accessibleNameFor(el), 'Save changes');
});

test('accessibleNameFor falls back to trimmed textContent capped at 80', () => {
  const el = n('button', { text: '  Long button label  ' });
  assert.equal(u.accessibleNameFor(el), 'Long button label');
});

test('accessibleNameFor truncates to 80 chars', () => {
  const el = n('p', { text: 'x'.repeat(200) });
  assert.equal(u.accessibleNameFor(el).length, 80);
});

test('accessibleNameFor handles empty input', () => {
  const el = n('div');
  assert.equal(u.accessibleNameFor(el), '');
});

test('roleFor uses explicit role attribute first', () => {
  const el = n('div', { attrs: { role: 'tablist' } });
  assert.equal(u.roleFor(el), 'tablist');
});

test('roleFor falls back to implicit role', () => {
  const el = n('button');
  assert.equal(u.roleFor(el), 'button');
});

test('roleFor returns empty for unknown div', () => {
  const el = n('div');
  assert.equal(u.roleFor(el), '');
});

test('landmarkFor finds nearest landmark ancestor', () => {
  const span = n('span');
  const main = n('main', { ariaLabel: 'Dashboard', children: [span] });
  assert.equal(u.landmarkFor(span), 'Dashboard');
});

test('landmarkFor falls back to tagName.toLowerCase() when no aria-label', () => {
  const span = n('span');
  const nav = n('nav', { children: [span] });
  assert.equal(u.landmarkFor(span), 'nav');
});

test('landmarkFor returns empty when no landmark ancestor', () => {
  const span = n('span');
  const div = n('div', { children: [span] });
  assert.equal(u.landmarkFor(span), '');
});

test('truncateOuterHTML caps at given length', () => {
  assert.equal(u.truncateOuterHTML('<p>hi</p>', 2048).length, 9);
  assert.equal(u.truncateOuterHTML('x'.repeat(3000), 2048).length, 2048);
});

test('walkAncestors returns array from element to anchor root inclusive', () => {
  const span = n('span');
  const div = n('div', { children: [span] });
  const sec = n('section', { children: [div] });
  const main = n('main', { id: 'main', children: [sec] });
  const root = u.findAnchorRoot(span);
  const chain = u.walkAncestors(span, root);
  assert.equal(chain.length, 4);
  assert.equal(chain[0], span);
  assert.equal(chain[3], main);
});

// ---- Phase D resolver tests ----

test('verifyTagChain returns true when each ancestor tagName matches chain', () => {
  const body = { tagName: 'BODY', parentElement: null };
  const main = { tagName: 'MAIN', parentElement: body };
  const section = { tagName: 'SECTION', parentElement: main };
  const h2 = { tagName: 'H2', parentElement: section };
  assert.equal(u.verifyTagChain(h2, ['MAIN', 'SECTION', 'H2']), true);
});

test('verifyTagChain returns false on mismatch', () => {
  const body = { tagName: 'BODY', parentElement: null };
  const main = { tagName: 'MAIN', parentElement: body };
  const article = { tagName: 'ARTICLE', parentElement: main };
  const h2 = { tagName: 'H2', parentElement: article };
  assert.equal(u.verifyTagChain(h2, ['MAIN', 'SECTION', 'H2']), false);
});

test('verifyTagChain returns false when chain longer than ancestry', () => {
  const body = { tagName: 'BODY', parentElement: null };
  const h2 = { tagName: 'H2', parentElement: body };
  assert.equal(u.verifyTagChain(h2, ['MAIN', 'SECTION', 'H2']), false);
});

test('findLandmarkElement returns first matching landmark element by tag', () => {
  const main = { tagName: 'MAIN', getAttribute: () => null };
  const fakeDoc = { querySelectorAll: () => [main] };
  assert.equal(u.findLandmarkElement(fakeDoc, 'main'), main);
});

test('findLandmarkElement matches aria-label landmark', () => {
  const labelled = { tagName: 'SECTION', getAttribute: (k) => (k === 'aria-label' ? 'Sidebar' : null) };
  const fakeDoc = { querySelectorAll: () => [labelled] };
  assert.equal(u.findLandmarkElement(fakeDoc, 'Sidebar'), labelled);
});

test('findLandmarkElement returns null when no match', () => {
  const fakeDoc = { querySelectorAll: () => [] };
  assert.equal(u.findLandmarkElement(fakeDoc, 'main'), null);
});

test('findByRoleAndName returns single match', () => {
  const h2 = { tagName: 'H2', textContent: 'Overview', getAttribute: () => null };
  const landmark = { querySelectorAll: () => [h2] };
  const out = u.findByRoleAndName(landmark, 'heading', 'Overview');
  assert.equal(out.element, h2);
  assert.equal(out.matchCount, 1);
});

test('findByRoleAndName returns first when multiple', () => {
  const a = { tagName: 'BUTTON', textContent: 'Save', getAttribute: () => null };
  const b = { tagName: 'BUTTON', textContent: 'Save', getAttribute: () => null };
  const landmark = { querySelectorAll: () => [a, b] };
  const out = u.findByRoleAndName(landmark, 'button', 'Save');
  assert.equal(out.element, a);
  assert.equal(out.matchCount, 2);
});

test('findByRoleAndName returns null when no match', () => {
  const landmark = { querySelectorAll: () => [] };
  const out = u.findByRoleAndName(landmark, 'button', 'Missing');
  assert.equal(out.element, null);
  assert.equal(out.matchCount, 0);
});

test('findByRoleAndName pre-filters by leaf tag from tag_chain', () => {
  const queries = [];
  const h2 = { tagName: 'H2', textContent: 'Overview', getAttribute: () => null };
  const landmark = {
    querySelectorAll: (sel) => { queries.push(sel); return sel === 'h2' ? [h2] : []; },
  };
  const out = u.findByRoleAndName(landmark, 'heading', 'Overview', ['MAIN', 'SECTION', 'H2']);
  assert.deepEqual(queries, ['h2']);
  assert.equal(out.element, h2);
});

test('findByRoleAndName falls back to * when tag_chain absent', () => {
  const queries = [];
  const landmark = { querySelectorAll: (sel) => { queries.push(sel); return []; } };
  u.findByRoleAndName(landmark, 'button', 'Save', null);
  assert.deepEqual(queries, ['*']);
});

test('resolvePin: selector hits + tag_chain matches → resolved', () => {
  const body = { tagName: 'BODY', parentElement: null };
  const main = { tagName: 'MAIN', parentElement: body };
  const h2 = { tagName: 'H2', parentElement: main };
  const doc = { querySelector: () => h2 };
  const anchor = { css_selector: '#x', tag_chain: ['MAIN', 'H2'] };
  const r = u.resolvePin(anchor, doc);
  assert.equal(r.status, 'resolved');
  assert.equal(r.element, h2);
});

test('a reordered positional target recovers only a unique semantic match', () => {
  const first = n('button', { text: 'Save Beta' });
  const second = n('button', { text: 'Save Alpha' });
  const main = n('main', { children: [first, second] });
  main.querySelectorAll = () => main.children;
  const doc = { querySelector: () => first, querySelectorAll: () => [main] };
  const anchor = {
    css_selector: '#main > button:nth-of-type(1)',
    tag_chain: ['MAIN', 'BUTTON'],
    role: 'button',
    accessible_name: 'Save Alpha',
    landmark: 'main',
  };
  assert.equal(u.resolvePin(anchor, doc).element, second);
  assert.equal(u.resolvePin(anchor, doc).status, 'drifted-recoverable');

  main.children.push(n('button', { text: 'Save Alpha' }));
  assert.deepEqual(u.resolvePin(anchor, doc), { status: 'drifted', element: null });

  const otherMain = n('main');
  otherMain.querySelectorAll = () => [second];
  main.children.pop();
  doc.querySelectorAll = () => [main, otherMain];
  assert.deepEqual(u.resolvePin(anchor, doc), { status: 'drifted', element: null });

  assert.equal(u.resolvePin({ ...anchor, css_selector: '#save' }, doc).element, first);
});

test('resolvePin: selector hits + tag_chain mismatch → fallback', () => {
  const body = { tagName: 'BODY', parentElement: null };
  const article = { tagName: 'ARTICLE', parentElement: body };
  const h2 = { tagName: 'H2', parentElement: article };
  const candidate = { tagName: 'H2', textContent: 'Overview', getAttribute: () => null };
  const main = { tagName: 'MAIN', getAttribute: () => null, querySelectorAll: () => [candidate] };
  const doc = {
    querySelector: () => h2,
    querySelectorAll: () => [main],
  };
  const anchor = {
    css_selector: '#x',
    tag_chain: ['MAIN', 'H2'],
    role: 'heading',
    accessible_name: 'Overview',
    landmark: 'main',
  };
  const r = u.resolvePin(anchor, doc);
  assert.equal(r.status, 'drifted-recoverable');
  assert.equal(r.element, candidate);
  assert.equal(r.recovered_via, 'role+name+landmark');
});

test('resolvePin: selector misses + fallback unique → drifted-recoverable', () => {
  const candidate = { tagName: 'H2', textContent: 'Overview', getAttribute: () => null };
  const main = { tagName: 'MAIN', getAttribute: () => null, querySelectorAll: () => [candidate] };
  const doc = {
    querySelector: () => null,
    querySelectorAll: () => [main],
  };
  const anchor = { css_selector: '#x', tag_chain: ['MAIN', 'H2'], role: 'heading', accessible_name: 'Overview', landmark: 'main' };
  const r = u.resolvePin(anchor, doc);
  assert.equal(r.status, 'drifted-recoverable');
});

test('resolvePin: no selector, no fallback match → drifted', () => {
  const main = { tagName: 'MAIN', getAttribute: () => null, querySelectorAll: () => [] };
  const doc = { querySelector: () => null, querySelectorAll: () => [main] };
  const anchor = { css_selector: '#x', tag_chain: ['MAIN', 'H2'], role: 'heading', accessible_name: 'Overview', landmark: 'main' };
  const r = u.resolvePin(anchor, doc);
  assert.equal(r.status, 'drifted');
  assert.equal(r.element, null);
});

test('resolvePin: no fallback fields → drifted on selector miss', () => {
  const doc = { querySelector: () => null, querySelectorAll: () => [] };
  const anchor = { css_selector: '#x', tag_chain: ['H2'] };
  const r = u.resolvePin(anchor, doc);
  assert.equal(r.status, 'drifted');
});

// ---------- fingerprint + comparePin ----------
function fpEl({ text = 'Pay now', html = '<button class="pay">Pay now</button>', around = 'Total $10. Pay now Terms apply.', w = 120, h = 40 } = {}) {
  return {
    textContent: text,
    outerHTML: html,
    parentNode: { textContent: around },
    getBoundingClientRect: () => ({ width: w, height: h }),
  };
}
const win1280 = { innerWidth: 1280 };

test('elementFingerprint captures normalised text, context, size and an html hash', () => {
  const fp = u.elementFingerprint(fpEl({ text: '  Pay\n  now ' }), win1280);
  assert.equal(fp.text, 'Pay now');
  assert.equal(fp.prefix, 'Total $10.');
  assert.equal(fp.suffix, 'Terms apply.');
  assert.equal(fp.width, 120);
  assert.equal(fp.height, 40);
  assert.equal(fp.viewport_width, 1280);
  assert.match(fp.html_hash, /^[0-9a-f]{8}$/);
});

test('elementFingerprint caps text at 500 chars and context at 32', () => {
  const long = 'x'.repeat(900);
  const fp = u.elementFingerprint(fpEl({ text: long, around: 'a'.repeat(100) + long + 'b'.repeat(100) }), win1280);
  assert.equal(fp.text.length, 500);
  assert.equal(fp.prefix, 'a'.repeat(32));
  assert.equal(fp.suffix, 'b'.repeat(32));
});

function anchorFor(el, win) {
  return { css_selector: '#pay', tag_chain: ['BUTTON'], fingerprint: u.elementFingerprint(el, win) };
}

test('comparePin: identical element is current', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: fpEl() }, win1280), 'current');
});

test('comparePin: changed text is outdated', () => {
  const anchor = anchorFor(fpEl(), win1280);
  const el = fpEl({ text: 'Pay later', html: '<button class="pay">Pay later</button>', around: 'Total $10. Pay later Terms apply.' });
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: el }, win1280), 'outdated');
});

test('comparePin: changed surrounding text is outdated', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: fpEl({ around: 'Total $99. Pay now Terms apply.' }) }, win1280), 'outdated');
});

test('comparePin: element found only by role and name is outdated', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'drifted-recoverable', element: fpEl() }, win1280), 'outdated');
});

test('comparePin: missing element is outdated', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'drifted', element: null }, win1280), 'outdated');
});

test('comparePin: size differs at another viewport width is current', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: fpEl({ w: 300, h: 60 }) }, { innerWidth: 390 }), 'current');
});

test('comparePin: size differs at the same viewport width is outdated', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: fpEl({ w: 300 }) }, win1280), 'outdated');
});

test('comparePin: changed HTML attribute is outdated', () => {
  const anchor = anchorFor(fpEl(), win1280);
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: fpEl({ html: '<button class="pay" disabled>Pay now</button>' }) }, win1280), 'outdated');
});

test('comparePin: an anchor without a fingerprint is current when its selector resolves', () => {
  assert.equal(u.comparePin({ css_selector: '#pay', tag_chain: ['BUTTON'] }, { status: 'resolved', element: fpEl() }, win1280), 'current');
});

test('comparePin ignores the classes Hunkyard itself adds and an emptied class attribute', () => {
  const anchor = anchorFor(fpEl({ html: '<button id="pay">Pay now</button>' }), win1280);
  const highlighted = fpEl({ html: '<button id="pay" class="hunkyard-live-pending-highlight">Pay now</button>' });
  const cleared = fpEl({ html: '<button id="pay" class="">Pay now</button>' });
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: highlighted }, win1280), 'current');
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: cleared }, win1280), 'current');
  const appClass = fpEl({ html: '<button id="pay" class="busy">Pay now</button>' });
  assert.equal(u.comparePin(anchor, { status: 'resolved', element: appClass }, win1280), 'outdated', 'an app class still counts');
});

test('accessibleNameFor separates table cells and lines instead of gluing their text together', () => {
  const table = { getAttribute: () => null, innerText: 'Site Name\tAlerts\tUpdates\tActions\nNo Screenshot\twpsandbox-61035082', textContent: 'Site NameAlertsUpdatesActionsNo Screenshotwpsandbox-61035082' };
  assert.equal(u.accessibleNameFor(table), 'Site Name Alerts Updates Actions No Screenshot wpsandbox-61035082');
  const plain = { getAttribute: () => null, textContent: '  Save\n   changes ' };
  assert.equal(u.accessibleNameFor(plain), 'Save changes', 'without innerText, whitespace still collapses');
});

test('resolvePin does not guess when several elements share the role and name', () => {
  const a = { tagName: 'BUTTON', textContent: 'Update', getAttribute: () => null };
  const b = { tagName: 'BUTTON', textContent: 'Update', getAttribute: () => null };
  const main = { tagName: 'MAIN', getAttribute: () => null, querySelectorAll: () => [a, b] };
  const doc = { querySelector: () => null, querySelectorAll: () => [main] };
  const anchor = { css_selector: '#gone', tag_chain: ['BUTTON'], role: 'button', accessible_name: 'Update', landmark: 'main' };
  assert.equal(u.resolvePin(anchor, doc).status, 'drifted');
  const single = { querySelector: () => null, querySelectorAll: () => [{ tagName: 'MAIN', getAttribute: () => null, querySelectorAll: () => [a] }] };
  assert.equal(u.resolvePin(anchor, single).status, 'drifted-recoverable', 'a unique match is still recovered');
});

test('cssSelectorFor escapes ids that are not plain CSS identifiers', () => {
  for (const [id, head] of [['a.b', '#a\\.b'], [':r5:', '#\\:r5\\:'], ['1x', '#\\31 x']]) {
    const span = n('span');
    const main = n('main', { id, children: [span] });
    assert.equal(u.cssSelectorFor(span, main), head + ' > span:nth-of-type(1)');
  }
});

test('verifyTagChain matches SVG elements, whose tagName is lower case', () => {
  const path = n('path');
  const svg = n('svg', { children: [path] });
  path.tagName = 'path';
  svg.tagName = 'svg';
  assert.equal(u.verifyTagChain(path, ['SVG', 'PATH']), true);
});
