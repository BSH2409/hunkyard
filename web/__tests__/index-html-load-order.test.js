// Regression: app.js calls window.hunkyard.shared.installSidebarResize(...) at
// init time (and uses other window.hunkyard.shared.* helpers). hunkyard-shared.js
// must be loaded AND parsed before app.js executes, otherwise:
//   TypeError: Cannot read properties of undefined (reading 'installSidebarResize')
//
// Two requirements for the non-live (code-review) branch in index.html:
//   1. hunkyard-shared.js must actually be loaded (it's a dependency of app.js).
//   2. Dynamically-inserted <script> tags must set async=false to preserve
//      DOM execution order (the live branch already does this).

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const vm = require('node:vm');

const html = fs.readFileSync(path.join(__dirname, '..', 'index.html'), 'utf8');

function getElseBlock() {
  const elseMatch = html.match(/} else \{([\s\S]*?)\}\s*\)\(\)\;/);
  assert.ok(elseMatch, 'expected to find the non-live else { ... } branch');
  return elseMatch[1];
}

test('index.html non-live branch loads hunkyard-shared.js (app.js depends on window.hunkyard.shared)', () => {
  const elseBlock = getElseBlock();
  assert.match(
    elseBlock,
    /\.src\s*=\s*['"]hunkyard-shared\.js['"]/,
    'hunkyard-shared.js must be loaded in the non-live branch — app.js calls ' +
    'window.hunkyard.shared.installSidebarResize and other shared helpers at init'
  );
});

test('index.html non-live branch sets async=false on dynamically inserted scripts', () => {
  const elseBlock = getElseBlock();

  // Find every `var X = document.createElement('script')` declaration in the
  // else block and assert each one is followed by an `X.async = false`.
  // Without this, dynamically-inserted scripts default to async=true and may
  // execute out of DOM order.
  const scriptDecls = [...elseBlock.matchAll(
    /var (\w+) = document\.createElement\('script'\);/g
  )].map(m => m[1]);

  assert.ok(scriptDecls.length > 0, 'expected at least one script tag in the non-live branch');

  for (const name of scriptDecls) {
    // Module scripts (the @pierre/diffs bundle) never join async=false
    // ordering; app.js awaits window.hunkyardPierreReady instead.
    if (new RegExp(`${name}\\.type\\s*=\\s*'module'`).test(elseBlock)) continue;
    const asyncRe = new RegExp(`${name}\\.async\\s*=\\s*false`);
    assert.match(
      elseBlock,
      asyncRe,
      `script var "${name}" must set ${name}.async = false to preserve execution order`
    );
  }
});

test('index.html non-live branch loads the Pierre bundle as a module and exposes a readiness promise', () => {
  const elseBlock = getElseBlock();
  assert.match(elseBlock, /window\.hunkyardPierreReady\s*=\s*new Promise/, 'app.js awaits window.hunkyardPierreReady before rendering');
  assert.match(elseBlock, /\.type\s*=\s*'module';\s*\w+\.src\s*=\s*'pierre\/pierre-diffs\.js'/, 'Pierre bundle loads as an ES module');
  const adapter = elseBlock.indexOf("'hunkyard-pierre-adapter.js'");
  const runtime = elseBlock.indexOf("'hunkyard-pierre-runtime.js'");
  const dom = elseBlock.indexOf("'hunkyard-pierre-dom.js'");
  const view = elseBlock.indexOf("'hunkyard-pierre-view.js'");
  const app = elseBlock.indexOf("'app.js'");
  assert.ok(adapter > 0 && view > adapter && app > view, 'adapter → view → app.js order');
  for (const [name, position] of [['runtime', runtime], ['DOM', dom]]) {
    assert.ok(position > 0 && app > position,
      name + ' must load before app.js');
  }
});

test('review and theme preview apply saved palettes synchronously before first paint', () => {
  for (const filename of ['index.html', 'themes.html']) {
    const source = fs.readFileSync(path.join(__dirname, '..', filename), 'utf8');
    const head = source.match(/<head>([\s\S]*?)<\/head>/)[1];
    const palettes = head.indexOf('<script src="pierre/palettes.js"></script>');
    const paletteRuntime = head.indexOf('<script src="hunkyard-theme-palette.js"></script>');
    const applySaved = head.indexOf('themePalette.applySaved()');
    assert.ok(palettes >= 0 && paletteRuntime > palettes && applySaved > paletteRuntime,
      filename + ' must load palettes and runtime before applying the saved theme in head');
  }
});

// Runs the inline boot script against a fake document whose tags load, or fail, on the next turn.
async function bootLive(pathname, failing = []) {
  const script = [...html.matchAll(/<script>([\s\S]*?)<\/script>/gi)].map(m => m[1]).find(source => source.includes('isPreview'));
  const inserted = [];
  const boxes = [];
  const createElement = tag => {
    const listeners = {};
    return {
      tag, style: {}, listeners,
      addEventListener(type, listener) { (listeners[type] = listeners[type] || []).push(listener); },
    };
  };
  const parent = {
    appendChild(element) {
      if (element.tag === 'div') { boxes.push(element.textContent); return; }
      const name = element.src || element.href;
      inserted.push({ name, async: element.async, handled: Boolean(element.listeners.load && element.listeners.error) });
      setImmediate(() => (element.listeners[failing.includes(name) ? 'error' : 'load'] || []).forEach(listener => listener()));
    },
  };
  vm.runInNewContext(script, {
    window: { location: { pathname }, hunkyard: { shared: { applyThemeFromCookie() {} } } },
    document: { createElement, head: parent, body: parent, documentElement: { classList: { add() {} } } },
    console: { error() {} },
  });
  const beforeLoad = inserted.length;
  await new Promise(resolve => setTimeout(resolve, 20));
  return { names: inserted.map(element => element.name), dependencies: inserted.slice(0, beforeLoad), boxes };
}

for (const pathname of ['/live', '/preview']) {
  test(`${pathname} starts live-mode.js once every dependency has loaded, in order`, async () => {
    const { names, dependencies, boxes } = await bootLive(pathname);
    for (const dependency of dependencies) {
      assert.ok(dependency.handled, dependency.name + ' needs its load handlers before it is inserted');
      if (dependency.name.endsWith('.js')) assert.equal(dependency.async, false, dependency.name + ' must keep its place');
    }
    assert.equal(dependencies.length, names.length - 1);
    assert.equal(names.at(-1), 'live-mode.js');
    const scripts = names.filter(name => name.endsWith('.js'));
    assert.equal(scripts[0], 'hunkyard-shared.js');
    assert.ok(names.indexOf('agent-protocol.js') < names.indexOf('live-mode.dispatch.js'));
    assert.ok(names.indexOf('hunkyard-comment-card-helpers.js') < names.indexOf('hunkyard-comment-card.js'));
    assert.deepEqual(boxes, []);
  });
}

test('live mode loads every live-mode module, and only files that exist', async () => {
  const { names } = await bootLive('/live');
  const files = fs.readdirSync(path.join(__dirname, '..'));
  assert.deepEqual(files.filter(file => /^live-mode.*\.js$/.test(file) && !names.includes(file)), []);
  assert.deepEqual(names.filter(name => !files.includes(name)), []);
});

test('live mode starts without markdown-it but not without a required module', async () => {
  const withoutMarkdown = await bootLive('/live', ['markdown-it.min.js']);
  assert.equal(withoutMarkdown.names.at(-1), 'live-mode.js');
  const withoutSSE = await bootLive('/live', ['hunkyard-sse.js']);
  assert.ok(!withoutSSE.names.includes('live-mode.js'));
  assert.match(withoutSSE.boxes[0], /hunkyard-sse\.js/);
});
