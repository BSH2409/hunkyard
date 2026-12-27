const { describe, it } = require('node:test');
const assert = require('node:assert/strict');

// Minimal DOM mock
class MockElement {
  constructor(tag) {
    this.tagName = tag;
    this.className = '';
    this.textContent = '';
    this.innerHTML = '';
    this.placeholder = '';
    this.type = '';
    this.title = '';
    this.value = '';
    this.dataset = {};
    this.children = [];
    this.listeners = {};
    this.parentNode = null;
  }
  appendChild(child) { this.children.push(child); child.parentNode = this; return child; }
  insertBefore(child, ref) { const i = this.children.indexOf(ref); if (i >= 0) this.children.splice(i, 0, child); else this.children.push(child); child.parentNode = this; return child; }
  remove() { if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this); }
  addEventListener(type, fn) { if (!this.listeners[type]) this.listeners[type] = []; this.listeners[type].push(fn); }
  dispatchEvent(e) { (this.listeners[e.type] || []).forEach(fn => fn(e)); }
  focus() {}
}

global.document = {
  createElement: (tag) => new MockElement(tag),
};
global.window = { hunkyard: {} };
global.requestAnimationFrame = (fn) => fn();

describe('label picker', () => {
  const { buildLabelPicker } = require('../hunkyard-comment-form.js');
  function click(el) { (el.listeners.click || []).forEach(fn => fn({ preventDefault() {} })); }
  it('selects one label at a time and toggles blocking', () => {
    const picker = buildLabelPicker();
    assert.deepEqual(picker.getValue(), { label: '', blocking: false });
    const buttons = picker.el.children;
    const issue = buttons.find(b => b.dataset.label === 'issue');
    const nit = buttons.find(b => b.dataset.label === 'nit');
    const blocking = buttons.find(b => b.dataset.blocking === 'true');
    click(issue);
    click(blocking);
    assert.deepEqual(picker.getValue(), { label: 'issue', blocking: true });
    click(nit);
    assert.equal(picker.getValue().label, 'nit');
    click(nit);
    assert.equal(picker.getValue().label, '');
  });
});
