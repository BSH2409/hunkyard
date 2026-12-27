// Dependencies: window.hunkyard.renderers. mermaid.min.js (window.mermaid) is not
// part of the page: the first render injects it, so reviews without a diagram
// never download it.
(function () {
  'use strict';

  function options(theme) {
    var base = { startOnLoad: false, securityLevel: 'strict', suppressErrorRendering: true, look: 'classic' };
    if (!document.documentElement.dataset.hunkyardPalette) return Object.assign(base, { theme: theme === 'light' ? 'default' : 'dark' });
    var css = getComputedStyle(document.documentElement);
    var role = function (name) { return css.getPropertyValue('--hunkyard-palette-' + name).trim(); };
    return Object.assign(base, { theme: 'base', themeVariables: {
      darkMode: theme === 'dark', background: role('bg'),
      primaryColor: role('surface'), primaryTextColor: role('fg'), primaryBorderColor: role('border'),
      secondaryColor: role('elevated'), tertiaryColor: role('bg'), lineColor: role('muted'),
      textColor: role('fg'), mainBkg: role('surface'), nodeBorder: role('border'),
      edgeLabelBackground: role('bg'), fontFamily: css.getPropertyValue('--hunkyard-font-body').trim(),
    } });
  }

  var loading = null;

  function loadMermaid() {
    var ready = window.mermaid && typeof window.mermaid.render === 'function';
    if (ready) return Promise.resolve(window.mermaid);
    if (!loading) {
      loading = new Promise(function (resolve, reject) {
        var s = document.createElement('script');
        s.src = 'mermaid.min.js';
        s.onload = function () {
          if (window.mermaid && typeof window.mermaid.render === 'function') resolve(window.mermaid);
          else { loading = null; reject(new Error('Mermaid is not loaded')); }
        };
        s.onerror = function () {
          loading = null;
          s.remove();
          reject(new Error('Could not load mermaid.min.js'));
        };
        document.head.appendChild(s);
      });
    }
    return loading;
  }

  // mermaid.render shares global state (config, a scratch element), so
  // renders run one at a time.
  var queue = Promise.resolve();
  var seq = 0;

  function render(source, ctx) {
    var id = 'hunkyard-mermaid-' + (++seq);
    var run = queue.then(loadMermaid).then(function (m) {
      m.initialize(options(ctx.theme));
      return m.render(id, source);
    });
    queue = run.catch(function () { /* next render starts clean */ });
    return run.then(function (res) {
      ctx.container.innerHTML = res.svg;
      // Without accTitle/accDescr Mermaid leaves the diagram unnamed; name it
      // by its kind ("flowchart-v2" → "Flowchart diagram") for screen readers.
      var svg = ctx.container.querySelector('svg');
      if (svg && !svg.hasAttribute('aria-labelledby') && !svg.hasAttribute('aria-label')) {
        var kind = (svg.getAttribute('aria-roledescription') || '').replace(/-v\d+$/, '').replace(/[-_]/g, ' ');
        svg.setAttribute('aria-label', kind ? kind.charAt(0).toUpperCase() + kind.slice(1) + ' diagram' : 'Diagram');
      }
      if (typeof res.bindFunctions === 'function') res.bindFunctions(ctx.container);
    }, function (err) {
      // A failed render can leave its scratch node behind.
      var stray = document.getElementById('d' + id);
      if (stray) stray.remove();
      throw err;
    });
  }

  function escapeRegExp(s) {
    return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }

  // Ids Mermaid gives SVG elements: flowchart-A-0, classId-Foo-1, state-Idle-2
  // (optionally prefixed with the diagram id).
  var ELEMENT_ID = /(?:^|-)(?:flowchart|classId|state)-(.+)-\d+$/;

  function candidates(el, stop) {
    var ids = [];
    var texts = [];
    for (var n = el; n && n !== stop && n.nodeType === 1; n = n.parentNode) {
      var dataId = n.getAttribute('data-id');
      if (dataId) ids.push(dataId);
      var m = ELEMENT_ID.exec(n.getAttribute('id') || '');
      if (m) ids.push(m[1]);
      var text = (n.textContent || '').trim();
      if (text && text.length <= 200 && texts.indexOf(text) === -1) texts.push(text);
      if (n.tagName && n.tagName.toLowerCase() === 'svg') break;
    }
    return { ids: ids, texts: texts };
  }

  function lineMatching(lines, re) {
    for (var j = 0; j < lines.length; j++) {
      if (re.test(lines[j])) return { startLine: j + 1, endLine: j + 1 };
    }
    return null;
  }

  function anchorFor(el, ctx) {
    // Keep original line numbers, but ignore disabled definitions and labels.
    var lines = String(ctx.source || '').split('\n').map(function (line) {
      return /^\s*%%/.test(line) ? '' : line;
    });
    var c = candidates(el, ctx.container);
    for (var i = 0; i < c.ids.length; i++) {
      var id = '(^|[^\\w-])' + escapeRegExp(c.ids[i]);
      var found = lineMatching(lines, new RegExp(id + '\\s*(\\[|\\(|\\{|>|@\\{)')) ||
        lineMatching(lines, new RegExp(id + '($|[^\\w-])'));
      if (found) return found;
    }
    for (var k = 0; k < c.texts.length; k++) {
      for (var l = 0; l < lines.length; l++) {
        if (lines[l].indexOf(c.texts[k]) !== -1) return { startLine: l + 1, endLine: l + 1 };
      }
    }
    return null;
  }

  var fence = {
    kind: 'fence',
    name: 'mermaid',
    langs: ['mermaid'],
    render: render,
    zoomable: true,
  };

  var file = {
    kind: 'file',
    name: 'mermaid',
    label: 'Diagram',
    paths: ['*.mermaid', '*.mmd'],
    render: render,
    anchorFor: anchorFor,
    zoomable: true,
  };

  if (typeof window !== 'undefined' && window.hunkyard && window.hunkyard.renderers) {
    window.hunkyard.renderers.register(fence);
    window.hunkyard.renderers.register(file);
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = { fence: fence, file: file, anchorFor: anchorFor };
  }
})();
