(function () {
  'use strict';

  // Tokenization runs in Pierre's worker pool (the same Shiki grammars and themes
  // as the diffs), so Hunkyard ships one highlighter and a long fence never blocks
  // the main thread.

  var getPool = null;
  var cache = new Map();
  var CACHE_LIMIT = 500;

  function remember(key, value) {
    cache.delete(key);
    cache.set(key, value);
    if (cache.size > CACHE_LIMIT) cache.delete(cache.keys().next().value);
  }
  var pending = new Map();
  // Results of the latest prime() calls, kept past LRU eviction until the
  // next task so the caller's synchronous build after `await prime()` reads
  // them even while other documents prime concurrently.
  var held = new Map();
  var generation = 0;

  function configure(options) {
    generation++;
    getPool = options && options.pool;
    cache.clear();
    pending.clear();
    held.clear();
    // Comment cards and the review conversation may survive a palette change.
    if (typeof document !== 'undefined' && document.body) {
      document.querySelectorAll('pre > code[data-hunkyard-code]').forEach(function(code) {
        code.removeAttribute('data-hunkyard-code');
      });
      upgrade(document.body);
    }
  }

  function escapeHtml(s) {
    return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }

  var FENCE_ALIASES = {
    '1c': 'bsl', actionscript: 'actionscript-3', arduino: 'cpp', delphi: 'pascal', dos: 'bat',
    fortran: 'fortran-free-form', gradle: 'groovy', heex: 'html', leex: 'html', lisp: 'common-lisp',
    mathematica: 'wolfram', vbscript: 'vb',
  };

  function normalize(lang) {
    var id = String(lang || '').trim().toLowerCase().split(/[\s{]/)[0];
    return FENCE_ALIASES[id] || id;
  }

  function cacheKey(code, lang) {
    return normalize(lang) + '\0' + code;
  }

  // Per-operation IDs prevent overlapping old/new theme generations from
  // sharing a Pierre cache entry (and avoid collisions between fence texts).
  var nextFileId = 0;

  function nodeHtml(node) {
    if (node.type === 'text') return escapeHtml(node.value);
    if (node.type !== 'element') return '';
    var inner = (node.children || []).map(nodeHtml).join('');
    if (node.tagName !== 'span') return inner;
    var style = node.properties && node.properties.style;
    return style ? '<span style="' + escapeHtml(String(style)) + '">' + inner + '</span>' : inner;
  }

  function linesFromResult(result, code) {
    var out = (result.code || []).map(nodeHtml);
    // Pierre renders the empty line after a trailing newline; a fence's
    // content always ends with one.
    if (code.endsWith('\n') && out.length > 0) out.pop();
    return out;
  }

  function tokenize(code, lang) {
    var started = generation;
    var key = cacheKey(code, lang);
    if (cache.has(key)) return Promise.resolve(cache.get(key));
    if (pending.has(key)) return pending.get(key);
    var id = normalize(lang);
    if (!id || !getPool) {
      remember(key, null);
      return Promise.resolve(null);
    }
    var file = { name: 'fence', contents: code, cacheKey: 'hunkyard-fence:' + (++nextFileId), lang: id };
    var pool = null;
    var p = Promise.resolve(getPool()).then(function(ready) {
      pool = ready;
      if (!pool) throw new Error('no worker pool');
      return pool.primeFileHighlightCache(file);
    }).then(function() {
      var res = pool.getFileResultCache(file);
      var out = res && res.result ? linesFromResult(res.result, code) : null;
      pool.evictFileFromCache(file.cacheKey);
      if (started === generation) remember(key, out);
      return out;
    }, function() {
      if (started === generation) remember(key, null);
      return null;
    });
    pending.set(key, p);
    return p.finally(function() { if (pending.get(key) === p) pending.delete(key); });
  }

  function prime(fences) {
    fences = fences || [];
    var started = generation;
    return Promise.all(fences.map(function(f) { return tokenize(f.code, f.lang); })).then(function(results) {
      if (started !== generation) return results;
      var keys = fences.map(function(f, i) {
        var key = cacheKey(f.code, f.lang);
        held.set(key, results[i]);
        return key;
      });
      setTimeout(function() {
        keys.forEach(function(key, i) { if (held.get(key) === results[i]) held.delete(key); });
      }, 0);
      return results;
    });
  }

  function lines(code, lang) {
    var key = cacheKey(code, lang);
    return held.get(key) || cache.get(key) || null;
  }

  function html(code, lang) {
    var out = lines(code, lang);
    return out ? out.join('\n') + '\n' : '';
  }

  // Comment HTML is sanitised, so token styles are added after mounting.
  function upgrade(root) {
    if (!root || !root.querySelectorAll) return;
    // Renderer targets (mermaid, math) replace their source with the
    // rendering, and their languages have no grammar: leave them alone.
    var blocks = root.querySelectorAll('pre:not(.hunkyard-render-source) > code[class*="language-"]:not([data-hunkyard-code])');
    Array.prototype.forEach.call(blocks, function(code) {
      var m = /(?:^|\s)language-([^\s]+)/.exec(code.className);
      if (!m) return;
      var text = code.textContent;
      var started = generation;
      code.setAttribute('data-hunkyard-code', 'pending');
      tokenize(text, m[1]).then(function(out) {
        if (started !== generation) return;
        if (!out || code.textContent !== text) {
          code.setAttribute('data-hunkyard-code', 'plain');
          return;
        }
        code.innerHTML = out.join('\n');
        code.classList.add('hunkyard-code');
        code.setAttribute('data-hunkyard-code', 'highlighted');
      });
    });
  }

  var api = {
    configure: configure,
    prime: prime,
    lines: lines,
    html: html,
    upgrade: upgrade,
    linesFromResult: linesFromResult,
  };

  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.codeHighlight = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
