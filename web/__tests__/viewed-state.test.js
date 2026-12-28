'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const appJs = fs.readFileSync(path.join(__dirname, '..', 'app.js'), 'utf8');

function extractFunction(name) {
  const start = appJs.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `${name} must exist`);
  const bodyStart = appJs.indexOf('{', start);
  let depth = 0;
  for (let i = bodyStart; i < appJs.length; i++) {
    if (appJs[i] === '{') depth++;
    if (appJs[i] === '}') {
      depth--;
      if (depth === 0) return appJs.slice(start, i + 1);
    }
  }
  throw new Error(`could not extract ${name}`);
}

const { viewedRecord, viewedStateFor } = new Function(`
  ${extractFunction('viewedRecord')}
  ${extractFunction('viewedStateFor')}
  return { viewedRecord, viewedStateFor };
`)();

function reviewPage(storage) {
  const localStorage = {
    getItem: key => (key in storage ? storage[key] : null),
    setItem: (key, value) => { storage[key] = value; },
  };
  const names = ['viewedStorageKey', 'autoViewedStorageKey', 'viewedRecord', 'viewedStateFor', 'storedViewedState', 'saveViewedState', 'restoreViewedState', 'applyAutoViewedOnce'];
  const window = { hunkyard: { globMatch: require('../hunkyard-glob-match.js') } };
  return new Function('localStorage', 'window', `
    const session = { session_key: 'aaaaaaaaaaaa' };
    let files = [];
    ${names.map(extractFunction).join('\n')}
    return {
      open(list, patterns) {
        files = list.map(file => ({ viewed: false, ...file }));
        restoreViewedState();
        applyAutoViewedOnce(patterns);
        return this.viewed();
      },
      mark(path, viewed) { files.find(file => file.path === path).viewed = viewed; saveViewedState(); },
      viewed: () => files.filter(file => file.viewed).map(file => file.path),
      changed: () => files.filter(file => file.changedSinceViewed).map(file => file.path),
    };
  `)(localStorage, window);
}

test('marks outlive a change of the file list', () => {
  const page = reviewPage({});
  const a = { path: 'a.go', fileHash: 'a1' };
  const b = { path: 'b.go', fileHash: 'b1' };
  page.open([a, b]);
  page.mark('a.go', true);
  page.mark('b.go', true);
  assert.deepEqual(page.open([a, b, { path: 'c.go', fileHash: 'c1' }]), ['a.go', 'b.go']);
  assert.deepEqual(page.open([a]), ['a.go']);
  page.mark('a.go', false);
  assert.deepEqual(page.open([a, b]), ['b.go'], 'a mark made in a wider scope was lost');
});

test('a changed file comes back un-viewed although another was added', () => {
  const page = reviewPage({});
  page.open([{ path: 'a.go', fileHash: 'a1' }]);
  page.mark('a.go', true);
  page.open([{ path: 'a.go', fileHash: '' }, { path: 'c.go', fileHash: 'c1' }]);
  page.mark('c.go', true);
  assert.deepEqual(page.open([{ path: 'a.go', fileHash: 'a2' }, { path: 'c.go', fileHash: 'c1' }]), ['c.go']);
  assert.deepEqual(page.changed(), ['a.go']);
});

test('auto-viewed patterns apply once to each file', () => {
  const page = reviewPage({});
  const lock = { path: 'go.sum', fileHash: 's1' };
  assert.deepEqual(page.open([lock], ['*.sum', '*.lock']), ['go.sum']);
  page.mark('go.sum', false);
  assert.deepEqual(page.open([lock, { path: 'yarn.lock', fileHash: 'y1' }], ['*.sum', '*.lock']), ['yarn.lock']);
});

test('a lazy file without a hash keeps the hash stored earlier', () => {
  assert.equal(viewedRecord({ viewed: true, fileHash: '' }, 'sha256:old'), 'sha256:old');
  assert.equal(viewedRecord({ viewed: true, fileHash: '' }, undefined), true);
  assert.equal(viewedRecord({ viewed: true, fileHash: 'sha256:new' }, 'sha256:old'), 'sha256:new');
  assert.equal(viewedRecord({ viewed: false, changedSinceViewed: true, viewedHash: 'sha256:old' }, 'sha256:old'), 'sha256:old');
  assert.equal(viewedRecord({ viewed: false }, 'sha256:old'), undefined);
});

test('a stored hash that no longer matches un-views the file', () => {
  assert.deepEqual(viewedStateFor('sha256:old', 'sha256:new'), { viewed: false, changed: true });
  assert.deepEqual(viewedStateFor('sha256:same', 'sha256:same'), { viewed: true, changed: false });
  assert.deepEqual(viewedStateFor(true, 'sha256:any'), { viewed: true, changed: false });
  assert.deepEqual(viewedStateFor('sha256:old', ''), { viewed: true, changed: false });
  assert.deepEqual(viewedStateFor(undefined, 'sha256:x'), { viewed: false, changed: false });
});
