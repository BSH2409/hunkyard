'use strict';
const test = require('node:test');
const assert = require('node:assert');
const { armReanchor, disarmReanchor } = require('../live-mode-reanchor-click.js');

test('armReanchor disables the button and sets a 30s timeout', () => {
  const btn = { disabled: false };
  const ctx = {
    state: {},
    setTimeout: (cb, ms) => { ctx.scheduledMs = ms; return 7; },
    clearTimeout: () => {},
  };
  armReanchor(ctx, 'p1', btn);
  assert.equal(btn.disabled, true);
  assert.equal(ctx.scheduledMs, 30000);
  assert.equal(ctx.state.reanchorPending, 'p1');
  disarmReanchor(ctx, 'completed');
  assert.equal(btn.disabled, false);
  assert.equal(ctx.state.reanchorPending, null);
});

test('armReanchor is no-op when already armed for some pin', () => {
  const btn1 = { disabled: false };
  const btn2 = { disabled: false };
  const ctx = {
    state: {},
    setTimeout: () => 1,
    clearTimeout: () => {},
  };
  armReanchor(ctx, 'p1', btn1);
  armReanchor(ctx, 'p2', btn2);
  assert.equal(ctx.state.reanchorPending, 'p1');
  assert.equal(btn2.disabled, false);
});

test('timeout lets the caller cancel the frame picker and release the button', () => {
  let timeout;
  let frameCancelled = false;
  const btn = { disabled: false };
  const ctx = {
    state: {},
    setTimeout: (cb) => { timeout = cb; return 1; },
    clearTimeout: () => {},
    onTimeout: () => {
      frameCancelled = true;
      disarmReanchor(ctx, 'timeout');
    },
  };
  armReanchor(ctx, 'p1', btn);
  timeout();
  assert.equal(frameCancelled, true);
  assert.equal(btn.disabled, false);
  assert.equal(ctx.state.reanchorPending, null);
});
