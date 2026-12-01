'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const dl = require('../live-mode-deeplink.js');

test('parseDeepLink reads legacy thread links and links to specific targets', () => {
  assert.deepEqual(dl.parseDeepLink('#pin=abc-123'), { pinId: 'abc-123', targetId: null });
  assert.deepEqual(dl.parseDeepLink('#pin=xyz_9&target=t_b12'), { pinId: 'xyz_9', targetId: 't_b12' });
});

test('parseDeepLink returns null for unrelated/empty fragments', () => {
  assert.equal(dl.parseDeepLink(''), null);
  assert.equal(dl.parseDeepLink('#section'), null);
  assert.equal(dl.parseDeepLink('#pin='), null);
  assert.equal(dl.parseDeepLink('#pin=ab/cd'), null);
  assert.equal(dl.parseDeepLink('#pin=p1&target='), null);
  assert.equal(dl.parseDeepLink('#pin=p1&target=/outside'), null);
});

test('serializePinFragment formats #pin=<id>', () => {
  assert.equal(dl.serializePinFragment('p1'), '#pin=p1');
  assert.equal(dl.serializePinFragment('p1', 't_2'), '#pin=p1&target=t_2');
});

test('shouldClearOnRouteChange clears fragment when path differs from open pin', () => {
  const state = { openPin: { id: 'p1', dom_anchor: { pathname: '/dashboard' } } };
  assert.equal(dl.shouldClearOnRouteChange(state, '/settings'), true);
  assert.equal(dl.shouldClearOnRouteChange(state, '/dashboard'), false);
});

test('shouldClearOnRouteChange returns false when no pin is open', () => {
  assert.equal(dl.shouldClearOnRouteChange({ openPin: null }, '/x'), false);
});

test('an open secondary link stays active on its own route and variant', () => {
  const pin = {
    dom_anchor: { pathname: '/' },
    additional_targets: [{ id: 't_2', dom_anchor: { pathname: '/dashboard', route_variant: '?tab=stats' } }],
  };
  const state = { openPin: pin, openPinTargetId: 't_2' };
  assert.equal(dl.shouldClearOnRouteChange(state, '/dashboard', '?tab=stats'), false);
  assert.equal(dl.shouldClearOnRouteChange(state, '/dashboard', '?tab=profile'), true);
  assert.equal(dl.shouldClearOnRouteChange(state, '/'), true);
  assert.equal(dl.anchorForTarget(pin, 'missing'), null);
});

test('retained capture links preserve the thread and historical capture ID', () => {
  const fragment = dl.serializePinFragment('c_1', null, 'capture_2');
  assert.equal(fragment, '#pin=c_1&capture=capture_2');
  assert.deepEqual(dl.parseDeepLink(fragment), { pinId: 'c_1', targetId: null, captureId: 'capture_2' });
  assert.equal(dl.parseDeepLink('#pin=c_1&capture=/other'), null);
});
