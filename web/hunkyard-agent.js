// hunkyard-agent.js — runs inside the proxied (user app) origin. Communicates
// with the chrome (live page) via window.parent.postMessage. Origin and
// source are validated on every inbound message.
'use strict';
(function () {
  if (window.__hunkyardAgentBooted) return;
  window.__hunkyardAgentBooted = true;

  var protocol = window.hunkyard && window.hunkyard.agentProtocol;
  if (!protocol) {
    // Protocol script failed to load; tell the chrome so it can surface the
    // connection-unavailable state, then bail to avoid breaking the user app.
    try { window.parent.postMessage({ type: 'agent-error', kind: 'protocol-missing', message: 'Hunkyard agent protocol failed to load' }, '*'); } catch (_) {}
    return;
  }
  var A2C = protocol.A2C;
  var C2A = protocol.C2A;
  var validateMessage = protocol.validateMessage;

  var utils = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.anchorUtils;
  var scrollUtils = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.scrollUtils;
  var markersAPI = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.markers;
  var batcherAPI = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.batcher;
  var resolutionAPI = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.resolution;
  var ReanchorStateCtor = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.reanchorState && window.hunkyard.agent.reanchorState.ReanchorState;

  var _flashTimer = null; // Track flash-marker timeout to prevent stacking

  // Derive the API origin (where the chrome lives) from the agent <script> tag URL.
  // This is the only origin we accept inbound messages from and post to.
  function guessApiOriginFromAgentTag() {
    var scripts = document.querySelectorAll('script[src*="/hunkyard-agent.js"]');
    for (var i = 0; i < scripts.length; i++) {
      try { return new URL(scripts[i].src).origin; } catch (_) { /* ignore */ }
    }
    return null;
  }
  var expectedApiOrigin = guessApiOriginFromAgentTag();
  if (!expectedApiOrigin) {
    try { window.parent.postMessage({ type: 'agent-error', kind: 'origin-guess-failed', message: 'Hunkyard agent could not determine the API origin' }, '*'); } catch (_) {}
    return;
  }

  var state = {
    mode: 'navigate',
    pointer: { x: 0, y: 0 },
    overlayEl: null,
    pendingSelection: null,
    pendingAncestor: null,
    expectedApiOrigin: expectedApiOrigin,
    // Phase D
    overlay: null,            // { root, markersById }
    pins: [],                 // last set-pins payload (current pathname only)
    batcher: null,            // MutationBatcher instance
    observer: null,           // MutationObserver
    reanchor: ReanchorStateCtor ? new ReanchorStateCtor() : null,
    routePathname: '',
    routeVariant: '',
    unsafeDocumentScroll: scrollUtils
      ? scrollUtils.detectUnsafeDocumentScroll(document, window)
      : false,
  };
  window.__hunkyardAgentState = state;

  function postToParent(msg, transfer) {
    try { window.parent.postMessage(msg, expectedApiOrigin, transfer || []); } catch (_) { /* noop */ }
  }

  var stopStepRecording;
  function setStepRecording(id, until) {
    if (stopStepRecording) stopStepRecording();
    var remaining = Math.min(until - Date.now(), protocol.STEP_RECORDING.durationMs);
    if (remaining <= 0) return;
    var deadline = Date.now() + remaining;
    var count = 0;
    var events = ['click', 'focusin', 'keydown'];
    var timer = setTimeout(stop, remaining);
    function stop() {
      clearTimeout(timer);
      events.forEach(function (type) { document.removeEventListener(type, capture, true); });
      stopStepRecording = null;
    }
    function capture(event) {
      if (Date.now() >= deadline) { stop(); return; }
      if (!event.isTrusted || state.mode !== 'navigate' || event.repeat) return;
      var action = event.type === 'click' ? 'Click' : event.type === 'focusin' ? 'Focus' : event.key;
      if (!['Click', 'Focus', 'Tab', 'Enter', 'Escape'].includes(action)) return;
      var element = event.target;
      if (element.closest && element.closest('#hunkyard-marker-root, #hunkyard-agent-overlay')) return;
      var target = recordedStepTarget(element);
      postToParent({ type: A2C.RECORDED_STEP, recording_id: id, action: action, target: target.kind, label: target.label });
      if (++count >= protocol.STEP_RECORDING.maxSteps) stop();
    }
    stopStepRecording = stop;
    events.forEach(function (type) { document.addEventListener(type, capture, { capture: true, passive: true }); });
  }

  function recordedStepTarget(element) {
    if (!element.closest) return { kind: 'page' };
    var control = element.closest('button, a[href], input, textarea, select, [contenteditable="true"], [role="button"], [role="link"]');
    var inDialog = !!element.closest('dialog, [role="dialog"]');
    if (!control) return { kind: inDialog ? 'dialog' : 'page' };
    if (control.matches('button, [role="button"], a[href], [role="link"]')) {
      var kind = control.matches('a[href], [role="link"]') ? 'link' :
        control.getAttribute('aria-haspopup') === 'dialog' ? 'dialog opener' : inDialog ? 'dialog button' : 'button';
      var label;
      if (!element.isContentEditable && !control.isContentEditable &&
          !control.matches('input, textarea, select') && !control.querySelector('input, textarea, select, [contenteditable]')) {
        var name = (control.getAttribute('aria-label') || control.innerText || '').replace(/\s+/g, ' ').trim();
        if (protocol.validStepLabel(kind, name)) label = name;
      }
      return { kind: kind, label: label };
    }
    if (control.matches('input[type="password"]')) return { kind: 'password field' };
    if (control.matches('textarea, [contenteditable="true"], input:not([type]), input[type="text"], input[type="search"], input[type="email"], input[type="tel"], input[type="url"]')) return { kind: 'text field' };
    return { kind: 'form control' };
  }

  // Captures the page as it was when the element was picked; the review page
  // matches the result to its composer by selection_id.
  function capturePinScreenshot(selectionId, target, area, viewport) {
    var capture = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.capture;
    var marker = window.hunkyard && window.hunkyard.agent && window.hunkyard.agent.pinMarker;
    if (!capture || !marker || typeof window.snapdom !== 'function') {
      postToParent({ type: A2C.PIN_SCREENSHOT, selection_id: selectionId, ok: false, reason: 'capture-unavailable' });
      return;
    }
    capture.capturePin(target, {
      snapdom: window.snapdom,
      doc: document,
      win: window,
      drawMarker: marker.drawMarker,
      style: marker.MARKER_STYLE,
      area: area,
      viewport: viewport,
      exclude: ['#hunkyard-marker-root', '#hunkyard-agent-overlay'],
    }).then(function (shot) {
      var msg = Object.assign({ type: A2C.PIN_SCREENSHOT, selection_id: selectionId }, shot);
      postToParent(msg, shot.ok ? [shot.bytes] : []);
    });
  }

  function captureArea(bounds, pointer) {
    var viewport = { width: window.innerWidth, height: window.innerHeight,
      scroll_x: Math.round(window.scrollX), scroll_y: Math.round(window.scrollY) };
    var capture = window.hunkyard.agent.capture;
    var context = capture && capture.areaCaptureContext(bounds, document, window);
    var area = { bounds: bounds, scroll_x: viewport.scroll_x, scroll_y: viewport.scroll_y };
    if (context && context.target !== document.documentElement) {
      area.scroll_container = {
        selector: utils.cssSelectorFor(context.target, utils.findAnchorRoot(context.target)),
        scroll_x: Math.round(context.target.scrollLeft), scroll_y: Math.round(context.target.scrollTop),
      };
    }
    var selectionId = 'area_' + Date.now().toString(36) + '_' + Math.random().toString(36).slice(2, 8);
    postToParent({
      type: A2C.SELECTION, selection_id: selectionId, pointer: pointer,
      dom_anchor: { pathname: window.location.pathname, route_variant: window.location.search + window.location.hash,
        css_selector: '', tag_chain: [], outer_html: '', viewport_width: viewport.width, viewport_height: viewport.height, area: area },
    });
    capturePinScreenshot(selectionId, null, context, viewport);
  }

  // Interaction inside the app keeps the review from pausing. The parent
  // throttles its reports too; this only keeps the message rate low.
  (function forwardActivity() {
    var last = -Infinity;
    function onActivity() {
      var t = Date.now();
      if (t - last < 10000) return;
      last = t;
      postToParent({ type: A2C.ACTIVITY });
    }
    ['pointerdown', 'keydown', 'wheel', 'scroll', 'focusin'].forEach(function (type) {
      document.addEventListener(type, onActivity, { capture: true, passive: true });
    });
  })();

  // ---------- Phase D: marker overlay + MutationObserver ----------
  function bootMarkers() {
    // Marker CSS: try the iframe document host first (relative), then the
    // API origin. In live mode the iframe document is the user's app, so the
    // CSS comes from the API port fallback.
    function loadMarkerCss(url) {
      return fetch(url, { credentials: 'omit' })
        .then(function (res) { return res.ok ? res.text() : Promise.reject(); });
    }
    function injectMarkerCss(css) {
      if (!css) return;
      var style = document.createElement('style');
      style.setAttribute('data-hunkyard-marker-css', '1');
      style.textContent = css;
      document.head.appendChild(style);
    }
    try {
      // From Hunkyard itself: asking the reviewed app first put a failed
      // request in its logs on every page load.
      loadMarkerCss(expectedApiOrigin + '/agent-marker.css')
        .then(injectMarkerCss)
        .catch(function () { /* non-fatal */ });
    } catch (_) { /* ignore */ }
    if (markersAPI && markersAPI.createOverlay && document.body) {
      state.overlay = markersAPI.createOverlay(document);
    }
  }

  function repositionResolvedPins() {
    if (!state.overlay || !markersAPI) return;
    // An app that re-renders replaces the pinned element with a new one; find
    // the pins again by selector instead of hiding their markers.
    var replaced = false;
    state.overlay.markersById.forEach(function (m) {
      if (m.element && m.element.isConnected === false) replaced = true;
    });
    if (replaced) { resolveAllPins(); return; }
    // Every marker is placed or hidden: one whose element was not found has no
    // position and must not sit at the overlay's origin.
    var markers = [];
    state.overlay.markersById.forEach(function (m) {
      var found = m.status === 'resolved' || m.status === 'drifted-recoverable';
      markers.push({ target: found ? m.element || null : null, el: m.el });
    });
    var canCluster = state.mode === 'navigate' && !(state.reanchor && state.reanchor.armed) &&
      state.overlay.root.style.display !== 'none' && typeof HTMLElement.prototype.showPopover === 'function';
    markersAPI.applyRects(markers, window, state.overlay, canCluster);
  }

  // Pins not found yet, typically on a page that renders its content after
  // load; a DOM change may have brought their elements.
  function hasUnfoundPins() {
    var unfound = false;
    if (state.overlay) {
      state.overlay.markersById.forEach(function (m) { if (!m.element) unfound = true; });
    }
    return unfound;
  }

  function resolveAllPins() {
    if (!resolutionAPI || !state.overlay) return;
    resolutionAPI.resolveAllAndEmit({
      pins: state.pins,
      pathname: window.location.pathname,
      routeVariant: window.location.search + window.location.hash,
      document: document,
      win: window,
      utils: utils,
      post: postToParent,
      onResolved: function (pinId, element, status) {
        var m = state.overlay.markersById.get(pinId);
        if (m) { m.element = element; m.status = status; }
      },
    });
    repositionResolvedPins();
  }

  // Markers sit in page coordinates. Scrolling a panel inside the page or
  // resizing moves elements without changing the DOM, so re-measure then too,
  // once per frame. Capture catches scrolls of inner panels, which do not bubble.
  var repositionQueued = false;
  function queueReposition() {
    if (repositionQueued) return;
    repositionQueued = true;
    window.requestAnimationFrame(function () {
      repositionQueued = false;
      repositionResolvedPins();
    });
  }
  document.addEventListener('scroll', queueReposition, { capture: true, passive: true });
  window.addEventListener('resize', queueReposition, { passive: true });
  // Panels, menus and modals often open by toggling a class or attribute,
  // which the DOM observer does not watch; check again after a click and once
  // a transition or animation settles, so a marker hides under a panel that
  // now covers its element.
  ['click', 'transitionend', 'animationend'].forEach(function (type) {
    document.addEventListener(type, queueReposition, { capture: true, passive: true });
  });

  function startMutationLoop() {
    if (!batcherAPI || !batcherAPI.MutationBatcher) return;
    var batcher = new batcherAPI.MutationBatcher({
      onDrain: function (count, fullReresolve) {
        if (fullReresolve || hasUnfoundPins()) resolveAllPins();
        else repositionResolvedPins();
      },
    });
    state.batcher = batcher;
    if (typeof MutationObserver !== 'undefined' && document.body) {
      state.observer = new MutationObserver(function (records) { batcher.enqueue(records); });
      // Spec §Marker rendering: childList + subtree only. NO attribute observation.
      state.observer.observe(document.body, {
        childList: true,
        subtree: true,
        attributes: false,
      });
    }
  }

  function onSetPins(pins, markersHidden) {
    if (!state.overlay || !markersAPI) return;
    state.overlay.root.style.display = markersHidden ? 'none' : '';
    // Full rebuild semantics for v1.
    state.overlay.markersById.forEach(function (m) {
      if (m.el && m.el.parentElement) m.el.parentElement.removeChild(m.el);
    });
    state.overlay.markersById.clear();
    state.pins = Array.isArray(pins) ? pins.slice() : [];
    state.pins.forEach(function (pin, idx) {
      var el = markersAPI.makeMarker(document, pin, idx);
      function openThread() {
        postToParent({ type: A2C.PIN_CLICKED, pin_id: pin.thread_id || pin.id, target_id: pin.target_id });
      }
      el.addEventListener('click', openThread);
      el.addEventListener('keydown', function (e) {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          openThread();
        }
      });
      state.overlay.root.appendChild(el);
      if (state.mode === 'pin') el.setAttribute('tabindex', '-1');
      state.overlay.markersById.set(pin.id, {
        el: el, anchor: pin.dom_anchor, status: 'resolved', element: null,
      });
    });
    if (markersAPI.setMarkersPassThrough) markersAPI.setMarkersPassThrough(state.overlay.markersById, state.mode === 'pin');
    resolveAllPins();
  }

  function clearMarkersOnRouteChange() {
    if (!state.overlay) return;
    state.overlay.markersById.forEach(function (m) {
      if (m.el && m.el.parentElement) m.el.parentElement.removeChild(m.el);
    });
    state.overlay.markersById.clear();
    state.pins = [];
    markersAPI.applyRects([], window, state.overlay);
  }

  function notifyRouteChange() {
    var pathname = window.location.pathname;
    var search = window.location.search;
    var hash = window.location.hash;
    if (pathname === state.routePathname && search + hash === state.routeVariant) return;
    state.routePathname = pathname;
    state.routeVariant = search + hash;
    state.pendingSelection = null;
    state.pendingAncestor = null;
    clearMarkersOnRouteChange();
    // Element from prior route is gone; drop the sustained highlight so we
    // don't leak class state between SPA navigations.
    try { onClearHighlight(); } catch (_) {}
    postToParent({ type: A2C.ROUTE_CHANGE, pathname: pathname, search: search, hash: hash });
    if (state.batcher) {
      state.batcher.pause(200);
      setTimeout(function () { state.batcher.scheduleCatchUpIfNeeded(); }, 210);
    }
  }

  // Hook history events for SPA route detection.
  (function hookHistory() {
    try {
      var origPush = history.pushState;
      var origReplace = history.replaceState;
      history.pushState = function () {
        var r = origPush.apply(this, arguments);
        try { notifyRouteChange(); } catch (_) {}
        return r;
      };
      history.replaceState = function () {
        var r = origReplace.apply(this, arguments);
        try { notifyRouteChange(); } catch (_) {}
        return r;
      };
      window.addEventListener('popstate', notifyRouteChange);
      window.addEventListener('hashchange', notifyRouteChange);
    } catch (_) { /* ignore */ }
  })();

  // Boot Phase D pieces, then signal ready.
  if (document.body) {
    bootMarkers();
    startMutationLoop();
  } else {
    document.addEventListener('DOMContentLoaded', function () {
      bootMarkers();
      startMutationLoop();
    });
  }

  // Boot signal
  notifyRouteChange();
  postToParent({ type: A2C.AGENT_READY });

  // Inbound listener — strict origin + source guard.
  window.addEventListener('message', function (ev) {
    if (ev.source !== window.parent) return;
    if (ev.origin !== expectedApiOrigin) return;
    var v = validateMessage(ev.data);
    if (!v.ok) return;
    onCommand(ev.data);
  });

  function onCommand(msg) {
    switch (msg.type) {
      case C2A.SET_MODE: setMode(msg.value); break;
      case C2A.SELECT_PARENT: selectParent(msg.selection_id); break;
      case C2A.COMMIT_ANCESTOR_SELECTION: commitAncestor(msg.level); break;
      case C2A.CANCEL_ANCESTOR_SELECTION: cancelAncestor(); break;
      case C2A.SET_PINS: onSetPins(msg.pins, msg.markers_hidden); break;
      case C2A.REQUEST_RESOLUTION: resolveAllPins(); break;
      case C2A.RELOAD_PAGE: window.location.reload(); break;
      case C2A.ENTER_REANCHOR_MODE: onEnterReanchor(msg.pin_id); break;
      case C2A.SET_VIEWPORT: onSetViewport(msg.width, msg.height); break;
      case C2A.FLASH_MARKER: onFlashMarker(msg.pin_id); break;
      case C2A.CANCEL_REANCHOR: onCancelReanchor(); break;
      case C2A.SET_MARKER_TABINDEX: onSetMarkerTabindex(msg.value); break;
      case C2A.KEEP_HIGHLIGHT: onKeepHighlight(msg); break;
      case C2A.SET_DRAFT_TARGETS: onSetDraftTargets(msg); break;
      case C2A.SET_STEP_RECORDING: setStepRecording(msg.recording_id, msg.until); break;
      case C2A.CAPTURE_PIN: onCapturePin(msg); break;
      case C2A.CLEAR_HIGHLIGHT:
        onClearHighlight();
        if (msg.restore_selection && state.pendingSelection &&
            state.pendingSelection.id === msg.restore_selection) {
          var focusTarget = state.pendingSelection.focusTarget;
          if (focusTarget && focusTarget.isConnected) focusTarget.focus({ preventScroll: true });
          state.pendingSelection = null;
        }
        break;
      default: break;
    }
  }

  function onCapturePin(msg) {
    var anchor = msg.dom_anchor;
    var onRoute = anchor.pathname === window.location.pathname &&
      (!anchor.route_variant || anchor.route_variant === window.location.search + window.location.hash);
    var target = onRoute && utils.resolvePin(anchor, document).element;
    if (!target || !target.getClientRects().length || window.getComputedStyle(target).visibility === 'hidden') {
      postToParent({ type: A2C.PIN_SCREENSHOT, selection_id: msg.selection_id, ok: false,
        reason: onRoute ? 'target-unavailable' : 'route-changed' });
      return;
    }
    capturePinScreenshot(msg.selection_id, target);
  }

  // M11: keep an outline on the clicked element while the chrome's composer
  // is open so the user can see what they're commenting on. Auto-clears on
  // route change (the element is gone) and on explicit CLEAR_HIGHLIGHT
  // (Save/Cancel/Esc/dismiss).
  function onKeepHighlight(msg) {
    onClearHighlight(); // ensure only one element highlighted at a time
    var anchor = msg.dom_anchor;
    if (anchor && anchor.pathname !== window.location.pathname) return;
    if (anchor && anchor.route_variant && anchor.route_variant !== state.routeVariant) return;
    try {
      var el = anchor ? utils.resolvePin(anchor, document).element : document.querySelector(msg.selector);
      if (!el) return;
      el.classList.add('hunkyard-live-pending-highlight');
      state._pendingHighlightEl = el;
      // When chrome navigates to a comment (clicking its card / a deep-link)
      // it asks us to scroll the anchored element into view. The compose
      // path leaves scroll falsy — that element was just clicked and is
      // already on screen, so re-centring it would be jarring.
      // Navigation scroll uses container-aware scrolling + a visibility gate
      // so we don't disturb scroll-hijacking pages.
      if (msg.scroll && scrollUtils) {
        try {
          scrollUtils.scrollIntoNearestContainer(el, {
            win: window,
            doc: document,
            unsafeDocumentScroll: state.unsafeDocumentScroll,
          });
        } catch (_) { /* noop */ }
      }
      // Suppress the dashed hover overlay while the user is composing —
      // chasing the cursor at this point is just visual noise. Overlay
      // resumes on CLEAR_HIGHLIGHT (Save / Cancel / Esc / dismiss).
      state.suppressHover = true;
      hideOverlay();
    } catch (_) { /* invalid selector */ }
  }
  var draftTargetElements = [];
  function onSetDraftTargets(msg) {
    onClearHighlight();
    draftTargetElements = msg.anchors.filter(function (anchor) {
      return anchor.pathname === window.location.pathname &&
        (anchor.route_variant === undefined || anchor.route_variant === state.routeVariant);
    }).map(function (anchor) {
      return utils.resolvePin(anchor, document).element;
    }).filter(Boolean);
    draftTargetElements.forEach(function (element) {
      element.classList.add('hunkyard-live-pending-highlight');
    });
    state.pickingDraftTarget = msg.picking;
    state.suppressHover = !msg.picking;
    if (state.suppressHover) hideOverlay();
  }

  function onClearHighlight() {
    draftTargetElements.forEach(function (element) {
      element.classList.remove('hunkyard-live-pending-highlight');
    });
    draftTargetElements = [];
    state.pickingDraftTarget = false;
    var el = state._pendingHighlightEl;
    state.suppressHover = false;
    if (!el) return;
    try { el.classList.remove('hunkyard-live-pending-highlight'); } catch (_) {}
    state._pendingHighlightEl = null;
  }

  // Phase E: flash a marker for 1500ms when chrome activates a deep-link.
  function onFlashMarker(pinId) {
    var overlay = state.overlay;
    var byId = overlay && overlay.markersById;
    if (!byId) return;
    var entry = byId.get ? byId.get(pinId) : byId[pinId];
    if (!entry || !entry.el) return;
    try {
      if (_flashTimer) { clearTimeout(_flashTimer); _flashTimer = null; }
      entry.el.classList.add('hunkyard-live-marker--flash');
      _flashTimer = setTimeout(function () {
        _flashTimer = null;
        try { entry.el.classList.remove('hunkyard-live-marker--flash'); } catch (_) { /* noop */ }
      }, 1500);
    } catch (_) { /* noop */ }
  }

  // Phase E: chrome cancels an armed re-anchor (Esc).
  function onCancelReanchor() {
    if (!state.reanchor || !state.reanchor.armed) return;
    state.reanchor.disarm();
    try { document.documentElement.classList.remove('hunkyard-live-reanchor-active'); } catch (_) { /* noop */ }
    if (state.mode !== 'pin') {
      detachHoverListeners();
      detachClickCapture();
    }
    hideOverlay();
    repositionResolvedPins();
  }

  // Phase E: chrome flips marker tabindex when entering/leaving Pin mode so
  // Tab order follows the user's intent instead of trapping in the iframe.
  function onSetMarkerTabindex(value) {
    if (state.overlay && markersAPI && markersAPI.setMarkersTabindex) {
      markersAPI.setMarkersTabindex(state.overlay.markersById, String(value));
    } else {
      try {
        var nodes = document.querySelectorAll('.hunkyard-live-marker');
        for (var i = 0; i < nodes.length; i++) nodes[i].setAttribute('tabindex', String(value));
      } catch (_) { /* noop */ }
    }
  }

  function onEnterReanchor(pinId) {
    if (!state.reanchor) return;
    state.reanchor.arm(pinId);
    onClearHighlight();
    try { document.documentElement.classList.add('hunkyard-live-reanchor-active'); } catch (_) {}
    repositionResolvedPins();
    // Ensure click capture is active so the next click is consumed regardless
    // of current mode. We don't flip state.mode — the chrome's mode toggle is
    // independent of re-anchor capture (one-shot).
    if (state.mode !== 'pin') {
      attachHoverListeners();
      attachClickCapture();
    }
  }

  function onSetViewport(_w, _h) {
    // Iframe is resized externally by chrome; ack on the next animation frame
    // when window.innerWidth/Height reflect the new size.
    requestAnimationFrame(function () {
      postToParent({
        type: A2C.VIEWPORT_APPLIED,
        width: window.innerWidth,
        height: window.innerHeight,
      });
    });
  }

  // ---------- Mode state ----------
  var stopAreaPicker = null;
  function setMode(value) {
    if (value !== 'navigate' && value !== 'pin' && value !== 'area') return;
    if (state.mode === value) return;
    if (stopAreaPicker) { stopAreaPicker(); stopAreaPicker = null; }
    state.mode = value;
    if (value === 'pin') {
      attachHoverListeners();
      attachClickCapture();
    } else {
      detachHoverListeners();
      detachClickCapture();
    }
    updateCursor();
    if (value === 'area') stopAreaPicker = window.hunkyard.agent.area.start(window, captureArea);
    // Phase D: in Pin mode, suspend marker tabindex so Tab walks the app's focus order.
    if (state.overlay && markersAPI && markersAPI.setMarkersTabindex) {
      markersAPI.setMarkersTabindex(state.overlay.markersById, value === 'pin' ? '-1' : '0');
    }
    // Pin-mode: make markers pointer-events:none via a class on the overlay
    // root, so the hover overlay reads through to the element underneath the
    // numbered circle. Navigate mode keeps the markers clickable (deep-link).
    // CSS rule lives in agent-marker.css under .hunkyard-marker-root--pin-mode.
    if (state.overlay && state.overlay.root && state.overlay.root.classList) {
      state.overlay.root.classList.toggle('hunkyard-marker-root--pin-mode', value === 'pin');
      state.overlay.root.setAttribute('aria-hidden', String(value === 'pin'));
    }
    if (state.overlay && markersAPI && markersAPI.setMarkersPassThrough) {
      markersAPI.setMarkersPassThrough(state.overlay.markersById, value === 'pin');
    }
    repositionResolvedPins();
  }

  function updateCursor() {
    document.documentElement.style.cursor = state.mode === 'pin' ? 'crosshair' : '';
  }

  // ---------- Hover overlay ----------
  function ensureOverlay() {
    if (state.overlayEl) return state.overlayEl;
    var el = document.createElement('div');
    el.id = 'hunkyard-agent-overlay';
    el.style.cssText = [
      'position: fixed',
      'pointer-events: none',
      'border: 2px solid #2d7ff9',
      'background: rgba(45,127,249,0.08)',
      'z-index: 2147483600',
      'box-sizing: border-box',
      'transition: none',
      'display: none',
    ].join(';');
    document.documentElement.appendChild(el);
    state.overlayEl = el;
    return el;
  }

  function showOverlayFor(target) {
    var el = ensureOverlay();
    if (!target || !target.getBoundingClientRect) {
      el.style.display = 'none';
      return;
    }
    var r = target.getBoundingClientRect();
    if (r.width < 1 || r.height < 1) {
      el.style.display = 'none';
      return;
    }
    el.style.display = 'block';
    el.style.left = r.left + 'px';
    el.style.top = r.top + 'px';
    el.style.width = r.width + 'px';
    el.style.height = r.height + 'px';
  }

  function hideOverlay() {
    if (state.overlayEl) state.overlayEl.style.display = 'none';
  }

  function topElementAt(x, y) {
    var overlay = state.overlayEl;
    var prev = overlay && overlay.style.display;
    if (overlay) overlay.style.display = 'none';
    var el = document.elementFromPoint(x, y);
    if (overlay && prev) overlay.style.display = prev;
    return el;
  }

  function onPointerMove(ev) {
    if (!canPickElement()) return;
    if (state.suppressHover) return;
    state.pointer.x = ev.clientX;
    state.pointer.y = ev.clientY;
    var t = topElementAt(ev.clientX, ev.clientY);
    var deep = (t && t.shadowRoot) ? deepestElementFromEvent(ev) : null;
    var visual = (deep && isInShadowDOM(deep)) ? deep : t;
    showOverlayFor(visual);
  }

  function attachHoverListeners() {
    document.addEventListener('mousemove', onPointerMove, true);
  }
  function detachHoverListeners() {
    document.removeEventListener('mousemove', onPointerMove, true);
    hideOverlay();
  }

  // ---------- Shadow DOM detection ----------
  function isInShadowDOM(el) {
    var root = el && el.getRootNode && el.getRootNode();
    return !!(root && root !== document && root.nodeType === 11);
  }

  // ---------- DOMAnchor build + click capture ----------
  function buildDOMAnchorFor(el) {
    var root = utils.findAnchorRoot(el);
    return {
      pathname: window.location.pathname,
      route_variant: window.location.search + window.location.hash,
      css_selector: utils.cssSelectorFor(el, root),
      tag_chain: utils.tagChainFor(el, root),
      accessible_name: utils.accessibleNameFor(el),
      role: utils.roleFor(el),
      landmark: utils.landmarkFor(el),
      component_key: utils.componentKeyFor(el) || undefined,
      outer_html: utils.truncateOuterHTML(el.outerHTML || '', 2048),
      viewport_width: window.innerWidth,
      viewport_height: window.innerHeight,
      fingerprint: utils.elementFingerprint(el, window),
    };
  }

  // Walk an event's composedPath() to find the deepest Element. Browsers
  // retarget elementFromPoint() to the shadow host, so composedPath() is the
  // only way to detect that a real click landed inside a shadow tree.
  function deepestElementFromEvent(ev) {
    if (typeof ev.composedPath !== 'function') return null;
    var path = ev.composedPath();
    for (var i = 0; i < path.length; i++) {
      var n = path[i];
      if (n && n.nodeType === 1) return n;
    }
    return null;
  }

  function onClickCapture(ev) {
    // Re-anchor capture is one-shot and mode-independent: when the chrome has
    // armed re-anchor, the next click must be consumed regardless of whether
    // the user is in Pin or Navigate mode. (onEnterReanchor attaches the
    // capture transiently when mode === 'navigate'.)
    if (!canPickElement()) return;
    if (ev.button !== 0) return;
    var target = topElementAt(ev.clientX, ev.clientY);
    if (!target) return;
    ev.preventDefault();
    ev.stopPropagation();
    selectElement(target, { deep: deepestElementFromEvent(ev), pointer: { x: ev.clientX, y: ev.clientY } });
  }

  function selectElement(target, { deep, pointer, focusTarget, parentOf }) {
    var anchor = buildDOMAnchorFor(target);
    if (deep && deep !== target && isInShadowDOM(deep)) {
      anchor.shadow_target_label = (utils.accessibleNameFor(deep) || utils.roleFor(deep) ||
        deep.tagName.toLowerCase()).slice(0, 80);
    }
    showOverlayFor(target);
    state.pendingSelection = { target: target, anchor: anchor, pointer: pointer, focusTarget: focusTarget };
    emitSelection(parentOf);
  }

  function selectableParent(target) {
    var parent = target.parentElement;
    return parent === document.documentElement ? null : parent;
  }

  function selectParent(selectionId) {
    var selection = state.pendingSelection;
    if (!selection || selection.id !== selectionId) return;
    var target = selection.target.isConnected ? selection.target : utils.resolvePin(selection.anchor, document).element;
    var parent = target && selectableParent(target);
    if (!parent) {
      postToParent({ type: A2C.AGENT_ERROR, kind: 'selection', message: 'Select the element again to choose its parent.' });
      return;
    }
    selectElement(parent, {
      pointer: selection.pointer,
      focusTarget: selection.focusTarget,
      parentOf: selectionId,
    });
  }

  function canPickElement() {
    return state.mode === 'pin' || (state.reanchor && state.reanchor.armed);
  }

  function suppressWhilePicking(ev) {
    if (!canPickElement()) return;
    var t = ev.target;
    if (t && t.matches && t.matches('input,textarea,select')) return;
    ev.preventDefault();
    ev.stopPropagation();
  }
  function onSelectFocusedElement(ev) {
    if (!canPickElement() || ev.isComposing || ev.ctrlKey || ev.altKey || ev.metaKey) return;
    if (ev.key !== 'Enter' && ev.key !== ' ') return;
    var focused = deepestElementFromEvent(ev);
    if (!focused || isInputLike(focused)) return;
    var control = focused.closest('button,a[href],[role="button"],[role="link"],summary');
    if (!control) return;
    ev.preventDefault();
    ev.stopPropagation();
    if (ev.repeat) return;
    var target = isInShadowDOM(control) ? ev.target : control;
    var rect = control.getBoundingClientRect();
    selectElement(target, {
      deep: control,
      pointer: { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 },
      focusTarget: focused,
    });
  }

  function attachClickCapture() {
    document.addEventListener('click', onClickCapture, true);
    document.addEventListener('contextmenu', onContextMenu, true);
    document.addEventListener('submit', suppressWhilePicking, true);
    document.addEventListener('pointerdown', suppressWhilePicking, true);
    document.addEventListener('mousedown', suppressWhilePicking, true);
    document.addEventListener('keydown', onSelectFocusedElement, true);
  }
  function detachClickCapture() {
    document.removeEventListener('click', onClickCapture, true);
    document.removeEventListener('contextmenu', onContextMenu, true);
    document.removeEventListener('submit', suppressWhilePicking, true);
    document.removeEventListener('pointerdown', suppressWhilePicking, true);
    document.removeEventListener('mousedown', suppressWhilePicking, true);
    document.removeEventListener('keydown', onSelectFocusedElement, true);
  }

  // ---------- Selection emit ----------
  function emitSelection(parentOf) {
    if (!state.pendingSelection) return;
    var sel = state.pendingSelection;
    var selectionId = 'sel_' + Date.now().toString(36) + '_' + Math.random().toString(36).slice(2, 8);
    sel.id = selectionId;
    var msg = {
      type: A2C.SELECTION,
      selection_id: selectionId,
      dom_anchor: sel.anchor,
      pointer: sel.pointer,
      can_select_parent: !!selectableParent(sel.target),
    };
    if (parentOf) msg.parent_of = parentOf;
    // Phase D: if in re-anchor mode, attach reanchor_for and exit one-shot capture.
    if (state.reanchor && state.reanchor.armed) {
      var pinId = state.reanchor.consume();
      if (pinId) msg.reanchor_for = pinId;
      try { document.documentElement.classList.remove('hunkyard-live-reanchor-active'); } catch (_) {}
      // If we attached capture transiently for re-anchor (mode is navigate),
      // detach again so clicks resume normal app behavior.
      if (state.mode !== 'pin') {
        detachHoverListeners();
        detachClickCapture();
      }
      repositionResolvedPins();
    }
    postToParent(msg);
    capturePinScreenshot(selectionId, sel.target);
  }

  // ---------- Right-click ancestor menu ----------
  function labelFor(el) {
    var tag = (el.tagName || '').toLowerCase();
    if (el.id) return tag + '#' + el.id;
    var cls = el.className && typeof el.className === 'string'
      ? el.className.split(/\s+/).filter(Boolean)[0]
      : '';
    return cls ? tag + '.' + cls : tag;
  }

  function onContextMenu(ev) {
    if (state.mode !== 'pin') return;
    var target = topElementAt(ev.clientX, ev.clientY);
    if (!target) return;
    ev.preventDefault();
    ev.stopPropagation();
    var chain = utils.walkAncestors(target, document.body.contains(target) ? document.body : target);
    var options = chain.map(function (el, i) { return { level: i, label: labelFor(el) }; });
    state.pendingAncestor = { chain: chain };
    postToParent({
      type: A2C.REQUEST_ANCESTOR_MENU,
      options: options,
      pointer: { x: ev.clientX, y: ev.clientY },
    });
  }

  // Phase E: while an ancestor menu request is in flight, broadcast the
  // chain-level the user is currently hovering in the iframe so the chrome's
  // menu can preview-highlight the matching row.
  document.addEventListener('mousemove', function (ev) {
    if (!state.pendingAncestor) return;
    var t = topElementAt(ev.clientX, ev.clientY);
    if (!t) return;
    var chain = state.pendingAncestor.chain || [];
    for (var i = 0; i < chain.length; i++) {
      if (chain[i] === t || (chain[i] && chain[i].contains && chain[i].contains(t))) {
        if (state._lastHoveredLevel === i) return;
        state._lastHoveredLevel = i;
        postToParent({ type: A2C.HOVERED_ANCESTOR_LEVEL, level: i });
        return;
      }
    }
  }, true);

  function commitAncestor(level) {
    if (!state.pendingAncestor) return;
    var target = state.pendingAncestor.chain[level];
    if (!target) { state.pendingAncestor = null; return; }
    state.pendingAncestor = null;
    selectElement(target, { pointer: state.pointer });
  }

  function cancelAncestor() {
    state.pendingAncestor = null;
    hideOverlay();
  }

  // ---------- Focus state reporting ----------
  function isInputLike(el) {
    if (!el || !el.tagName) return false;
    var t = el.tagName.toUpperCase();
    if (t === 'INPUT' || t === 'TEXTAREA' || t === 'SELECT') return true;
    if (el.isContentEditable) return true;
    return false;
  }

  document.addEventListener('focusin', function (ev) {
    if (isInputLike(ev.target)) postToParent({ type: A2C.FOCUS_STATE, in_input: true });
  }, true);
  document.addEventListener('focusout', function (ev) {
    if (isInputLike(ev.target)) postToParent({ type: A2C.FOCUS_STATE, in_input: false });
  }, true);

  // The live target owns focus once a reviewer clicks into it, so shortcuts
  // registered by the review chrome cannot see these events. Relay safe key
  // details to the trusted parent, which resolves them against the reviewer's
  // configurable shortcut map. Do not steal typing or native interactive keys
  // from the page being reviewed.
  document.addEventListener('keydown', function (ev) {
    var cancelReanchor = ev.key === 'Escape' && state.reanchor && state.reanchor.armed;
    var cancelDraftTarget = ev.key === 'Escape' && state.pickingDraftTarget;
    if (ev.defaultPrevented || ev.repeat || ev.isComposing ||
        (!cancelReanchor && !cancelDraftTarget && isInputLike(ev.target))) return;
    if (cancelReanchor || cancelDraftTarget) {
      ev.preventDefault();
      ev.stopPropagation();
      if (cancelReanchor) onCancelReanchor();
    }
    var target = ev.target;
    if (target && target.closest && target.closest(
      'button, a[href], summary, [role="button"], [role="link"], [role="radio"], [role="checkbox"], [role="switch"], [role="tab"], [role="menuitem"], [role="option"], [role="slider"]'
    ) && [' ', 'Enter', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End'].indexOf(ev.key) !== -1) return;
    postToParent({
      type: A2C.SHORTCUT_KEY,
      key: ev.key,
      code: ev.code,
      ctrlKey: !!ev.ctrlKey,
      altKey: !!ev.altKey,
      shiftKey: !!ev.shiftKey,
      metaKey: !!ev.metaKey,
    });
  }, true);
})();
