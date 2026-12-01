'use strict';
(function (root, factory) {
  const api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.pinFilter = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {
  function normalise(p) {
    if (!p || p === '/') return '/';
    return p.endsWith('/') ? p.slice(0, -1) : p;
  }
  function filterPinsForPath(pins, pathname, routeVariant = '') {
    if (!Array.isArray(pins) || !pathname) return [];
    var norm = normalise(pathname);
    // Resolved comments must not surface as pin markers on the proxied page —
    // the marker overlay paints whatever is in `set-pins`, so dropping
    // resolved pins here is the single source of truth for visibility.
    return pins.filter(p => p && p.dom_anchor && !p.dom_anchor.area && normalise(p.dom_anchor.pathname) === norm &&
      (!p.dom_anchor.route_variant || p.dom_anchor.route_variant === routeVariant) && !p.resolved);
  }
  return { filterPinsForPath };
});
