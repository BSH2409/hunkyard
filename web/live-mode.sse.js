'use strict';
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.sse = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {

  function create(deps) {
    deps = deps || {};
    var state = deps.state;
    var pinsByRoute = deps.pinsByRoute || function () { return {}; };
    var scheduleResolutionForPath = deps.scheduleResolutionForPath || function () {};
    var announceLive = deps.announceLive || function () {};
    var setUIState = deps.setUIState || function () {};
    var reloadComments = deps.reloadComments || function () { return Promise.resolve(); };
    var refreshChecklist = deps.refreshChecklist || function () { return Promise.resolve(); };
    var loadQuestions = deps.loadQuestions || function () { return Promise.resolve(); };
    var reloadIframe = deps.reloadIframe || function () {};

    var reloadInFlight = null;
    var reloadPending = false;
    function applyCommentsChanged() {
      if (reloadInFlight) {
        reloadPending = true;
        return reloadInFlight;
      }
      reloadInFlight = Promise.resolve()
        .then(function () { return reloadComments(); })
        .catch(function (err) {
          // Don't break the SSE stream if a reload throws — log and move on.
          if (typeof console !== 'undefined' && console.warn) {
            console.warn('[live-mode] comments-changed reload failed:', err);
          }
        })
        .then(function () {
          reloadInFlight = null;
          if (reloadPending) {
            reloadPending = false;
            return applyCommentsChanged();
          }
          return null;
        });
      return reloadInFlight;
    }

    function applyRoundStart(roundN) {
      state.currentRound = roundN;
      state.resolutionCache = {};
      state.userActedThisRound = false;
      var by = pinsByRoute();
      Object.keys(by).forEach(function (path) {
        by[path].forEach(function (p) { p._roundResolved = false; });
      });
      var rcEl = (typeof document !== 'undefined' && document.getElementById)
        ? document.getElementById('liveRoundCounter')
        : null;
      if (rcEl) rcEl.textContent = roundN > 1 ? 'Round #' + roundN : '';
      setUIState('reviewing');
      // A comments-changed event for a reply posted during the previous round can race
      // with this re-render. Pulling fresh state here makes it authoritative regardless
      // of event timing.
      applyCommentsChanged();
      // TODO: skip the reload if a comment composer is currently focused and dirty.
      // Always-reload is safe for now because round transitions are agent-driven, not
      // user-driven.
      reloadIframe();
      scheduleResolutionForPath(state.currentRoute || '/');
      if (typeof document !== 'undefined' && document.visibilityState !== 'visible') {
        if (state.notifyRoundReady) state.notifyRoundReady();
        else if (state.setTabBadge) state.setTabBadge();
      }
      announceLive('Round ' + roundN + ' started.');
    }

    function showLiveDisconnected() {
      if (typeof window === 'undefined') return;
      var shared = window.hunkyard && window.hunkyard.shared;
      if (shared && typeof shared.showDisconnected === 'function') {
        shared.showDisconnected();
      }
    }

    function install() {
      if (typeof window === 'undefined') return;
      if (!window.hunkyard || !window.hunkyard.sse) return;
      var conn = window.hunkyard.sse.createSSE('/api/events', {
        'live-round-start': function (data) {
          if (!data || typeof data.round !== 'number') return;
          applyRoundStart(data.round);
        },
        'comments-changed': function () {
          // The payload is informational only — we always re-fetch the canonical list so we
          // don't have to mirror reconciliation rules client-side.
          applyCommentsChanged();
        },
        'review-checklist-changed': refreshChecklist,
        'decisions-changed': loadQuestions,
        'server-shutdown': function () {
          conn.close();
          if (deps.onReviewUnavailable) deps.onReviewUnavailable();
          if (deps.onServerStopped) deps.onServerStopped();
          showLiveDisconnected();
        },
        'paused': function (data) {
          if (deps.onReviewUnavailable) deps.onReviewUnavailable();
          var info = {};
          try { info = data && data.content ? JSON.parse(data.content) : {}; } catch (e) { info = {}; }
          var shared = window.hunkyard && window.hunkyard.shared;
          if (shared && typeof shared.showPaused === 'function') shared.showPaused(info);
        },
      }, {
        onOpen: function () { return Promise.all([refreshChecklist(), loadQuestions()]); },
      });
      return conn;
    }

    return {
      applyRoundStart: applyRoundStart,
      applyCommentsChanged: applyCommentsChanged,
      install: install,
    };
  }

  return { create: create };
});
