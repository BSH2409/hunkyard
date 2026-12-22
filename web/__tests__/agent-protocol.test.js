'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { MESSAGE_TYPES, A2C, C2A, validateMessage } = require('../agent-protocol.js');

test('A2C and C2A constants are disjoint', () => {
  const a2c = new Set(Object.values(A2C));
  for (const v of Object.values(C2A)) assert.ok(!a2c.has(v), `dup ${v}`);
});

test('agent-ready validates with no payload', () => {
  assert.deepEqual(validateMessage({ type: 'agent-ready' }), { ok: true });
});

test('step recording accepts only bounded controls and safe action and target labels', () => {
  const recording = { type: 'set-step-recording', recording_id: 3, until: 30_000 };
  const step = { type: 'recorded-step', recording_id: 3, action: 'Escape', target: 'password field' };
  assert.equal(validateMessage(recording).ok, true);
  assert.equal(validateMessage({ ...recording, until: 'now' }).ok, false);
  assert.equal(validateMessage(step).ok, true);
  assert.equal(validateMessage({ ...step, action: 'Typed letter' }).ok, false);
  assert.equal(validateMessage({ ...step, target: '#private-field' }).ok, false);
  assert.equal(validateMessage({ ...step, recording_id: 0 }).ok, false);
  assert.equal(validateMessage({ ...step, label: 'Password' }).ok, false);
  const link = { ...step, action: 'Click', target: 'link' };
  assert.equal(validateMessage({ ...link, label: 'Données & paramètres' }).ok, true);
  assert.equal(validateMessage({ ...link, label: 'https://example.com/?token=secret' }).ok, false);
  assert.equal(validateMessage({ ...link, label: 'x'.repeat(61) }).ok, false);
});

test('agent-error requires kind and message', () => {
  assert.equal(validateMessage({ type: 'agent-error' }).ok, false);
  assert.equal(
    validateMessage({ type: 'agent-error', kind: 'shadow-dom', message: 'no' }).ok,
    true,
  );
});

test('selection requires DOMAnchor with all required fields', () => {
  const good = {
    type: 'selection',
    dom_anchor: {
      pathname: '/x',
      css_selector: 'body > h1',
      tag_chain: ['BODY', 'H1'],
      outer_html: '<h1></h1>',
      screenshot: '',
      viewport_width: 1280,
      viewport_height: 800,
    },
  };
  assert.equal(validateMessage(good).ok, true);
  assert.equal(validateMessage({ ...good, dom_anchor: { ...good.dom_anchor, component_key: 'Panel.Button' } }).ok, true);
  assert.equal(validateMessage({ ...good, dom_anchor: { ...good.dom_anchor, component_key: 42 } }).ok, false);
  assert.equal(validateMessage({ ...good, parent_of: 'sel_1', can_select_parent: false }).ok, true);
  assert.equal(validateMessage({ ...good, parent_of: 1 }).ok, false);
  assert.equal(validateMessage({ ...good, can_select_parent: 'yes' }).ok, false);
  const missing = JSON.parse(JSON.stringify(good));
  delete missing.dom_anchor.tag_chain;
  assert.equal(validateMessage(missing).ok, false);
});

test('set-mode rejects unknown values', () => {
  assert.equal(validateMessage({ type: 'set-mode', value: 'pin' }).ok, true);
  assert.equal(validateMessage({ type: 'set-mode', value: 'flying' }).ok, false);
});

test('set-pins accepts optional marker visibility as a boolean', () => {
  const message = { type: 'set-pins', pins: [] };
  assert.equal(validateMessage(message).ok, true);
  assert.equal(validateMessage({ ...message, markers_hidden: true }).ok, true);
  assert.equal(validateMessage({ ...message, markers_hidden: false }).ok, true);
  assert.equal(validateMessage({ ...message, markers_hidden: 'false' }).ok, false);
});

test('route-change accepts only query and fragment suffixes', () => {
  const route = { type: 'route-change', pathname: '/' };
  assert.equal(validateMessage({ ...route, search: '?tab=a', hash: '#details' }).ok, true);
  assert.equal(validateMessage({ ...route, search: '/elsewhere' }).ok, false);
  assert.equal(validateMessage({ ...route, hash: false }).ok, false);
});

