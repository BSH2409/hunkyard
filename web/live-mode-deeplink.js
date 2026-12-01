'use strict';
(function (root, factory) {
  const api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.deeplink = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {
  const PIN_RE = /^#pin=([A-Za-z0-9_-]+)(?:&target=([A-Za-z0-9_-]+))?(?:&capture=([A-Za-z0-9_-]+))?$/;
  function parseDeepLink(fragment) {
    const match = PIN_RE.exec(fragment || '');
    if (!match) return null;
    const link = { pinId: match[1], targetId: match[2] || null };
    if (match[3]) link.captureId = match[3];
    return link;
  }
  function serializePinFragment(pinId, targetId, captureId) {
    return '#pin=' + encodeURIComponent(pinId) + (targetId ? '&target=' + encodeURIComponent(targetId) : '') +
      (captureId ? '&capture=' + encodeURIComponent(captureId) : '');
  }
  function anchorForTarget(pin, targetId) {
    if (!pin) return null;
    if (!targetId) return pin.dom_anchor || pin.domAnchor;
    const target = (pin.additional_targets || []).find(item => item.id === targetId);
    return target ? target.dom_anchor : null;
  }
  function shouldClearOnRouteChange(state, pathname, routeVariant = '') {
    if (!state) return false;
    const anchor = anchorForTarget(state.openPin, state.openPinTargetId);
    return !!anchor && (anchor.pathname !== pathname ||
      !!(anchor.route_variant && anchor.route_variant !== routeVariant));
  }
  return { parseDeepLink, serializePinFragment, anchorForTarget, shouldClearOnRouteChange };
});
