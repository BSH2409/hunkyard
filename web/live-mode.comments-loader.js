// live-mode.comments-loader.js — fetches the canonical live-mode
// comment list from the daemon and writes it onto state.comments.
//
// This module exists for one specific reason: `loadAllComments` used to
// derive its file list from `state.session.files`, which is only set once
// at boot. In live mode the very first `/api/session` returns
// `files: []` (the daemon doesn't add a FileEntry until the first pin
// POST). Subsequent reloads — `comments-changed` SSE after an agent reply,
// or `live-round-start` after a round bump — therefore short-circuited
// on `if (!files.length) return;` and left state.comments stale (most
// visibly: replies posted via `hunkyard comment --reply-to` between rounds
// stayed invisible until a full browser refresh).
//
// Fix: refetch /api/session before reading the file list, so we always
// see the daemon's current truth. The session payload is small and the
// reload is already user-triggered (SSE event or round transition), so
// the extra roundtrip is unconditionally cheap.
'use strict';
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.commentsLoader = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {

  var OPEN_FORM_FIELDS = ['_replyOpen', '_replyDraft', '_editOpen', '_editDraft', '_replyEdits'];

  // Open reply and edit forms live on the comment objects, so every reload
  // carries them over or it would close them and lose their text.
  function carryOpenForms(previous, loaded) {
    var byId = {};
    (previous || []).forEach(function (c) { if (c && c.id) byId[c.id] = c; });
    loaded.forEach(function (c) {
      var old = byId[c.id];
      if (!old) return;
      OPEN_FORM_FIELDS.forEach(function (key) {
        if (old[key] !== undefined) c[key] = old[key];
      });
    });
  }

  // create — returns { loadAllComments }.
  //
  // deps:
  //   state   — live state object (we read state.currentRound and write
  //             state.session + state.comments)
  //   shared  — window.hunkyard.shared (fetchJSON)
  function create(deps) {
    deps = deps || {};
    var state = deps.state;
    var shared = deps.shared;

    async function loadAllComments() {
      // Refresh session so a brand-new live daemon (which boots with
      // files: []) picks up file entries the daemon adds when pins are
      // created. Failing to refresh meant every comments-changed reload
      // was a no-op for live mode — the bug this module exists to fix.
      try {
        var freshSession = await shared.fetchJSON('/api/session');
        if (freshSession && typeof freshSession === 'object') {
          state.session = freshSession;
        }
      } catch (e) {
        // If /api/session is briefly unavailable (503 during a transition)
        // fall back to the stale session — better to render something than
        // wipe state.comments.
        if (typeof console !== 'undefined' && console.warn) {
          console.warn('[live-mode] session refresh failed:', e);
        }
      }

      var s = state.session || {};
      var files = (s.files || []).map(function (f) { return f.path; });
      if (!files.length) return;

      var results = await Promise.all(files.map(function (p) {
        return shared.fetchJSON('/api/file/comments?path=' + encodeURIComponent(p))
          .then(function (list) {
            if (!Array.isArray(list)) return [];
            return list.map(function (c) {
              // file_path is the session file key used by mutation APIs
              // (?path=). path is the iframe route for panel grouping.
              c.file_path = p;
              c.path = (c.dom_anchor && c.dom_anchor.pathname) || p;
              // Stamp _createdInRound from the persisted review_round so
              // the drift guard in handlePinResolutionResult survives
              // reloads (initial boot, SSE refresh,
              // refreshCommentsForRoute). Without this, navigating away
              // and back triggers a resolution scan whose results land
              // before route data settles, marking the just-created pin
              // as drifted.
              c._createdInRound = c.review_round || state.currentRound || 1;
              return c;
            });
          })
          .catch(function (e) {
            if (typeof console !== 'undefined' && console.warn) {
              console.warn('[live-mode] failed to load comments for', p, e);
            }
            return null;
          });
      }));
      // A page whose request failed keeps the comments shown now, with any
      // open form, until a request succeeds.
      var loaded = results.reduce(function (acc, list, i) {
        return acc.concat(list || (state.comments || []).filter(function (c) {
          return (c.file_path || c.path) === files[i];
        }));
      }, []);
      carryOpenForms(state.comments, loaded);
      state.comments = loaded;
    }

    return { loadAllComments: loadAllComments };
  }

  return { create: create, carryOpenForms: carryOpenForms };
});