test('focus-state requires boolean in_input', () => {
  assert.equal(validateMessage({ type: 'focus-state', in_input: true }).ok, true);
  assert.equal(validateMessage({ type: 'focus-state', in_input: 'yes' }).ok, false);
});

test('shortcut-key requires safe keyboard event details', () => {
  const shortcut = { type: 'shortcut-key', key: 'x', code: 'KeyX', ctrlKey: false, altKey: false, shiftKey: false, metaKey: false };
  assert.deepEqual(validateMessage(shortcut), { ok: true });
  assert.equal(validateMessage({ type: 'shortcut-key', key: 'x' }).ok, false);
});

test('request-ancestor-menu requires options array and pointer', () => {
  assert.equal(
    validateMessage({
      type: 'request-ancestor-menu',
      options: [{ level: 0, label: 'span' }],
      pointer: { x: 10, y: 20 },
    }).ok,
    true,
  );
  assert.equal(validateMessage({ type: 'request-ancestor-menu', options: [] }).ok, false);
});

test('commit-ancestor-selection requires non-negative integer level', () => {
  assert.equal(validateMessage({ type: 'commit-ancestor-selection', level: 0 }).ok, true);
  assert.equal(validateMessage({ type: 'commit-ancestor-selection', level: -1 }).ok, false);
  assert.equal(validateMessage({ type: 'commit-ancestor-selection', level: 1.5 }).ok, false);
});

test('unknown type rejected', () => {
  assert.equal(validateMessage({ type: 'nope' }).ok, false);
});

test('MESSAGE_TYPES is frozen', () => {
  assert.throws(() => { MESSAGE_TYPES.AGENT_READY = 'x'; });
});

test('pin-resolution-result validates with status and optional rect', () => {
  assert.deepEqual(
    validateMessage({ type: 'pin-resolution-result', pin_id: 'p1', status: 'resolved', rect: { x: 0, y: 0, w: 10, h: 10 } }),
    { ok: true }
  );
  assert.deepEqual(
    validateMessage({ type: 'pin-resolution-result', pin_id: 'p1', status: 'drifted' }),
    { ok: true }
  );
  assert.deepEqual(
    validateMessage({ type: 'pin-resolution-result', pin_id: 'p1', status: 'drifted-recoverable', recovered_via: 'role+name+landmark', rect: { x: 1, y: 2, w: 3, h: 4 } }),
    { ok: true }
  );
});

test('pin-resolution-result rejects unknown status', () => {
  const r = validateMessage({ type: 'pin-resolution-result', pin_id: 'p1', status: 'lost' });
  assert.equal(r.ok, false);
  assert.equal(r.reason, 'pin-resolution-result.status');
});

test('pin-resolution-result rejects bad rect', () => {
  const r = validateMessage({ type: 'pin-resolution-result', pin_id: 'p1', status: 'resolved', rect: { x: 0, y: 0, w: 'wide', h: 10 } });
  assert.equal(r.ok, false);
  assert.equal(r.reason, 'pin-resolution-result.rect');
});

test('viewport-applied validates with width/height', () => {
  assert.deepEqual(validateMessage({ type: 'viewport-applied', width: 1280, height: 800 }), { ok: true });
  assert.equal(validateMessage({ type: 'viewport-applied', width: 'wide', height: 800 }).ok, false);
});

test('request-resolution validates with no payload', () => {
  assert.deepEqual(validateMessage({ type: 'request-resolution' }), { ok: true });
});

test('enter-reanchor-mode validates with pin_id', () => {
  assert.deepEqual(validateMessage({ type: 'enter-reanchor-mode', pin_id: 'p3' }), { ok: true });
  assert.equal(validateMessage({ type: 'enter-reanchor-mode' }).ok, false);
});

