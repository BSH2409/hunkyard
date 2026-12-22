// live-route-utils.js — pure URL/route helpers shared by live-mode.js
// and Node-based tests. Browser path: <script src=...> attaches to
// window.hunkyard.liveUtils. Node path: module.exports.

(function (root, factory) {
  const api = factory();
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  root.hunkyard = root.hunkyard || {};
  root.hunkyard.liveUtils = api;
})(typeof window !== 'undefined' ? window : globalThis, function () {
  'use strict';

  function normaliseRoute(p) {
    if (!p) return '/';
    if (p === '/') return '/';
    if (p.endsWith('/')) return p.slice(0, -1);
    return p;
  }

  function groupCommentsByRoute(comments) {
    const m = new Map();
    for (const c of comments || []) {
      const key = normaliseRoute(c.path || '/');
      if (!m.has(key)) m.set(key, []);
      m.get(key).push(c);
    }
    return m;
  }

  return { normaliseRoute, groupCommentsByRoute };
});
