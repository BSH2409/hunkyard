'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const src = fs.readFileSync(require.resolve('../live-mode.js'), 'utf8');

test('local resolve handler pushes pins to agent on success', () => {
  const m = src.match(/fetch\('\/api\/comment\/' \+ encodeURIComponent\(id\) \+ '\/resolve[\s\S]*?\}\);\s*\}\);/);
  assert.ok(m, 'resolve fetch block not found');
  const block = m[0];
  assert.match(block, /refreshPanel\(\);[\s\S]*pushPinsToAgent\(\);/);
});
