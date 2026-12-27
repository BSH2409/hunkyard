'use strict';
// Loading hunkyard-comment-card.test.js for its shim would cross-import its global
// state, so we keep this isolated with a minimal local shim.

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

function makeEl() {
  const el = {
    children: [],
    classList: {
      _set: new Set(),
      add(...c) { c.forEach((x) => this._set.add(x)); },
      remove(...c) { c.forEach((x) => this._set.delete(x)); },
      contains(c) { return this._set.has(c); },
      toggle(c, force) {
        if (force === true) { this._set.add(c); return true; }
        if (force === false) { this._set.delete(c); return false; }
        if (this._set.has(c)) { this._set.delete(c); return false; }
        this._set.add(c); return true;
      },
    },
    dataset: {},
    style: {},
    listeners: {},
    appendChild(c) { this.children.push(c); return c; },
    prepend(c) { this.children.unshift(c); return c; },
    addEventListener(name, fn) { this.listeners[name] = fn; },
    setAttribute(k, v) { this.attrs = this.attrs || {}; this.attrs[k] = v; },
    set className(v) { this._cn = v; v.split(/\s+/).forEach((c) => this.classList._set.add(c)); },
    get className() { return this._cn; },
    set innerHTML(v) { this._html = v; },
    get innerHTML() { return this._html; },
    set textContent(v) { this._text = v; },
    get textContent() { return this._text; },
    set id(v) { this._id = v; },
    get id() { return this._id; },
  };
  return el;
}

global.document = global.document || { createElement: () => makeEl() };

const card = require('../hunkyard-comment-card.js');

function baseDeps() {
  return {
    commentMd: { render: (b) => '<p>' + (b || '') + '</p>' },
    formatTime: () => '12:00',
    authorColorIndex: () => 1,
    getReviewRound: () => 1,
    getAgentName: () => 'agent',
    buildCommentEnv: () => ({}),
    renderReplyList: () => makeEl(),
    createReplyInput: () => makeEl(),
    iconChevron: '<svg/>',
  };
}

test('resolved live pin defaults to collapsed (collapseDefault: true)', () => {
  const out = card.buildCommentCard(
    { id: 'c1', body: 'x', resolved: true, created_at: '2024-01-01T00:00:00Z' },
    '/route',
    {
      deps: baseDeps(),
      collapseDefault: true,
      getCollapseOverride: () => undefined,
      setCollapseOverride: () => {},
    }
  );
  assert.equal(out.card.classList.contains('collapsed'), true);
});

test('open live pin stays expanded (collapseDefault: false)', () => {
  const out = card.buildCommentCard(
    { id: 'c2', body: 'x', resolved: false, created_at: '2024-01-01T00:00:00Z' },
    '/route',
    {
      deps: baseDeps(),
      collapseDefault: false,
      getCollapseOverride: () => undefined,
      setCollapseOverride: () => {},
    }
  );
  assert.equal(out.card.classList.contains('collapsed'), false);
});

test('agent-marker.css disables marker pointer-events in pin mode', () => {
  const css = fs.readFileSync(path.join(__dirname, '..', 'agent-marker.css'), 'utf8');
  assert.match(css, /\.hunkyard-marker-root--pin-mode\s+\.hunkyard-live-marker\b[^{}]*\{[^}]*pointer-events\s*:\s*none/);
});

test('hunkyard-agent setMode toggles pin-mode class on overlay root', () => {
  const js = fs.readFileSync(path.join(__dirname, '..', 'hunkyard-agent.js'), 'utf8');
  assert.match(
    js,
    /state\.overlay\.root\.classList\.toggle\(\s*['"]hunkyard-marker-root--pin-mode['"]\s*,\s*value === 'pin'\s*\)/
  );
});

test('live-mode comment-count button gets dynamic title (parity with app.js)', () => {
  const dm = fs.readFileSync(path.join(__dirname, '..', 'live-mode.panel-render.js'), 'utf8');
  const app = fs.readFileSync(path.join(__dirname, '..', 'app.js'), 'utf8');
  const shared = fs.readFileSync(path.join(__dirname, '..', 'hunkyard-shared.js'), 'utf8');
  assert.match(dm, /updateCommentCountIndicator/);
  assert.match(app, /updateCommentCountIndicator/);
  assert.match(shared, /unresolved comment/);
  assert.match(shared, /resolved comment/);
  assert.match(shared, /comment-count-resolved/);
});
