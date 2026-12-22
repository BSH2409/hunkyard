'use strict';
(function (root, factory) {
  const api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.agentProtocol = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {

  // Agent → Chrome
  const A2C = {
    AGENT_READY:        'agent-ready',
    AGENT_ERROR:        'agent-error',
    SELECTION:          'selection',
    REQUEST_ANCESTOR_MENU: 'request-ancestor-menu',
    PIN_CLICKED:        'pin-clicked',
    FOCUS_STATE:        'focus-state',
    ROUTE_CHANGE:       'route-change',
    PIN_RESOLUTION_RESULT: 'pin-resolution-result',
    VIEWPORT_APPLIED:   'viewport-applied',
    HOVERED_ANCESTOR_LEVEL: 'hovered-ancestor-level',
    SHORTCUT_KEY:       'shortcut-key',
    PIN_SCREENSHOT:     'pin-screenshot',
    ACTIVITY:           'activity',  // throttled interaction; keeps the review from pausing
    RECORDED_STEP:      'recorded-step',
  };

  // Chrome → Agent
  const C2A = {
    SET_MODE:           'set-mode',
    SELECT_PARENT:      'select-parent',
    COMMIT_ANCESTOR_SELECTION: 'commit-ancestor-selection',
    CANCEL_ANCESTOR_SELECTION: 'cancel-ancestor-selection',
    SET_PINS:           'set-pins',
    REQUEST_RESOLUTION: 'request-resolution',
    RELOAD_PAGE:        'reload-page',
    ENTER_REANCHOR_MODE: 'enter-reanchor-mode',
    SET_VIEWPORT:       'set-viewport',
    FLASH_MARKER:       'flash-marker',
    CANCEL_REANCHOR:    'cancel-reanchor',
    SET_MARKER_TABINDEX: 'set-marker-tabindex',
    KEEP_HIGHLIGHT:     'keep-highlight',
    SET_DRAFT_TARGETS:  'set-draft-targets',
    CAPTURE_PIN:        'capture-pin',
    CLEAR_HIGHLIGHT:    'clear-highlight',
    SET_STEP_RECORDING: 'set-step-recording',
  };

  const MESSAGE_TYPES = Object.freeze({ ...A2C, ...C2A });
  // The longest comment excerpt set-pins may carry into the reviewed page.
  const MAX_PIN_EXCERPT = 160;
  const STEP_RECORDING = Object.freeze({ durationMs: 30_000, maxSteps: 50 });
  const STEP_ACTIONS = ['Click', 'Focus', 'Tab', 'Enter', 'Escape'];
  const LABELED_STEP_TARGETS = ['dialog opener', 'dialog button', 'button', 'link'];
  const STEP_TARGETS = [...LABELED_STEP_TARGETS, 'dialog', 'password field', 'text field', 'form control', 'page'];

  function validStepLabel(target, label) {
    return LABELED_STEP_TARGETS.includes(target) && typeof label === 'string' &&
      label.length <= 120 && Array.from(label).length <= 60 && label.trim() === label &&
      /^[\p{L}\p{M}\p{N}][\p{L}\p{M}\p{N} &'’(),+_–—-]*$/u.test(label);
  }

  function isFiniteNumber(n) { return typeof n === 'number' && Number.isFinite(n); }
  function isString(v) { return typeof v === 'string'; }
  function isBool(v) { return typeof v === 'boolean'; }

  function validateMessage(msg) {
    if (!msg || typeof msg !== 'object') return { ok: false, reason: 'not-object' };
    if (!isString(msg.type)) return { ok: false, reason: 'no-type' };
    switch (msg.type) {
      case A2C.AGENT_READY:
      case A2C.ACTIVITY:
        return { ok: true };
      case A2C.RECORDED_STEP:
        return { ok: Number.isSafeInteger(msg.recording_id) && msg.recording_id > 0 &&
          STEP_ACTIONS.includes(msg.action) && STEP_TARGETS.includes(msg.target) &&
          (msg.label === undefined || validStepLabel(msg.target, msg.label)) };
      case C2A.SET_STEP_RECORDING:
        return { ok: Number.isSafeInteger(msg.recording_id) && msg.recording_id > 0 &&
          Number.isSafeInteger(msg.until) && msg.until >= 0 };
      case A2C.AGENT_ERROR:
        if (!isString(msg.kind)) return { ok: false, reason: 'agent-error.kind' };
        if (!isString(msg.message)) return { ok: false, reason: 'agent-error.message' };
        return { ok: true };
      case A2C.SELECTION: {
        const a = msg.dom_anchor;
        if (!a || typeof a !== 'object') return { ok: false, reason: 'selection.dom_anchor' };
        if (!isString(a.pathname) || !isString(a.css_selector)) return { ok: false, reason: 'selection.fields' };
        if (a.route_variant !== undefined && (!isString(a.route_variant) ||
            (a.route_variant && !/^[?#]/.test(a.route_variant)))) {
          return { ok: false, reason: 'selection.route_variant' };
        }
        if (!Array.isArray(a.tag_chain)) return { ok: false, reason: 'selection.tag_chain' };
        if (a.shadow_target_label !== undefined && !isString(a.shadow_target_label)) {
          return { ok: false, reason: 'selection.shadow_target_label' };
        }
        if (a.component_key !== undefined && (!isString(a.component_key) || a.component_key.length > 128)) {
          return { ok: false, reason: 'selection.component_key' };
        }
        if (!isString(a.outer_html)) return { ok: false, reason: 'selection.outer_html' };
        // NOTE: a.screenshot was required here until commits 3d29c41 +
        // b522df7 removed the screenshot field from DOMAnchor and stopped
        // populating it in the agent. The validator was not updated, so
        // every selection message after b522df7 was silently rejected by
        // the dispatcher (see live-mode.dispatch.js:19) — composer never
        // opened. Field dropped from validation; do NOT re-add without
        // also re-emitting from hunkyard-agent.js.
        if (!isFiniteNumber(a.viewport_width) || !isFiniteNumber(a.viewport_height)) return { ok: false, reason: 'selection.viewport' };
        if (a.area !== undefined) {
          const rect = a.area && a.area.bounds;
          if (!rect || a.css_selector || !['x', 'y', 'width', 'height'].every(key => Number.isInteger(rect[key])) ||
              rect.x < 0 || rect.y < 0 || rect.width < 1 || rect.height < 1 ||
              rect.x + rect.width > a.viewport_width || rect.y + rect.height > a.viewport_height) {
            return { ok: false, reason: 'selection.area' };
          }
        }
        if (msg.selection_id !== undefined && !isString(msg.selection_id)) return { ok: false, reason: 'selection.selection_id' };
        if (msg.parent_of !== undefined && !isString(msg.parent_of)) return { ok: false, reason: 'selection.parent_of' };
        if (msg.can_select_parent !== undefined && !isBool(msg.can_select_parent)) return { ok: false, reason: 'selection.can_select_parent' };
        if (msg.reanchor_for !== undefined && !isString(msg.reanchor_for)) {
          return { ok: false, reason: 'selection.reanchor_for' };
        }
        return { ok: true };
      }
      case A2C.PIN_SCREENSHOT: {
        if (!isString(msg.selection_id) || typeof msg.ok !== 'boolean') return { ok: false, reason: 'pin-screenshot.identity' };
        if (!msg.ok) return isString(msg.reason) ? { ok: true } : { ok: false, reason: 'pin-screenshot.reason' };
        if (!(msg.bytes instanceof ArrayBuffer)) return { ok: false, reason: 'pin-screenshot.bytes' };
        for (const key of ['width', 'height', 'scale', 'band_offset_y']) {
          if (!isFiniteNumber(msg[key])) return { ok: false, reason: 'pin-screenshot.' + key };
        }
        const r = msg.marker_rect;
        const v = msg.viewport;
        if (!r || !['x', 'y', 'width', 'height'].every(k => isFiniteNumber(r[k]))) return { ok: false, reason: 'pin-screenshot.marker_rect' };
        if (!v || !['width', 'height', 'scroll_x', 'scroll_y'].every(k => isFiniteNumber(v[k]))) return { ok: false, reason: 'pin-screenshot.viewport' };
        return { ok: true };
      }
      case A2C.PIN_RESOLUTION_RESULT: {
        if (!isString(msg.pin_id)) return { ok: false, reason: 'pin-resolution-result.pin_id' };
        if (msg.status !== 'resolved' && msg.status !== 'drifted-recoverable' && msg.status !== 'drifted') {
          return { ok: false, reason: 'pin-resolution-result.status' };
        }
        if (msg.rect !== undefined) {
          const r = msg.rect;
          if (!r || !isFiniteNumber(r.x) || !isFiniteNumber(r.y) || !isFiniteNumber(r.w) || !isFiniteNumber(r.h)) {
            return { ok: false, reason: 'pin-resolution-result.rect' };
          }
        }
        if (msg.recovered_via !== undefined && !isString(msg.recovered_via)) {
          return { ok: false, reason: 'pin-resolution-result.recovered_via' };
        }
        if (msg.pin_status !== undefined && msg.pin_status !== 'current' && msg.pin_status !== 'outdated') {
          return { ok: false, reason: 'pin-resolution-result.pin_status' };
        }
        return { ok: true };
      }
      case A2C.VIEWPORT_APPLIED:
        if (!isFiniteNumber(msg.width) || !isFiniteNumber(msg.height)) return { ok: false, reason: 'viewport-applied.size' };
        return { ok: true };
      case C2A.REQUEST_RESOLUTION:
      case C2A.RELOAD_PAGE:
        return { ok: true };
      case C2A.ENTER_REANCHOR_MODE:
        if (!isString(msg.pin_id)) return { ok: false, reason: 'enter-reanchor-mode.pin_id' };
        return { ok: true };
      case C2A.SET_VIEWPORT: {
        if (!isFiniteNumber(msg.width) || !isFiniteNumber(msg.height)) return { ok: false, reason: 'set-viewport.size' };
        if (msg.width <= 0 || msg.height <= 0) return { ok: false, reason: 'set-viewport.nonpositive' };
        return { ok: true };
      }
      case A2C.REQUEST_ANCESTOR_MENU:
        if (!Array.isArray(msg.options) || msg.options.length === 0) return { ok: false, reason: 'menu.options' };
        if (!msg.options.every(function (o) { return o && Number.isInteger(o.level) && o.level >= 0 && isString(o.label); })) {
          return { ok: false, reason: 'menu.option' };
        }
        if (!msg.pointer || !isFiniteNumber(msg.pointer.x) || !isFiniteNumber(msg.pointer.y)) return { ok: false, reason: 'menu.pointer' };
        return { ok: true };
      case A2C.PIN_CLICKED:
        if (!isString(msg.pin_id)) return { ok: false, reason: 'pin-clicked.id' };
        if (msg.target_id !== undefined && !isString(msg.target_id)) return { ok: false, reason: 'pin-clicked.target_id' };
        return { ok: true };
      case A2C.FOCUS_STATE:
        if (!isBool(msg.in_input)) return { ok: false, reason: 'focus-state.in_input' };
        return { ok: true };
      case A2C.SHORTCUT_KEY:
        if (!isString(msg.key) || !isString(msg.code)) return { ok: false, reason: 'shortcut-key.key' };
        if (!isBool(msg.ctrlKey) || !isBool(msg.altKey) || !isBool(msg.shiftKey) || !isBool(msg.metaKey)) {
          return { ok: false, reason: 'shortcut-key.modifiers' };
        }
        return { ok: true };
      case A2C.ROUTE_CHANGE:
        if (!isString(msg.pathname)) return { ok: false, reason: 'route-change.pathname' };
        if ((msg.search !== undefined && (!isString(msg.search) ||
            (msg.search !== '' && (!msg.search.startsWith('?') || msg.search.includes('#'))))) ||
            (msg.hash !== undefined && (!isString(msg.hash) || (msg.hash !== '' && !msg.hash.startsWith('#'))))) {
          return { ok: false, reason: 'route-change.variant' };
        }
        return { ok: true };
      case C2A.SET_MODE:
        if (msg.value !== 'navigate' && msg.value !== 'pin' && msg.value !== 'area') return { ok: false, reason: 'set-mode.value' };
        return { ok: true };
      case C2A.SELECT_PARENT:
        if (!isString(msg.selection_id) || !msg.selection_id) return { ok: false, reason: 'select-parent.selection_id' };
        return { ok: true };
      case C2A.COMMIT_ANCESTOR_SELECTION:
        if (!Number.isInteger(msg.level) || msg.level < 0) return { ok: false, reason: 'commit-ancestor.level' };
        return { ok: true };
      case C2A.CANCEL_ANCESTOR_SELECTION:
        return { ok: true };
      case C2A.SET_PINS:
        if (!Array.isArray(msg.pins)) return { ok: false, reason: 'set-pins.pins' };
        if (!msg.pins.every(pin => pin && (pin.excerpt === undefined ||
            (isString(pin.excerpt) && pin.excerpt.length <= MAX_PIN_EXCERPT)))) {
          return { ok: false, reason: 'set-pins.excerpt' };
        }
        if (msg.markers_hidden !== undefined && typeof msg.markers_hidden !== 'boolean') {
          return { ok: false, reason: 'set-pins.markers_hidden' };
        }
        return { ok: true };
      case A2C.HOVERED_ANCESTOR_LEVEL:
        if (!isFiniteNumber(msg.level)) return { ok: false, reason: 'hovered-ancestor-level.level' };
        return { ok: true };
      case C2A.FLASH_MARKER:
        if (!isString(msg.pin_id)) return { ok: false, reason: 'flash-marker.pin_id' };
        return { ok: true };
      case C2A.CANCEL_REANCHOR:
        return { ok: true };
      case C2A.SET_MARKER_TABINDEX:
        if (!isFiniteNumber(msg.value)) return { ok: false, reason: 'set-marker-tabindex.value' };
        return { ok: true };
      case C2A.SET_DRAFT_TARGETS:
        if (!isBool(msg.picking) || !Array.isArray(msg.anchors) || msg.anchors.length > 8 ||
            !msg.anchors.every(anchor => anchor && isString(anchor.pathname) &&
              isString(anchor.css_selector) && Array.isArray(anchor.tag_chain))) {
          return { ok: false, reason: 'set-draft-targets.anchors' };
        }
        return { ok: true };
      case C2A.CAPTURE_PIN: {
        const anchor = msg.dom_anchor;
        if (!isString(msg.selection_id) || !msg.selection_id || !anchor ||
            !isString(anchor.pathname) || !isString(anchor.css_selector) || !anchor.css_selector ||
            !Array.isArray(anchor.tag_chain) ||
            (anchor.route_variant !== undefined && !isString(anchor.route_variant))) {
          return { ok: false, reason: 'capture-pin.anchor' };
        }
        return { ok: true };
      }
      case C2A.KEEP_HIGHLIGHT:
        if (!isString(msg.selector) || msg.selector.length === 0) {
          return { ok: false, reason: 'keep-highlight.selector' };
        }
        if (msg.scroll !== undefined && !isBool(msg.scroll)) {
          return { ok: false, reason: 'keep-highlight.scroll' };
        }
        if (msg.dom_anchor !== undefined) {
          const anchor = msg.dom_anchor;
          if (!anchor || !isString(anchor.pathname) || anchor.css_selector !== msg.selector ||
              !Array.isArray(anchor.tag_chain)) {
            return { ok: false, reason: 'keep-highlight.dom_anchor' };
          }
        }
        return { ok: true };
      case C2A.CLEAR_HIGHLIGHT:
        if (msg.restore_selection !== undefined && !isString(msg.restore_selection)) {
          return { ok: false, reason: 'clear-highlight.restore_selection' };
        }
        return { ok: true };
      default:
        return { ok: false, reason: 'unknown-type' };
    }
  }

  return { MESSAGE_TYPES, A2C, C2A, STEP_RECORDING, validStepLabel, validateMessage };
});
