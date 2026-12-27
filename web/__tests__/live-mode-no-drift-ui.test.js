'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');

test('live-mode-drift-tray.js module file is removed', () => {
  assert.equal(
    fs.existsSync(path.join(ROOT, 'live-mode-drift-tray.js')),
    false,
    'live-mode-drift-tray.js should be deleted',
  );
});

test('index.html does not load live-mode-drift-tray.js', () => {
  const html = fs.readFileSync(path.join(ROOT, 'index.html'), 'utf8');
  assert.equal(
    html.includes('live-mode-drift-tray'),
    false,
    'index.html should not reference live-mode-drift-tray',
  );
});

test('live-mode.js no longer wires a drift tray host or PUT path', () => {
  const src = fs.readFileSync(path.join(ROOT, 'live-mode.js'), 'utf8');
  assert.equal(src.includes('hunkyard-live-drifted-tray-host'), false,
    'drift tray host element should be removed');
  assert.equal(src.includes('renderDriftTray'), false,
    'renderDriftTray function should be removed');
  assert.equal(src.includes('driftTray'), false,
    'driftTray module reference should be removed');
  assert.equal(src.includes('drifted_on_round'), false,
    'live-mode.js should no longer PUT drifted_on_round');
});