test('selection accepts optional reanchor_for', () => {
  const sel = {
    type: 'selection',
    dom_anchor: {
      pathname: '/x', css_selector: 'h1', tag_chain: ['H1'],
      outer_html: '<h1/>', screenshot: '',
      viewport_width: 1280, viewport_height: 800,
    },
    pointer: { x: 1, y: 2 },
    reanchor_for: 'p9',
  };
  assert.deepEqual(validateMessage(sel), { ok: true });

  sel.reanchor_for = 7;
  assert.equal(validateMessage(sel).ok, false);
});

test('set-viewport requires positive integer width and height', () => {
  assert.equal(validateMessage({ type: 'set-viewport', width: 1280, height: 800 }).ok, true);
  assert.equal(validateMessage({ type: 'set-viewport', width: 0, height: 800 }).ok, false);
  assert.equal(validateMessage({ type: 'set-viewport', width: 1280 }).ok, false);
  assert.equal(validateMessage({ type: 'set-viewport', width: '1280', height: 800 }).ok, false);
});

test('flash-marker requires pin_id string', () => {
  assert.equal(C2A.FLASH_MARKER, 'flash-marker');
  assert.deepEqual(validateMessage({ type: 'flash-marker', pin_id: 'p1' }), { ok: true });
  assert.equal(validateMessage({ type: 'flash-marker' }).ok, false);
  assert.equal(validateMessage({ type: 'flash-marker', pin_id: 9 }).ok, false);
});

test('cancel-reanchor requires no payload', () => {
  assert.equal(C2A.CANCEL_REANCHOR, 'cancel-reanchor');
  assert.deepEqual(validateMessage({ type: 'cancel-reanchor' }), { ok: true });
});

test('hovered-ancestor-level requires numeric level', () => {
  assert.equal(A2C.HOVERED_ANCESTOR_LEVEL, 'hovered-ancestor-level');
  assert.deepEqual(validateMessage({ type: 'hovered-ancestor-level', level: 0 }), { ok: true });
  assert.equal(validateMessage({ type: 'hovered-ancestor-level', level: '0' }).ok, false);
});

test('set-marker-tabindex requires numeric value', () => {
  assert.equal(C2A.SET_MARKER_TABINDEX, 'set-marker-tabindex');
  assert.deepEqual(validateMessage({ type: 'set-marker-tabindex', value: 0 }), { ok: true });
  assert.deepEqual(validateMessage({ type: 'set-marker-tabindex', value: -1 }), { ok: true });
  assert.equal(validateMessage({ type: 'set-marker-tabindex', value: '0' }).ok, false);
});

test('keep-highlight requires non-empty selector', () => {
  assert.equal(C2A.KEEP_HIGHLIGHT, 'keep-highlight');
  assert.deepEqual(
    validateMessage({ type: 'keep-highlight', selector: '#foo' }),
    { ok: true },
  );
  assert.equal(validateMessage({ type: 'keep-highlight' }).ok, false);
  assert.equal(validateMessage({ type: 'keep-highlight', selector: '' }).ok, false);
  assert.equal(validateMessage({ type: 'keep-highlight', selector: 42 }).ok, false);
  // optional scroll flag: must be boolean when present
  assert.equal(validateMessage({ type: 'keep-highlight', selector: '#foo', scroll: true }).ok, true);
  assert.equal(validateMessage({ type: 'keep-highlight', selector: '#foo', scroll: false }).ok, true);
  assert.equal(validateMessage({ type: 'keep-highlight', selector: '#foo', scroll: 'yes' }).ok, false);
  const anchor = { pathname: '/', css_selector: '#foo', tag_chain: ['BUTTON'] };
  assert.equal(validateMessage({ type: 'keep-highlight', selector: '#foo', dom_anchor: anchor }).ok, true);
  assert.equal(validateMessage({ type: 'keep-highlight', selector: '#bar', dom_anchor: anchor }).ok, false);
});

test('clear-highlight validates without payload', () => {
  assert.equal(C2A.CLEAR_HIGHLIGHT, 'clear-highlight');
  assert.deepEqual(validateMessage({ type: 'clear-highlight' }), { ok: true });
  assert.equal(validateMessage({ type: 'clear-highlight', restore_selection: 'sel_1' }).ok, true);
  assert.equal(validateMessage({ type: 'clear-highlight', restore_selection: 1 }).ok, false);
});

