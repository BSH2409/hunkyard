'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

function makeNode() {
  const listeners = {};
  const node = {
    childNodes: [], textContent: '', hidden: false, disabled: false,
    addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
    removeEventListener(type, fn) { listeners[type] = (listeners[type] || []).filter(item => item !== fn); },
    dispatch(type, event = {}) { (listeners[type] || []).forEach(fn => fn({ preventDefault() {}, ...event })); },
    appendChild(child) { this.childNodes.push(child); child.parentNode = this; return child; },
    removeChild(child) { this.childNodes.splice(this.childNodes.indexOf(child), 1); child.parentNode = null; },
    get firstChild() { return this.childNodes[0] || null; },
    focus() {},
  };
  return node;
}

function makeReviewContext() {
  const form = makeNode();
  form.querySelector = () => null;
  const dialog = makeNode();
  dialog.querySelector = () => form;
  dialog.showModal = () => {};
  dialog.close = () => {};
  const elements = {
    publishReviewDialog: dialog,
    publishSummary: Object.assign(makeNode(), { value: '' }),
    publishReviewSubmit: makeNode(),
    publishReviewCancel: makeNode(),
    publishChecklist: Object.assign(makeNode(), { open: false }),
    publishChecklistCount: makeNode(),
    publishChecklistItems: makeNode(),
    publishChecklistStale: makeNode(),
    publishSkills: makeNode(),
  };
  const context = {
    window: {},
    document: { getElementById: id => elements[id], activeElement: null, createElement: () => makeNode() },
    crypto: { randomUUID: () => 'request-checklist' },
    FormData: class { get() { return 'comment'; } },
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../hunkyard-review.js'), 'utf8'), context);
  return { publisher: context.window.hunkyardReview, form, elements };
}

test('publication retries keep their identity until the review data changes', async () => {
  const form = new EventTarget(); form.querySelector = () => null;
  const dialog = new EventTarget(); dialog.querySelector = () => form; dialog.showModal = () => {}; dialog.close = () => {};
  const summary = { value: 'Please check this boundary.' };
  const elements = { publishReviewDialog: dialog, publishSummary: summary, publishReviewSubmit: {}, publishReviewCancel: new EventTarget() };
  summary.focus = () => {};
  let nextID = 0;
  const context = { window: {}, document: { getElementById: id => elements[id], activeElement: null }, crypto: { randomUUID: () => `request-${++nextID}` }, FormData: class { get() { return 'comment'; } } };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../hunkyard-review.js'), 'utf8'), context);
  const publisher = context.window.hunkyardReview;
  let draft = 'human revision one';
  const publish = async () => { const pending = publisher.prepare(() => draft); form.dispatchEvent(new Event('submit', { cancelable: true })); return pending; };
  const first = await publish();
  const retry = await publish();
  assert.equal(retry.request_id, first.request_id);
  draft = 'human revision two';
  const changed = await publish();
  assert.notEqual(changed.request_id, first.request_id);
  publisher.published();
  assert.notEqual((await publish()).request_id, changed.request_id);
});

test('publishing works on a plain-HTTP LAN address, where crypto.randomUUID is missing', async () => {
  const form = new EventTarget(); form.querySelector = () => null;
  const dialog = new EventTarget(); dialog.querySelector = () => form; dialog.showModal = () => {}; dialog.close = () => {};
  const summary = { value: '', focus: () => {} };
  const elements = { publishReviewDialog: dialog, publishSummary: summary, publishReviewSubmit: {}, publishReviewCancel: new EventTarget() };
  let counter = 0;
  const crypto = { getRandomValues: (bytes) => { for (let i = 0; i < bytes.length; i++) bytes[i] = (counter++ * 37) & 255; return bytes; } };
  const context = { window: {}, document: { getElementById: id => elements[id], activeElement: null }, crypto, Uint8Array, FormData: class { get() { return 'approve'; } } };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../hunkyard-review.js'), 'utf8'), context);
  const pending = context.window.hunkyardReview.prepare(() => null);
  form.dispatchEvent(new Event('submit', { cancelable: true }));
  const value = await pending;
  assert.match(value.request_id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
});

test('publishing includes checklist status and renders open titles as text', async () => {
  const { publisher, form, elements } = makeReviewContext();
  const progress = {
    round: 2, revision: 'revision-two', reviewed_ids: ['done'],
    open_items: [{ id: 'open', title: '<img src=x onerror=alert(1)>' }],
  };
  const pending = publisher.prepare(() => ({ review_checklist: progress }));
  assert.equal(elements.publishChecklist.hidden, false);
  assert.equal(elements.publishChecklist.open, true);
  assert.equal(elements.publishChecklistCount.textContent, '1');
  assert.equal(elements.publishChecklistItems.firstChild.textContent, progress.open_items[0].title);
  assert.equal(elements.publishChecklistItems.firstChild.innerHTML, undefined);
  form.dispatch('submit');
  const value = await pending;
  assert.deepEqual(JSON.parse(JSON.stringify(value.review_checklist)), {
    round: 2, revision: 'revision-two', reviewed_ids: ['done'],
  });
});

test('publishing blocks when checklist changes while the dialog is open', async () => {
  const { publisher, form, elements } = makeReviewContext();
  let current = { round: 1, revision: 'revision-one', reviewed_ids: [], open_items: [{ id: 'a', title: 'A' }] };
  const pending = publisher.prepare(() => ({ review_checklist: current }));
  current = { round: 2, revision: 'revision-two', reviewed_ids: [], open_items: [{ id: 'b', title: 'B' }] };
  form.dispatch('submit');
  assert.equal(elements.publishReviewSubmit.disabled, true);
  assert.match(elements.publishChecklistStale.textContent, /Review the updated list and submit again/);
  assert.equal(elements.publishChecklistStale.hidden, false);
  elements.publishReviewCancel.dispatch('click');
  assert.equal(await pending, false);
});

test('publishing hides an empty checklist disclosure', async () => {
  const { publisher, form, elements } = makeReviewContext();
  const pending = publisher.prepare(() => ({
    review_checklist: { round: 1, revision: '', reviewed_ids: [], open_items: [] },
  }));
  assert.equal(elements.publishChecklist.hidden, true);
  form.dispatch('submit');
  const value = await pending;
  assert.deepEqual(JSON.parse(JSON.stringify(value.review_checklist)), {
    round: 1, revision: '', reviewed_ids: [],
  });
});
