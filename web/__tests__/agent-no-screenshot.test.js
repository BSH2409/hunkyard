'use strict';
// We assert against source text rather than spinning up jsdom because the agent
// module is an IIFE that mounts on a parent window — it has no exported entry
// point the test can call.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const read = (p) => fs.readFileSync(path.join(ROOT, p), 'utf8');

test('hunkyard-agent.js does not capture or attach a screenshot to DOMAnchor', () => {
  const src = read('hunkyard-agent.js');
  assert.equal(/screenshot:\s*''/.test(src), false,
    "DOMAnchor builder should not declare a screenshot field");
  assert.equal(src.includes('captureScreenshot'), false,
    'captureScreenshot helper must be removed');
  assert.equal(src.includes('html2canvas'), false,
    'html2canvas loader / references must be removed from hunkyard-agent.js');
});

test('live-mode.composer.js does not render a screenshot thumbnail', () => {
  const src = read('live-mode.composer.js');
  assert.equal(src.includes('screenshot'), false,
    'composer thumbnail rendering should be removed');
});

test('live-mode.row.js does not render a pin screenshot <img>', () => {
  const src = read('live-mode.row.js');
  assert.equal(/anchor\.screenshot/.test(src), false,
    'row card should not read anchor.screenshot');
  assert.equal(src.includes('hunkyard-live-comment-thumb'), false,
    'row card should not append a .hunkyard-live-comment-thumb image');
});

test('agent-screenshot-options.js module is removed', () => {
  assert.equal(fs.existsSync(path.join(ROOT, 'agent-screenshot-options.js')), false,
    'agent-screenshot-options.js should be deleted');
  assert.equal(fs.existsSync(path.join(ROOT, '__tests__/agent-screenshot-options.test.js')), false,
    'agent-screenshot-options.test.js should be deleted');
});

test('live-mode.panel-render.js comment signature drops screenshot key', () => {
  const src = read('live-mode.panel-render.js');
  assert.equal(/anchor\.screenshot/.test(src), false,
    'commentSignature should not reference anchor.screenshot');
});