test('select-parent requires the original selection ID', () => {
  assert.deepEqual(validateMessage({ type: 'select-parent', selection_id: 'sel_1' }), { ok: true });
  assert.equal(validateMessage({ type: 'select-parent', selection_id: '' }).ok, false);
});

test('activity from the app iframe is a valid agent message and reaches its handler', () => {
  assert.equal(A2C.ACTIVITY, 'activity');
  assert.deepEqual(validateMessage({ type: A2C.ACTIVITY }), { ok: true });
  const { makeMessageDispatcher } = require('../live-mode.dispatch.js');
  let seen = 0;
  makeMessageDispatcher({ onActivity: () => { seen++; } })({ type: 'activity' });
  assert.equal(seen, 1);
});

test('pin screenshots carry their selection id and either the image or a reason', () => {
  assert.equal(A2C.PIN_SCREENSHOT, 'pin-screenshot');
  const ok = { type: 'pin-screenshot', selection_id: 'sel_1', ok: true, bytes: new ArrayBuffer(8), width: 10, height: 10, scale: 1, band_offset_y: 0, marker_rect: { x: 1, y: 1, width: 2, height: 2 }, viewport: { width: 10, height: 10, scroll_x: 0, scroll_y: 0 } };
  assert.deepEqual(validateMessage(ok), { ok: true });
  assert.equal(validateMessage({ ...ok, selection_id: undefined }).ok, false);
  assert.equal(validateMessage({ ...ok, bytes: 'not bytes' }).ok, false);
  assert.deepEqual(validateMessage({ type: 'pin-screenshot', selection_id: 'sel_1', ok: false, reason: 'blank' }), { ok: true });
  assert.equal(validateMessage({ type: 'pin-screenshot', selection_id: 'sel_1', ok: false }).ok, false);
});

test('pin-resolution-result accepts only known pin statuses', () => {
  const base = { type: 'pin-resolution-result', pin_id: 'p1', status: 'resolved' };
  assert.equal(validateMessage({ ...base, pin_status: 'current' }).ok, true);
  assert.equal(validateMessage({ ...base, pin_status: 'outdated' }).ok, true);
  assert.equal(validateMessage({ ...base, pin_status: 'unchecked' }).ok, false);
  assert.equal(validateMessage({ ...base, pin_status: 7 }).ok, false);
});

test('request-ancestor-menu rejects options without an integer level and a string label', () => {
  const pointer = { x: 1, y: 2 };
  const msg = (options) => ({ type: 'request-ancestor-menu', options, pointer });
  assert.equal(validateMessage(msg([{ level: 0, label: 'div' }])).ok, true);
  assert.equal(validateMessage(msg([{ level: '0"><img src=x onerror=alert(1)>', label: 'div' }])).ok, false);
  assert.equal(validateMessage(msg([{ level: -1, label: 'div' }])).ok, false);
  assert.equal(validateMessage(msg([{ level: 0, label: { toString: () => 'x' } }])).ok, false);
  assert.equal(validateMessage(msg([null])).ok, false);
});

test('capture-pin requires a selection ID and a routed selector', () => {
  const request = {
    type: C2A.CAPTURE_PIN,
    selection_id: 'compare-1',
    dom_anchor: { pathname: '/settings', route_variant: '?tab=billing', css_selector: '#pay', tag_chain: ['BUTTON'] },
  };
  assert.deepEqual(validateMessage(request), { ok: true });
  assert.equal(validateMessage({ ...request, selection_id: '' }).ok, false);
  assert.equal(validateMessage({ ...request, dom_anchor: { css_selector: '#pay' } }).ok, false);
});

test('set-pins carries only a short text excerpt into the page', () => {
  const pins = (excerpt) => validateMessage({ type: 'set-pins', pins: [{ id: 'c1', excerpt }] });
  assert.equal(pins('Tighten the spacing').ok, true);
  assert.equal(pins('x'.repeat(161)).ok, false);
  assert.equal(pins({ html: '<img>' }).ok, false);
});
