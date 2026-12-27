'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const inbox = require('../inbox.js');

const entries = [
  { key: 'aaaaaaaaaaaa', label: 'feat/<login>', repository: 'orion', state: 'waiting_for_reviewer', round: 2, unresolved: 3, url: 'http://localhost:5000' },
  { key: 'bbbbbbbbbbbb', label: 'main', repository: 'orion', state: 'agent_working', round: 1, unresolved: 0, url: 'http://localhost:5002' },
  { key: 'cccccccccccc', label: 'fix/x', repository: 'acme', state: 'paused', round: 4, unresolved: 1 },
  { key: 'dddddddddddd', label: 'docs', repository: 'site', state: 'unreachable', round: 0, unresolved: 0, url: 'http://localhost:5004' },
];

test('rows show state, label, round and the right action', () => {
  const html = inbox.listHTML(entries);
  assert.equal((html.match(/class="inbox-row/g) || []).length, 4);
  assert.match(html, /feat\/&lt;login&gt;/);
  assert.match(html, /Waiting for you/);
  assert.match(html, /Agent working/);
  assert.match(html, /href="http:\/\/localhost:5000"/);
  assert.match(html, /data-inbox-resume="cccccccccccc"/);
  assert.equal((html.match(/data-inbox-resume=/g) || []).length, 1);
  assert.match(html, /round 4 · 1 open/);
});

test('an empty inbox says so', () => {
  assert.match(inbox.listHTML([]), /No reviews are running or paused/);
});

test('summary counts what waits for the reviewer', () => {
  assert.equal(inbox.summary(entries), '1 waiting for you · 1 with agent working · 1 paused · 1 not answering');
  assert.equal(inbox.summary([]), '');
});

// A page reduced to what start() touches.
function fakePage(responses) {
  const writes = [];
  const list = {
    html: '',
    get innerHTML() { return this.html; },
    set innerHTML(v) { this.html = v; writes.push(v); },
    addEventListener(type, fn) { this.click = fn; },
    contains: () => false,
    querySelector: () => null,
  };
  const summary = { textContent: '' };
  const error = { textContent: '', hidden: true };
  const root = { querySelector: s => ({ '#inboxList': list, '#inboxSummary': summary, '#inboxError': error }[s]) };
  globalThis.fetch = (url) => url === '/api/inbox/resume' ? responses.resume()
    : responses.list();
  return { root, list, summary, error, writes };
}
const json = body => Promise.resolve({ ok: true, json: () => Promise.resolve(body) });
const settle = () => new Promise(resolve => setImmediate(resolve));

test('polling an unchanged inbox leaves the list alone, and a pending resume stays pending', async (t) => {
  t.mock.timers.enable({ apis: ['setInterval'] });
  globalThis.document = { hidden: false, activeElement: null };
  const page = fakePage({ list: () => json(entries), resume: () => new Promise(() => {}) });
  const stop = inbox.start(page.root, 10);
  t.after(stop);
  await settle();
  t.mock.timers.tick(10);
  await settle();
  assert.equal(page.writes.length, 1);

  page.list.click({ target: { closest: () => ({ getAttribute: () => 'cccccccccccc' }) } });
  t.mock.timers.tick(10);
  await settle();
  assert.match(page.list.innerHTML, /data-inbox-resume="cccccccccccc" disabled/);
});

test('a first load that fails replaces the loading row with an alert', async (t) => {
  globalThis.document = { hidden: false, activeElement: null };
  const page = fakePage({ list: () => Promise.resolve({ ok: false, status: 500 }) });
  page.list.html = 'Loading';
  t.after(inbox.start(page.root, 100000));
  await settle();
  assert.equal(page.list.innerHTML, '');
  assert.equal(page.error.hidden, false);
  assert.equal(page.error.textContent, 'Could not load the inbox.');
});
