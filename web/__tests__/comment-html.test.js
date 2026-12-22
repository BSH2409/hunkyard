const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const SOURCE = fs.readFileSync(path.join(__dirname, '..', 'comment-html.js'), 'utf8');

function keptClasses(value) {
  let cleanAttributes;
  const DOMPurify = { addHook(_name, hook) { cleanAttributes = hook; }, sanitize: html => html };
  const window = { DOMPurify: Object.assign(() => DOMPurify, DOMPurify) };
  const attributes = { class: value };
  const node = {
    tagName: 'SPAN',
    hasAttribute: name => name in attributes,
    getAttribute: name => attributes[name],
    setAttribute(name, next) { attributes[name] = next; },
    removeAttribute(name) { delete attributes[name]; },
  };
  const context = vm.createContext({ window, self: window, globalThis: window, DOMPurify: window.DOMPurify, node });
  vm.runInContext(SOURCE, context);
  context.cleanAttributes = cleanAttributes;
  vm.runInContext('cleanAttributes(node)', context, { timeout: 2000 });
  return attributes.class;
}

test('comment HTML keeps the classes Hunkyard renders and drops the rest', () => {
  assert.equal(
    keptClasses('suggestion-diff header suggestion-line-add suggestion suggestion- language-go comment-ref'),
    'suggestion-diff suggestion-line-add language-go comment-ref');
  assert.equal(keptClasses('header'), undefined);
});

test('a long run of dashes in a class name is checked without delay', () => {
  assert.equal(keptClasses('suggestion-' + '-'.repeat(5000) + '!'), undefined);
});
