// Dependencies: window.hunkyard.shared.escapeHTML, window.hunkyard.globMatch (file
// patterns), window.hunkyard.diagramOverlay (optional, fullscreen view of SVG output).
(function () {
  'use strict';

  var escapeHtml = (typeof window !== 'undefined' && window.hunkyard && window.hunkyard.shared)
    ? window.hunkyard.shared.escapeHTML
    : function (s) { return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;'); };

  var registry = [];
  var clickInstalled = false;

  // Document re-renders rebuild every target; a hit puts a clone of the earlier
  // output in place synchronously, so the source <pre> never shows and the layout
  // does not jump. A clone carries no event listeners, so renderers should not
  // attach any to their output (anchor clicks are delegated on document).
  var CACHE_MAX = 50;
  var outputCache = new Map();

  function cacheKey(renderer, source) {
    return renderer.kind + '\u0000' + renderer.name + '\u0000' + themeKey() + '\u0000' + source;
  }

  function cacheGet(key) {
    var hit = outputCache.get(key);
    if (!hit) return null;
    outputCache.delete(key);
    outputCache.set(key, hit);
    return hit;
  }

  function cachePut(key, output) {
    outputCache.delete(key);
    outputCache.set(key, output.cloneNode(true));
    if (outputCache.size > CACHE_MAX) outputCache.delete(outputCache.keys().next().value);
  }

  function register(def) {
    if (!def || typeof def.name !== 'string' || !def.name) throw new Error('renderer needs a name');
    if (def.kind !== 'fence' && def.kind !== 'file') throw new Error('renderer ' + def.name + ' needs kind \'fence\' or \'file\'');
    if (typeof def.render !== 'function') throw new Error('renderer ' + def.name + ' needs render()');
    var entry = {
      kind: def.kind,
      name: def.name,
      label: typeof def.label === 'string' && def.label ? def.label : 'Rendered',
      langs: def.kind === 'fence' ? (def.langs || []).map(function (f) { return String(f).toLowerCase(); }) : [],
      paths: def.kind === 'file' ? (def.paths || []).map(String) : [],
      render: def.render,
      anchorFor: def.kind === 'file' && typeof def.anchorFor === 'function' ? def.anchorFor : null,
      zoomable: !!def.zoomable,
    };
    unregister(entry.kind, entry.name);
    registry.push(entry);
    return entry;
  }

  function unregister(kind, name) {
    registry = registry.filter(function (r) { return r.kind !== kind || r.name !== name; });
  }

  function list() { return registry.slice(); }

  function byName(kind, name) {
    for (var i = 0; i < registry.length; i++) {
      if (registry[i].kind === kind && registry[i].name === name) return registry[i];
    }
    return null;
  }

  // Last registration wins, so a later renderer can override an earlier one.
  function forFence(lang) {
    var l = String(lang || '').toLowerCase();
    if (!l) return null;
    for (var i = registry.length - 1; i >= 0; i--) {
      if (registry[i].langs.indexOf(l) !== -1) return registry[i];
    }
    return null;
  }

  function matchFile(path, pattern) {
    var gm = typeof window !== 'undefined' && window.hunkyard && window.hunkyard.globMatch;
    if (!gm) gm = typeof require === 'function' ? require('./hunkyard-glob-match.js') : null;
    if (!gm || typeof path !== 'string' || !path || !pattern) return false;
    if (pattern.indexOf('**/') === 0) {
      var rest = pattern.slice(3);
      var segs = path.split('/');
      for (var i = 0; i < segs.length; i++) {
        if (gm.matchOne(segs.slice(i).join('/'), rest)) return true;
      }
      return false;
    }
    return gm.matchOne(path, pattern);
  }

  function forFile(path) {
    for (var i = registry.length - 1; i >= 0; i--) {
      var r = registry[i];
      for (var j = 0; j < r.paths.length; j++) if (matchFile(path, r.paths[j])) return r;
    }
    return null;
  }

  function lineCount(source) {
    if (!source) return 0;
    return source.replace(/\n$/, '').split('\n').length;
  }

  function targetHTML(rendererName, kind, source, opts) {
    var o = opts || {};
    var attrs = ' data-hunkyard-renderer="' + escapeHtml(rendererName) + '" data-hunkyard-kind="' + kind + '"';
    if (o.startLine) attrs += ' data-source-start="' + o.startLine + '" data-source-end="' + (o.endLine || o.startLine) + '"';
    var lang = o.lang ? ' class="language-' + escapeHtml(o.lang) + '"' : '';
    return '<div class="hunkyard-render"' + attrs + '><pre class="hunkyard-render-source"><code' + lang + '>' +
      escapeHtml(source) + '</code></pre></div>';
  }

  function currentTheme() {
    if (typeof document === 'undefined') return 'dark';
    var t = document.documentElement.getAttribute('data-theme');
    if (t === 'light' || t === 'dark') return t;
    return window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }

  // Targets record it, so a target Pierre cached off-screen during a theme change
  // re-renders when it mounts again.
  function themeKey() {
    if (typeof document === 'undefined') return 'dark';
    var palette = document.documentElement.getAttribute('data-hunkyard-palette');
    return currentTheme() + (palette ? '/' + palette : '');
  }

  function targetContext(target, renderer, container) {
    var start = parseInt(target.getAttribute('data-source-start'), 10) || 0;
    var end = parseInt(target.getAttribute('data-source-end'), 10) || 0;
    var ctx = {
      container: container,
      source: sourceOf(target),
      kind: renderer.kind,
      path: filePathOf(target),
      startLine: start,
      endLine: end,
      theme: currentTheme(),
      renderer: renderer.name,
    };
    ctx.renderAs = function (name, source) { return renderAs(name, source, ctx); };
    return ctx;
  }

  function renderAs(name, source, parent) {
    var r = byName('fence', name);
    if (!r) return Promise.reject(new Error('no fence renderer named ' + name));
    var p = parent || {};
    var ctx = {
      container: p.container,
      source: source,
      kind: 'fence',
      path: p.path || '',
      startLine: 0,
      endLine: 0,
      theme: p.theme || currentTheme(),
      renderer: r.name,
    };
    ctx.renderAs = function (n, s) { return renderAs(n, s, ctx); };
    return Promise.resolve().then(function () { return r.render(source, ctx); });
  }

  function filePathOf(target) {
    var holder = target.closest('[data-file-path]');
    return holder ? holder.getAttribute('data-file-path') : '';
  }

  function sourceOf(target) {
    if (typeof target._hunkyardSource !== 'string') {
      var pre = target.querySelector('.hunkyard-render-source');
      target._hunkyardSource = pre ? pre.textContent : '';
    }
    return target._hunkyardSource;
  }

  // Parsers such as Mermaid's put the location on the first line and the
  // reason on a later "Expecting ..." line.
  function errorSummary(message) {
    var lines = message.split('\n');
    var reason = lines.find(function (line, i) { return i > 0 && /^Expecting /.test(line); });
    var head = lines[0].replace(/:\s*$/, '');
    return reason ? head + ': ' + reason : head;
  }

  function showError(target, err) {
    target.setAttribute('data-hunkyard-state', 'error');
    var out = target.querySelector(':scope > .hunkyard-render-output');
    if (out) out.remove();
    var pre = target.querySelector(':scope > .hunkyard-render-source');
    if (pre) pre.hidden = false;
    var expand = target.querySelector(':scope > .hunkyard-render-expand');
    if (expand) expand.remove();
    var box = target.querySelector(':scope > .hunkyard-render-error');
    if (!box) {
      box = document.createElement('div');
      box.className = 'hunkyard-render-error';
      box.setAttribute('role', 'note');
      target.insertBefore(box, target.firstChild);
    }
    var name = target.getAttribute('data-hunkyard-renderer');
    var msg = err && err.message ? err.message : String(err || 'unknown error');
    box.textContent = 'Could not render ' + name + ': ' + errorSummary(msg);
  }

  function addExpandButton(target, renderer, output) {
    var overlay = window.hunkyard && window.hunkyard.diagramOverlay;
    if (!renderer.zoomable || !overlay || target.querySelector(':scope > .hunkyard-render-expand')) return;
    if (!output.querySelector('svg')) return;
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'btn btn-sm hunkyard-render-expand';
    btn.setAttribute('aria-label', 'Expand diagram fullscreen');
    btn.innerHTML = '<svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2 6V2h4M10 2h4v4M14 10v4h-4M6 14H2v-4"/></svg>Expand';
    btn.addEventListener('click', function (e) {
      e.stopPropagation();
      var svg = target.querySelector(':scope > .hunkyard-render-output svg');
      if (svg) overlay.open(svg, btn);
    });
    target.appendChild(btn);
  }

  function rendererOf(target) {
    return byName(target.getAttribute('data-hunkyard-kind') || 'fence', target.getAttribute('data-hunkyard-renderer'));
  }

  // Two copies of one mermaid SVG share ids, and a marker reference can then resolve
  // to a hidden copy and drop the arrowheads, so such a target renders afresh
  // instead.
  function idsInUse(output, replacing) {
    var withId = output.querySelectorAll('[id]');
    for (var i = 0; i < withId.length; i++) {
      var el = document.getElementById(withId[i].id);
      if (el && !(replacing && replacing.contains(el))) return true;
    }
    return false;
  }

  function markRendered(target, renderer, ctx, output) {
    var err = target.querySelector(':scope > .hunkyard-render-error');
    if (err) err.remove();
    var pre = target.querySelector(':scope > .hunkyard-render-source');
    if (pre) pre.hidden = true;
    target.setAttribute('data-hunkyard-state', 'rendered');
    if (renderer.anchorFor && ctx.endLine) target.setAttribute('data-hunkyard-anchorable', '');
    addExpandButton(target, renderer, output);
  }

  function renderTarget(target) {
    var renderer = rendererOf(target);
    if (!renderer) return Promise.resolve();
    var gen = (target._hunkyardGen || 0) + 1;
    target._hunkyardGen = gen;
    target.setAttribute('data-hunkyard-theme', themeKey());
    var output = document.createElement('div');
    output.className = 'hunkyard-render-output';
    var ctx = targetContext(target, renderer, output);
    var key = cacheKey(renderer, ctx.source);
    var prev = target.querySelector(':scope > .hunkyard-render-output');
    var cached = cacheGet(key);
    if (cached && !idsInUse(cached, prev)) {
      var copy = cached.cloneNode(true);
      if (prev) prev.replaceWith(copy); else target.appendChild(copy);
      markRendered(target, renderer, ctx, copy);
      return Promise.resolve();
    }
    target.setAttribute('data-hunkyard-state', 'pending');
    // First render: the output is in the page while rendering, so renderers
    // can measure it. Re-render: the previous output stays until replaced.
    var old = target.querySelector(':scope > .hunkyard-render-output');
    if (!old) target.appendChild(output);
    return Promise.resolve().then(function () {
      return renderer.render(ctx.source, ctx);
    }).then(function (result) {
      if (target._hunkyardGen !== gen) return;
      if (typeof result === 'string') output.innerHTML = result;
      else if (result && result.nodeType) output.appendChild(result);
      if (old) old.replaceWith(output);
      markRendered(target, renderer, ctx, output);
      cachePut(key, output);
    }).catch(function (err) {
      if (target._hunkyardGen !== gen) return;
      console.warn('[hunkyard] renderer ' + renderer.name + ' failed:', err);
      showError(target, err);
    });
  }

  function wrapBareFences(root) {
    var codes = root.querySelectorAll('pre > code[class*="language-"]');
    for (var i = 0; i < codes.length; i++) {
      var code = codes[i];
      var pre = code.parentElement;
      if (pre.closest('.hunkyard-render') || pre.closest('.comment-form')) continue;
      var m = /(?:^|\s)language-([^\s]+)/.exec(code.className);
      var renderer = m && forFence(m[1]);
      if (!renderer) continue;
      var target = document.createElement('div');
      target.className = 'hunkyard-render';
      target.setAttribute('data-hunkyard-renderer', renderer.name);
      target.setAttribute('data-hunkyard-kind', 'fence');
      pre.replaceWith(target);
      pre.classList.add('hunkyard-render-source');
      target.appendChild(pre);
    }
  }

  function isStale(target) {
    return !target.hasAttribute('data-hunkyard-state') || target.getAttribute('data-hunkyard-theme') !== themeKey();
  }

  function needsRender(root) {
    var r = root || document;
    var targets = r.querySelectorAll('.hunkyard-render');
    for (var i = 0; i < targets.length; i++) if (isStale(targets[i])) return true;
    var codes = r.querySelectorAll('pre > code[class*="language-"]');
    for (var j = 0; j < codes.length; j++) {
      var pre = codes[j].parentElement;
      if (pre.closest('.hunkyard-render') || pre.closest('.comment-form')) continue;
      var m = /(?:^|\s)language-([^\s]+)/.exec(codes[j].className);
      if (m && forFence(m[1])) return true;
    }
    return false;
  }

  function renderAll(root) {
    var r = root || document;
    installAnchorClicks();
    wrapBareFences(r);
    var targets = r.querySelectorAll('.hunkyard-render');
    var pending = [];
    for (var i = 0; i < targets.length; i++) {
      if (isStale(targets[i])) pending.push(renderTarget(targets[i]));
    }
    return Promise.all(pending);
  }

  // The cache is keyed by theme, but clear it so a re-applied palette renders
  // afresh too.
  function rerenderAll(root) {
    outputCache.clear();
    var targets = (root || document).querySelectorAll('.hunkyard-render[data-hunkyard-state]');
    var pending = [];
    for (var i = 0; i < targets.length; i++) pending.push(renderTarget(targets[i]));
    return Promise.all(pending);
  }

  function anchorAt(target, element) {
    var renderer = rendererOf(target);
    if (!renderer || !renderer.anchorFor) return null;
    var ctx = targetContext(target, renderer, target.querySelector(':scope > .hunkyard-render-output'));
    if (!ctx.endLine) return null;
    var range;
    try { range = renderer.anchorFor(element, ctx); } catch (_) { return null; }
    if (!range || !(range.startLine >= 1)) return null;
    var s = Math.min(range.startLine, ctx.endLine);
    var e = Math.min(Math.max(range.endLine || s, s), ctx.endLine);
    var out = { startLine: s, endLine: e };
    if (typeof range.quote === 'string' && range.quote.trim()) {
      var first = ctx.startLine || 1;
      var text = String(ctx.source || '').split('\n').slice(s - first, e - first + 1).join('\n');
      if (text.indexOf(range.quote) !== -1) out.quote = range.quote;
    }
    return out;
  }

  function installAnchorClicks() {
    if (clickInstalled || typeof document === 'undefined') return;
    clickInstalled = true;
    document.addEventListener('click', function (e) {
      var el = e.target;
      if (!el || !el.closest || e.defaultPrevented || e.button !== 0) return;
      var output = el.closest('.hunkyard-render-output');
      var target = output && output.parentElement;
      if (!target || !target.classList.contains('hunkyard-render')) return;
      var sel = window.getSelection && window.getSelection();
      if (sel && !sel.isCollapsed && sel.toString().trim()) return;
      var range = anchorAt(target, el);
      if (!range) return;
      e.preventDefault();
      target.dispatchEvent(new CustomEvent('hunkyard:render-anchor', {
        bubbles: true,
        detail: { path: filePathOf(target), startLine: range.startLine, endLine: range.endLine, quote: range.quote || null },
      }));
    });
  }

  var api = {
    register: register,
    unregister: unregister,
    list: list,
    byName: byName,
    forFence: forFence,
    forFile: forFile,
    matchFile: matchFile,
    lineCount: lineCount,
    errorSummary: errorSummary,
    targetHTML: targetHTML,
    renderAll: renderAll,
    rerenderAll: rerenderAll,
    needsRender: needsRender,
    renderAs: renderAs,
    anchorAt: anchorAt,
  };

  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.renderers = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
