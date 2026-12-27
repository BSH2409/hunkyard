// live-mode.panel-render.js — comments-panel rendering, filter pill,
// expand-all toggle, panel show/hide + unresolved badge, panel resize.
//
// All concerns scoped to the right-side comments panel live here. The
// installer + render functions are exposed as factories that close over a
// `deps` bundle supplied by live-mode.js (state, els, refresh helpers,
// shared utils). This keeps the module side-effect free until the
// controller wires it up.
'use strict';
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.panelRender = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {

  // create — returns an object exposing render functions and an installer
  // suitable for live-mode.js's installer registry.
  //
  // deps:
  //   state          — window.hunkyard.live state object
  //   els            — element cache (panelBody, commentsPanel)
  //   utils          — window.hunkyard.liveUtils (groupCommentsByRoute)
  //   shared         — window.hunkyard.shared (settings, indicators)
  //   refreshPanel   — () => void
  function create(deps) {
    deps = deps || {};
    var state = deps.state;
    var els = deps.els;
    var utils = deps.utils;
    var shared = deps.shared;
    var refreshPanel = deps.refreshPanel || function () {};
    var threadSearch;
    var currentPageFilter;
    var unreadFilter;
    var nextUnreadButton;
    var previousUnreadButton;
    var nextUnreadThread;
    var previousUnreadThread;
    var readingThreadId = null;
    var seenReplyIds = new Set();
    var seenRepliesKey;
    var checklistEl;
    var checklistSignature;
    var checklistProgressEl;
    var checklistReviewedIds = new Set();
    var checklistPages = new Map(); // item id → page URL, for items that open a page

    // Build the deps bundle once per render — buildCommentCard wants a
    // markdown-it instance + a few helpers. Code-review's app.js wires these
    // to its own module-scoped state; live mode supplies its own bundle.
    var _liveCardDeps = null;
    function getCardDeps() {
      if (_liveCardDeps) return _liveCardDeps;
      var helpers = (window.hunkyard && window.hunkyard.commentCardHelpers) || {};
      var commentMd = null;
      try {
        if (typeof window.markdownit === 'function') {
          // Same options as code review's comment renderer: fenced code
          // renders plain (code review upgrades it with Shiki afterwards).
          commentMd = window.markdownit({
            html: true,
            linkify: true,
            typographer: true,
          });
          commentMd.disable('replacements');
          commentMd.renderer.rules.image = function (tokens, idx, options, _env, self) {
            var token = tokens[idx];
            var srcIdx = token.attrIndex('src');
            if (srcIdx >= 0) {
              var src = token.attrs[srcIdx][1];
              if (!/^https?:\/\/|^data:|^\//.test(src) && /^attachments\//.test(src)) {
                token.attrs[srcIdx][1] = '/api/' + src;
              }
            }
            return self.renderToken(tokens, idx, options);
          };
          var renderCommentMarkdown = commentMd.render.bind(commentMd);
          commentMd.render = function (src, env) {
            src = window.hunkyard.commentHtml.normalizeCommentMarkdown(src);
            return window.hunkyard.commentHtml.sanitize(renderCommentMarkdown(src, env));
          };
        }
      } catch (_) {}
      _liveCardDeps = {
        commentMd: commentMd,
        formatTime: helpers.formatTime || function () { return ''; },
        authorColorIndex: helpers.authorColorIndex || function () { return 0; },
        getReviewRound: function () {
          return (state.session && state.session.review_round) || 0;
        },
        findThread: findThread,
        getCollapseOverride: function (id) {
          return state.liveCollapseOverrides.has(id)
            ? state.liveCollapseOverrides.get(id)
            : undefined;
        },
        setCollapseOverride: function (id, val) {
          state.liveCollapseOverrides.set(id, val);
          updateExpandAllButton();
          if (!val) markRepliesRead(findThread(id));
        },
        iconChevron: '<svg viewBox="0 0 16 16" fill="currentColor" width="16" height="16"><path d="M12.78 5.22a.75.75 0 0 1 0 1.06l-4.25 4.25a.75.75 0 0 1-1.06 0L3.22 6.28a.75.75 0 0 1 1.06-1.06L8 8.94l3.72-3.72a.75.75 0 0 1 1.06 0Z"/></svg>',
        // Icon SVGs — kept byte-equivalent to code-review's ICON_* constants
        // in app.js so the live-mode action buttons inherit the exact same
        // visual treatment via the shared .comment-actions / .resolve-btn CSS.
        iconEdit: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z"/><path d="m15 5 4 4"/></svg>',
        iconDelete: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/></svg>',
        iconResolve: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="20 6 9 17 4 12"/></svg>',
        iconUnresolve: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 0 1 9-9 9 9 0 0 1 6.36 2.64M21 12a9 9 0 0 1-9 9 9 9 0 0 1-6.36-2.64"/><polyline points="21 3 21 8 16 8"/><polyline points="3 21 3 16 8 16"/></svg>',
        iconReply: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="9 17 4 12 9 7"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/></svg>',
      };
      return _liveCardDeps;
    }

    // Granular-update bookkeeping for renderCommentsPanel. Maps keyed by
    // commentId / route point at the live DOM nodes so subsequent renders can
    // diff (insert / move / replace / remove) instead of doing a full
    // panelBody rebuild. The full-rebuild path was visibly flickering, losing
    // scroll position, and — worst — stealing focus from any open composer
    // when an unrelated pin's reply submitted in parallel (because the
    // textarea's DOM node was thrown away on every comments-changed event).
    //
    // Mirrors the per-card upsert pattern used by code-review's panel render
    // in app.js, adapted to live-mode's group-by-route layout.
    var _cardEntries = new Map();   // id -> { wrapper, sig, route, isPin }
    var _groupEntries = new Map();  // route -> { group, cards }
    // Track the current empty/filtered-empty state node so we can swap it
    // for the populated tree (and back) without leaking either kind.
    var _emptyEl = null;

    function clearPanelBookkeeping() {
      _cardEntries.clear();
      _groupEntries.clear();
      _emptyEl = null;
    }

    function showEmptyState(msg) {
      if (!els.panelBody) return;
      // Tear down any populated tree before mounting the empty placeholder.
      while (els.panelBody.firstChild) els.panelBody.removeChild(els.panelBody.firstChild);
      clearPanelBookkeeping();
      var empty = document.createElement('div');
      empty.className = 'comments-panel-empty';
      empty.textContent = msg;
      els.panelBody.appendChild(empty);
      _emptyEl = empty;
      updateExpandAllButton();
    }

    // Stable signature of every comment field that affects rendering. Two
    // comments with the same signature produce byte-identical DOM, so we can
    // safely reuse the existing wrapper instead of rebuilding it. Anything
    // that changes the rendered card MUST be reflected here.
    function commentSignature(c, isPin, reviewRound) {
      var anchor = c.dom_anchor || null;
      var anchorKey = anchor
        ? (anchor.pathname || '') + '|' +
          (anchor.accessible_name || '') + '|' +
          (anchor.shadow_target_label || '') + '|' +
          ((anchor.tag_chain && anchor.tag_chain.join('>')) || '') + '|' +
          (anchor.outer_html || '')
        : '';
      var replies = '';
      if (c.replies && c.replies.length) {
        for (var i = 0; i < c.replies.length; i++) {
          var r = c.replies[i] || {};
          replies += (r.id || '') + ':' + (r.body || '') + ':' + (r.author || '') + ':' + (r.created_at || '') + ':' + (r.updated_at || '') + '|';
        }
      }
      return [
        c.id || '',
        c.pin_number || '',
        isPin ? '1' : '0',
        c.body || '',
        c.author || '',
        c.resolved ? '1' : '0',
        c.label || '',
        c.blocking ? '1' : '0',
        c.created_at || '',
        c.updated_at || '',
        c.review_round == null ? '' : c.review_round,
        c.pin_status || '',
        reviewRound,
        // Draft text is left out: typing must not rebuild the card and take
        // the caret away; the open flags decide whether a composer shows.
        c._replyOpen ? '1' : '0',
        c._editOpen ? '1' : '0',
        Object.keys(c._replyEdits || {}).join(','),
        anchorKey,
        (c.pin_screenshot && c.pin_screenshot.file) || '',
        (c.pin_captures || []).length,
        JSON.stringify(c.additional_targets || []),
        JSON.stringify(c.source_targets || []),
        JSON.stringify(c.recorded_steps || []),
        JSON.stringify(c.step_recordings || []),
        JSON.stringify((c.related_thread_ids || []).map(function (id) {
          var thread = findThread(id);
          return [id, thread && thread.pin_number];
        })),
        replies,
      ].join('\x1f');
    }

    function buildPinCard(c, cardDeps) {
      var rowMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.row;
      if (rowMod && typeof rowMod.renderLivePinRow === 'function') {
        return rowMod.renderLivePinRow(c, cardDeps);
      }
      // Row module not loaded — fall through to buildCommentCard directly.
      var ccMod = window.hunkyard && window.hunkyard.commentCard;
      if (ccMod && typeof ccMod.buildCommentCard === 'function') {
        var pathname = (c.dom_anchor && c.dom_anchor.pathname) || '/';
        var parts = ccMod.buildCommentCard(c, pathname, {
          wrapperClass: 'comment-block panel-comment-block hunkyard-live-comment-row-wrap',
          deps: cardDeps,
        });
        return parts.wrapper;
      }
      return buildFallbackCard(c, (c.dom_anchor && c.dom_anchor.pathname) || '/');
    }

    function buildFallbackCard(c, route) {
      var body = (c.body || '').replace(/\s+/g, ' ').trim();
      var excerpt = body.length > 200 ? body.slice(0, 200) + '…' : body;
      var fb = document.createElement('div');
      fb.className = 'comment-card';
      fb.dataset.liveRoute = route;
      fb.dataset.id = String(c.id || '');
      fb.tabIndex = 0;
      fb.setAttribute('role', 'button');
      if (c.resolved) fb.dataset.resolved = 'true';
      var fbBody = document.createElement('div');
      fbBody.className = 'comment-card-body';
      fbBody.textContent = excerpt;
      fb.appendChild(fbBody);
      var meta = document.createElement('div');
      meta.className = 'comment-card-meta';
      meta.style.cssText = 'font-size:11px;color:var(--hunkyard-editor-fg-muted);display:flex;gap:8px';
      var who = document.createElement('span');
      who.textContent = c.author || '';
      meta.appendChild(who);
      if (c.resolved) {
        var resolvedTag = document.createElement('span');
        resolvedTag.style.color = 'var(--hunkyard-green)';
        resolvedTag.textContent = 'resolved';
        meta.appendChild(resolvedTag);
      }
      fb.appendChild(meta);
      return fb;
    }

    function ensureGroup(route, insertBeforeNode) {
      var entry = _groupEntries.get(route);
      if (entry) return entry;
      var group = document.createElement('div');
      group.className = 'comments-panel-file-group';
      group.dataset.liveRoute = route;
      var name = document.createElement('div');
      name.className = 'comments-panel-file-name';
      name.textContent = route;
      group.appendChild(name);
      var cards = document.createElement('div');
      cards.className = 'comments-panel-file-cards';
      group.appendChild(cards);
      els.panelBody.insertBefore(group, insertBeforeNode || null);
      entry = { group: group, cards: cards };
      _groupEntries.set(route, entry);
      return entry;
    }

    function findPageTarget(thread) {
      var targets = [{ dom_anchor: thread.dom_anchor }].concat(thread.additional_targets || []);
      return targets.find(function (target) {
        var anchor = target.dom_anchor;
        return anchor && utils.normaliseRoute(anchor.pathname || thread.path) === state.currentRoute &&
          (!anchor.route_variant || anchor.route_variant === state.currentRouteVariant);
      });
    }

    function restoreSeenReplies() {
      if (!seenRepliesKey) return;
      try {
        seenReplyIds = new Set(JSON.parse(window.localStorage.getItem(seenRepliesKey) || '[]'));
      } catch (_) {}
    }

    function hasUnreadReply(reply) {
      return reply && reply.id && reply.author_kind === 'agent' && !seenReplyIds.has(reply.id);
    }

    function markRepliesRead(thread) {
      if (!thread) return false;
      restoreSeenReplies();
      var unread = (thread.replies || []).filter(hasUnreadReply);
      if (unread.length) {
        unread.forEach(function (reply) { seenReplyIds.add(reply.id); });
        if (seenRepliesKey) {
          try {
            window.localStorage.setItem(seenRepliesKey, JSON.stringify(Array.from(seenReplyIds)));
          } catch (_) {}
        }
      }
      var previousThreadId = readingThreadId;
      if (unread.length) readingThreadId = thread.id;
      else if (readingThreadId !== thread.id) readingThreadId = null;
      if (unread.length || previousThreadId !== readingThreadId) refreshPanel();
      return unread.length > 0;
    }

    function readThread(thread) {
      if (!state.commentsPanelOpen || !thread) return;
      var entry = _cardEntries.get(String(thread.id));
      if (!entry) return;
      var card = entry.wrapper.querySelector('.comment-card');
      if (markRepliesRead(thread) && card && card.classList.contains('collapsed')) {
        card.querySelector('.comment-collapse-btn').click();
      }
    }

    function hasThreadSearchMatch(thread, terms) {
      var chipLabel = window.hunkyard.live.row.chipLabel;
      var fields = [thread.body].concat((thread.replies || []).map(function (reply) { return reply.body; }));
      var targets = [{ dom_anchor: thread.dom_anchor }].concat(thread.additional_targets || []);
      targets.forEach(function (target) {
        var anchor = target.dom_anchor;
        if (anchor) fields.push(chipLabel(anchor), anchor.accessible_name, anchor.shadow_target_label);
      });
      var searchText = fields.join(' ').toLowerCase();
      return terms.every(function (term) {
        if (/^#\d+$/.test(term)) return term === '#' + thread.pin_number;
        return searchText.includes(term) || term === String(thread.pin_number || '');
      });
    }

    function renderCommentsPanel() {
      if (!els.panelBody) return;
      renderReviewChecklist();
      var groups = utils.groupCommentsByRoute(state.comments);
      var query = threadSearch ? threadSearch.value.trim().toLowerCase() : '';
      var terms = query ? query.split(/\s+/) : [];
      var currentPageOnly = currentPageFilter && currentPageFilter.checked;
      var unreadOnly = unreadFilter && unreadFilter.checked;
      nextUnreadThread = previousUnreadThread = null;
      var firstUnreadThread, lastUnreadThread;
      var passedReadingThread = false;

      var cardDeps = getCardDeps();
      var reviewRound = (state.session && state.session.review_round) || 0;
      var filter = state.liveFilter || 'all';

      // Compute the desired layout: ordered list of routes, each with an
      // ordered list of visible comments.
      var desiredRoutes = [];
      var desiredByRoute = new Map();
      var desiredIds = new Set();
      var unreadThreads = new Set();
      groups.forEach(function (rows, route) {
        var visibleRows = rows.filter(function (c) {
          if (deps.isEditingTargets && deps.isEditingTargets(c.id)) return true;
          if ((filter === 'open' && c.resolved) || (filter === 'resolved' && !c.resolved)) return false;
          if (currentPageOnly && !findPageTarget(c)) return false;
          if (query && !hasThreadSearchMatch(c, terms)) return false;
          if (c.id === readingThreadId) passedReadingThread = true;
          if ((c.replies || []).some(hasUnreadReply)) {
            unreadThreads.add(c.id);
            if (!firstUnreadThread) firstUnreadThread = c;
            lastUnreadThread = c;
            if (!passedReadingThread) previousUnreadThread = c;
            else if (!nextUnreadThread) nextUnreadThread = c;
          }
          return !unreadOnly || unreadThreads.has(c.id) || c.id === readingThreadId;
        });
        if (!visibleRows.length) return;
        desiredRoutes.push(route);
        desiredByRoute.set(route, visibleRows);
        for (var i = 0; i < visibleRows.length; i++) {
          desiredIds.add(String(visibleRows[i].id || ''));
        }
      });
      nextUnreadThread = nextUnreadThread || firstUnreadThread;
      previousUnreadThread = previousUnreadThread || lastUnreadThread;
      if (nextUnreadButton) nextUnreadButton.disabled = !nextUnreadThread;
      if (previousUnreadButton) previousUnreadButton.disabled = !previousUnreadThread;

      if (desiredRoutes.length === 0) {
        var msg = query || currentPageOnly ? 'No matching threads.' :
                  unreadOnly ? 'No unread replies.' :
                  groups.size === 0 ? 'No pins yet.' :
                  filter === 'open' ? 'No open pins.' :
                  filter === 'resolved' ? 'No resolved pins.' : 'No pins yet.';
        showEmptyState(msg);
        return;
      }

      // If we were showing an empty placeholder, drop it before mounting
      // anything — we're about to populate.
      if (_emptyEl && _emptyEl.parentNode === els.panelBody) {
        els.panelBody.removeChild(_emptyEl);
        _emptyEl = null;
      }

      // Preserve scroll position across the diff. We do all DOM work in a
      // single pass without intermediate measurements, and only assign
      // scrollTop at the end if it drifted.
      var savedScroll = els.panelBody.scrollTop;

      // 1. Drop cards whose comment is no longer present (or was filtered
      // out). This also removes them from their group's `cards` container.
      var toDelete = [];
      _cardEntries.forEach(function (entry, id) {
        if (!desiredIds.has(id)) toDelete.push(id);
      });
      for (var d = 0; d < toDelete.length; d++) {
        var dEntry = _cardEntries.get(toDelete[d]);
        if (dEntry && dEntry.wrapper && dEntry.wrapper.parentNode) {
          dEntry.wrapper.parentNode.removeChild(dEntry.wrapper);
        }
        _cardEntries.delete(toDelete[d]);
      }

      // 2. Drop groups whose route is no longer desired. We handle this
      // before placing groups so the next pass gets a clean ordering.
      var groupsToDelete = [];
      _groupEntries.forEach(function (gEntry, route) {
        if (!desiredByRoute.has(route)) groupsToDelete.push(route);
      });
      for (var gd = 0; gd < groupsToDelete.length; gd++) {
        var gEntry2 = _groupEntries.get(groupsToDelete[gd]);
        if (gEntry2 && gEntry2.group && gEntry2.group.parentNode) {
          gEntry2.group.parentNode.removeChild(gEntry2.group);
        }
        _groupEntries.delete(groupsToDelete[gd]);
      }

      // 3. Walk desired routes in order, ensuring each group exists at the
      // correct position in panelBody, then upsert its cards.
      var nextGroupNode = els.panelBody.firstChild;
      for (var r = 0; r < desiredRoutes.length; r++) {
        var route = desiredRoutes[r];
        var gEntry = _groupEntries.get(route);
        if (!gEntry) {
          gEntry = ensureGroup(route, nextGroupNode);
        } else if (gEntry.group !== nextGroupNode) {
          // Re-order: move the existing group into position. insertBefore
          // is a single mutation and preserves all listeners + state inside
          // the group.
          els.panelBody.insertBefore(gEntry.group, nextGroupNode || null);
        }
        nextGroupNode = gEntry.group.nextSibling;

        // Upsert cards within this group. We compute the desired wrapper
        // for each row first (reusing existing nodes when their signature
        // matches), then place them in order using insertBefore. After the
        // loop, anything still in the container that we didn't position is
        // an orphan and gets removed.
        var rows = desiredByRoute.get(route);
        var cardsContainer = gEntry.cards;
        var desiredWrappers = new Array(rows.length);
        var targetEditorFocus;
        for (var i2 = 0; i2 < rows.length; i2++) {
          var c = rows[i2];
          var idStr = String(c.id || '');
          var isPin = !!(c.dom_anchor);
          var sig = commentSignature(c, isPin, reviewRound);
          var existing = _cardEntries.get(idStr);
          var wrapper;
          if (existing && existing.sig === sig && existing.route === route && existing.isPin === isPin) {
            // Reuse the live DOM node — the most important branch for the
            // focus/scroll preservation contract. Any focused element
            // inside this wrapper stays focused, since we never detach the
            // node from the document.
            wrapper = existing.wrapper;
          } else {
            wrapper = buildPinCard(c, cardDeps);
            if (existing) {
              var oldRecordings = existing.wrapper.querySelectorAll('.hunkyard-live-saved-steps');
              wrapper.querySelectorAll('.hunkyard-live-saved-steps').forEach(function (recording, index) {
                var oldRecording = oldRecordings[index];
                if (oldRecording && oldRecording.open && oldRecording.textContent === recording.textContent) recording.open = true;
              });
            }
            if (deps.isEditingTargets && deps.isEditingTargets(c.id)) {
              if (existing && existing.wrapper.contains(document.activeElement)) targetEditorFocus = document.activeElement;
              deps.mountTargetEditor(wrapper.querySelector('.comment-card'));
            }
            _cardEntries.set(idStr, {
              wrapper: wrapper, sig: sig, route: route, isPin: isPin,
            });
          }
          var unreadBadge = wrapper.querySelector('.hunkyard-live-unread');
          if (unreadBadge) unreadBadge.hidden = !unreadThreads.has(c.id);
          desiredWrappers[i2] = wrapper;
        }

        // Position each desired wrapper in order. insertBefore on a node
        // already at the correct position is essentially a no-op (the
        // browser short-circuits), so reused-in-place rows do not move.
        var anchorNode = cardsContainer.firstChild;
        for (var i3 = 0; i3 < desiredWrappers.length; i3++) {
          var w = desiredWrappers[i3];
          if (w !== anchorNode) {
            cardsContainer.insertBefore(w, anchorNode || null);
          } else {
            anchorNode = anchorNode.nextSibling;
          }
        }
        if (targetEditorFocus && targetEditorFocus.isConnected) targetEditorFocus.focus({ preventScroll: true });
        // 4. Trim any leftover children in this group's cards container
        // (cards that belonged to a different desired set or stale moves).
        while (anchorNode) {
          var stale = anchorNode;
          anchorNode = anchorNode.nextSibling;
          cardsContainer.removeChild(stale);
        }
      }

      // 5. Trim orphan nodes after the last desired group (e.g. an empty-
      // state placeholder that snuck in via someone else mutating the DOM).
      while (nextGroupNode) {
        var staleG = nextGroupNode;
        nextGroupNode = nextGroupNode.nextSibling;
        if (!_groupEntries.has(staleG.dataset && staleG.dataset.liveRoute)) {
          els.panelBody.removeChild(staleG);
        }
      }

      if (els.panelBody.scrollTop !== savedScroll) {
        els.panelBody.scrollTop = savedScroll;
      }
      updateExpandAllButton();
    }

    function renderReviewChecklist() {
      var items = state.session && state.session.review_checklist;
      items = Array.isArray(items) ? items.filter(function (item) {
        return item && typeof item.id === 'string' && item.id && typeof item.title === 'string' && item.title;
      }) : [];
      if (!items.length) {
        if (checklistEl && checklistEl.parentNode) checklistEl.parentNode.removeChild(checklistEl);
        checklistEl = null;
        checklistSignature = null;
        checklistProgressEl = null;
        checklistReviewedIds = new Set();
        return;
      }
      var session = state.session || {};
      var round = state.currentRound || session.review_round || 1;
      var key = 'hunkyard-live-checklist:' + (session.session_key || '') + ':' + round;
      var signature = key + ':' + JSON.stringify(items);
      if (signature === checklistSignature && checklistEl) {
        updateChecklistCurrentRoute();
        return;
      }
      var reviewedIds = new Set();
      try {
        var stored = JSON.parse(localStorage.getItem(key) || '[]');
        if (Array.isArray(stored)) reviewedIds = new Set(stored);
      } catch (_) {}
      var itemIds = new Set(items.map(function (item) { return item.id; }));
      reviewedIds = new Set(Array.from(reviewedIds).filter(function (id) { return itemIds.has(id); }));
      checklistReviewedIds = reviewedIds;
      if (!checklistEl) {
        checklistEl = document.createElement('details');
        checklistEl.id = 'liveReviewChecklist';
        checklistEl.className = 'hunkyard-live-checklist';
        checklistEl.open = true;
        var summary = document.createElement('summary');
        summary.className = 'hunkyard-live-checklist-summary';
        var heading = document.createElement('span');
        heading.textContent = 'Review checklist';
        summary.appendChild(heading);
        checklistProgressEl = document.createElement('span');
        checklistProgressEl.className = 'hunkyard-live-checklist-progress';
        summary.appendChild(checklistProgressEl);
        var chevron = document.createElement('span');
        chevron.className = 'hunkyard-live-checklist-chevron';
        chevron.setAttribute('aria-hidden', 'true');
        chevron.innerHTML = getCardDeps().iconChevron;
        summary.appendChild(chevron);
        checklistEl.appendChild(summary);
        checklistEl.appendChild(document.createElement('ol'));
        els.panelBody.parentNode.insertBefore(checklistEl, els.panelBody);
      }
      checklistPages.clear();
      var list = checklistEl.childNodes[1];
      while (list.firstChild) list.removeChild(list.firstChild);
      function updateChecklistProgress() {
        checklistProgressEl.textContent = reviewedIds.size + ' of ' + items.length + ' reviewed';
      }
      updateChecklistProgress();
      items.forEach(function (item, index) {
        var row = document.createElement('li');
        row.className = 'hunkyard-live-checklist-item';
        row.dataset.checklistItem = item.id;
        var action = document.createElement('button');
        action.type = 'button';
        action.className = 'hunkyard-live-checklist-action';
        var number = document.createElement('span');
        number.className = 'hunkyard-live-checklist-number';
        number.setAttribute('aria-hidden', 'true');
        number.textContent = String(index + 1);
        var content = document.createElement('div');
        content.className = 'hunkyard-live-checklist-content';
        var heading = document.createElement('div');
        heading.className = 'hunkyard-live-checklist-heading';
        function updateChecklistAction() {
          var complete = reviewedIds.has(item.id);
          row.classList.toggle('hunkyard-live-checklist-item--complete', complete);
          action.classList.toggle('hunkyard-live-checklist-action--complete', complete);
          action.setAttribute('aria-label', complete ? 'Reopen ' + item.title : 'Mark ' + item.title + ' reviewed');
          action.title = complete ? 'Reopen ' + item.title : 'Mark ' + item.title + ' reviewed';
          action.innerHTML = complete ? 'Reopen' : getCardDeps().iconResolve;
        }
        action.addEventListener('click', function () {
          if (reviewedIds.has(item.id)) reviewedIds.delete(item.id);
          else reviewedIds.add(item.id);
          try { localStorage.setItem(key, JSON.stringify(Array.from(reviewedIds))); } catch (_) {}
          updateChecklistAction();
          updateChecklistProgress();
        });
        updateChecklistAction();
        heading.appendChild(number);
        var title;
        if (typeof item.route === 'string' && /^\/(?![\\/])[^\s\\]*$/.test(item.route) && !/%(?![\da-f]{2})/i.test(item.route) && state.proxyOrigin && deps.navigateChecklistRoute) {
          try {
            var route = new URL(item.route, state.proxyOrigin);
            if (route.origin === state.proxyOrigin) {
              var link = document.createElement('a');
              link.href = route.href;
              link.dataset.checklistLink = '';
              checklistPages.set(item.id, route.href);
              link.textContent = item.title;
              link.setAttribute('aria-current', 'false');
              link.addEventListener('click', function (event) {
                event.preventDefault();
                deps.navigateChecklistRoute(route.href);
              });
              title = link;
            }
          } catch (_) {}
        }
        if (!title) {
          title = document.createElement('span');
          title.textContent = item.title;
        }
        heading.appendChild(title);
        content.appendChild(heading);
        if (item.note) {
          var note = document.createElement('div');
          note.className = 'hunkyard-live-checklist-note';
          note.textContent = item.note;
          content.appendChild(note);
        }
        row.appendChild(content);
        row.appendChild(action);
        list.appendChild(row);
      });
      checklistSignature = signature;
      updateChecklistCurrentRoute();
    }

    function updateChecklistCurrentRoute() {
      if (!checklistEl) return;
      var activePath = state.currentRoutePathname || state.currentRoute || '/';
      var activeVariant = state.currentRouteVariant || '';
      checklistEl.childNodes[1].childNodes.forEach(function (row) {
        row.classList.remove('hunkyard-live-checklist-item--current');
        row.childNodes[0].childNodes[0].childNodes.forEach(function (child) {
          if (!child.dataset || !Object.prototype.hasOwnProperty.call(child.dataset, 'checklistLink')) return;
          var route = new URL(child.href);
          var active = route.pathname === activePath && route.search + route.hash === activeVariant;
          row.classList.toggle('hunkyard-live-checklist-item--current', active);
          child.setAttribute('aria-current', active ? 'location' : 'false');
        });
      });
    }

    function getReviewChecklistPublication() {
      // Reconcile first so an SSE round bump is reflected even if its
      // comment reload has not rendered the panel yet.
      renderReviewChecklist();
      var session = state.session || {};
      var items = Array.isArray(session.review_checklist) ? session.review_checklist : [];
      var revision = session.review_checklist_revision || '';
      var reviewed = [];
      var open = [];
      items.forEach(function (item, index) {
        if (checklistReviewedIds.has(item.id)) {
          reviewed.push(item.id);
          return;
        }
        var openItem = { id: item.id, title: item.title, number: index + 1 };
        var href = checklistPages.get(item.id);
        if (href) {
          openItem.href = href;
          openItem.open = function () { deps.navigateChecklistRoute(href); };
        }
        open.push(openItem);
      });
      return {
        round: state.currentRound || session.review_round || 1,
        revision: revision,
        reviewed_ids: reviewed,
        open_items: open,
      };
    }

    function isAnyCardExpanded() {
      return !!els.panelBody && !!els.panelBody.querySelector('.comment-card:not(.collapsed)');
    }

    function updateExpandAllButton() {
      var button = document.getElementById('commentsPanelExpandAll');
      if (!button || !els.panelBody) return;
      var label = isAnyCardExpanded() ? 'Collapse all' : 'Expand all';
      button.hidden = !els.panelBody.querySelector('.comment-card');
      button.textContent = label;
      button.title = label;
      button.setAttribute('aria-pressed', String(isAnyCardExpanded()));
    }

    // Unlike opening one thread, this does not mark its replies read.
    function toggleAllCards() {
      var collapse = isAnyCardExpanded();
      els.panelBody.querySelectorAll('.comment-card').forEach(function (card) {
        state.liveCollapseOverrides.set(card.dataset.commentId, collapse);
        window.hunkyard.commentCard.setCollapsed(card, collapse);
      });
      updateExpandAllButton();
    }

    function applyCommentsPanelOpen(open) {
      var panel = els.commentsPanel;
      if (!panel) return;
      panel.classList.toggle('comments-panel-hidden', !open);
      state.commentsPanelOpen = !!open;
      var toggle = document.getElementById('commentCount');
      if (toggle) {
        toggle.setAttribute('aria-expanded', String(state.commentsPanelOpen));
        toggle.setAttribute('aria-label', open ? 'Collapse comments panel' : 'Expand comments panel');
      }
    }

    function updateUnresolvedBadge() {
      var all = state.comments || [];
      var totalCount = all.length;
      var openCount = 0;
      var resolvedCount = 0;
      for (var i = 0; i < all.length; i++) {
        if (all[i] && all[i].resolved) resolvedCount++;
        else if (all[i]) openCount++;
      }
      // Panel-header badge mirrors code-review (total count).
      var badge = document.getElementById('commentsPanelCountBadge');
      if (badge) badge.textContent = String(totalCount);
      // Navbar pill: shared with code-review so the tooltip + resolved-state
      // class never drift between modes.
      if (shared && shared.updateCommentCountIndicator) {
        shared.updateCommentCountIndicator({ totalCount: totalCount, openCount: openCount });
      }
      // Filter pill per-button counts.
      var pillBtns = document.querySelectorAll('#commentsFilterPill .toggle-btn');
      pillBtns.forEach(function (btn) {
        var f = btn.dataset.filter;
        var countEl = btn.querySelector('.filter-count');
        if (!countEl) return;
        if (f === 'all') countEl.textContent = totalCount;
        else if (f === 'open') countEl.textContent = openCount;
        else if (f === 'resolved') countEl.textContent = resolvedCount;
      });
    }

    function installFilterPillAndExpandAll() {
      var header = els.commentsPanel && els.commentsPanel.querySelector('.comments-panel-header');
      if (header) {
        var searchRow = document.createElement('div');
        searchRow.className = 'hunkyard-live-thread-search';
        searchRow.innerHTML = '<input class="review-search-input" type="search" aria-label="Search threads" placeholder="Search threads" autocomplete="off">';
        threadSearch = searchRow.firstElementChild;
        threadSearch.dataset.liveShortcut = 'search_live_threads';
        threadSearch.addEventListener('input', refreshPanel);
        var threadTools = document.createElement('div');
        threadTools.className = 'hunkyard-live-thread-tools';
        threadTools.appendChild(searchRow);
        header.appendChild(threadTools);

        var filters = document.createElement('div');
        filters.className = 'hunkyard-live-thread-filters';
        filters.innerHTML = '<label><input type="checkbox"> Unread replies</label>' +
          '<label><input type="checkbox"> Current page</label>';
        header.querySelector('.comments-panel-header-row2').appendChild(filters);
        var checkboxes = filters.querySelectorAll('input');
        unreadFilter = checkboxes[0];
        currentPageFilter = checkboxes[1];
        currentPageFilter.addEventListener('change', refreshPanel);
        unreadFilter.addEventListener('change', function () {
          readingThreadId = null;
          refreshPanel();
        });

        var listActions = document.createElement('div');
        listActions.className = 'hunkyard-live-list-actions';
        listActions.innerHTML =
          '<div class="hunkyard-live-unread-controls" role="group" aria-label="Unread reply navigation">' +
          '<button type="button" class="btn btn-sm" aria-label="Previous unread" title="Previous unread" disabled>«</button>' +
          '<button type="button" class="btn btn-sm" aria-label="Next unread" title="Next unread" disabled>»</button></div>';
        previousUnreadButton = listActions.querySelector('button');
        nextUnreadButton = previousUnreadButton.nextElementSibling;
        previousUnreadButton.dataset.liveShortcut = 'previous_unread_live_thread';
        nextUnreadButton.dataset.liveShortcut = 'next_unread_live_thread';
        function openUnreadThread(thread) {
          if (!thread) return;
          var entry = _cardEntries.get(String(thread.id));
          var card = entry && entry.wrapper.querySelector('.comment-card');
          if (!card) return;
          card.focus();
          if (thread.dom_anchor && !thread.dom_anchor.area) activatePinCard(card);
          else readThread(thread);
        }
        previousUnreadButton.addEventListener('click', function () { openUnreadThread(previousUnreadThread); });
        nextUnreadButton.addEventListener('click', function () { openUnreadThread(nextUnreadThread); });
        var expandAll = document.getElementById('commentsPanelExpandAll');
        if (expandAll) listActions.appendChild(expandAll);
        threadTools.appendChild(listActions);

        var sessionKey = state.session && state.session.session_key;
        if (sessionKey) {
          seenRepliesKey = 'hunkyard-live-seen-replies:' + sessionKey;
          restoreSeenReplies();
          window.addEventListener('storage', function (event) {
            if (event.key !== seenRepliesKey && event.key !== null) return;
            restoreSeenReplies();
            refreshPanel();
          });
        }
      }
      var pill = document.getElementById('commentsFilterPill');
      if (pill) {
        var activate = function (btn, focusBtn) {
          if (!btn) return;
          state.liveFilter = btn.dataset.filter || 'all';
          pill.querySelectorAll('.toggle-btn').forEach(function (b) {
            var active = b === btn;
            b.classList.toggle('active', active);
            b.setAttribute('aria-checked', active ? 'true' : 'false');
            b.setAttribute('tabindex', active ? '0' : '-1');
          });
          if (focusBtn) btn.focus();
          refreshPanel();
        };
        pill.addEventListener('click', function (e) {
          var btn = e.target.closest && e.target.closest('.toggle-btn');
          if (!btn) return;
          activate(btn, false);
        });
        pill.addEventListener('keydown', function (e) {
          var btns = Array.from(pill.querySelectorAll('.toggle-btn'));
          var idx = btns.findIndex(function (b) { return b === document.activeElement; });
          if (idx === -1) return;
          var next;
          if (e.key === 'ArrowRight' || e.key === 'ArrowDown') next = (idx + 1) % btns.length;
          else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') next = (idx - 1 + btns.length) % btns.length;
          else if (e.key === 'Home') next = 0;
          else if (e.key === 'End') next = btns.length - 1;
          else return;
          e.preventDefault();
          activate(btns[next], true);
        });
      }

      var expandBtn = document.getElementById('commentsPanelExpandAll');
      if (expandBtn) {
        expandBtn.addEventListener('click', toggleAllCards);
      }
    }

    // Comments panel toggle + unresolved count badge. Reuses the navbar's
    // #commentCount button and the #commentsPanelCountBadge inside the panel
    // header. Persistence under hunkyard-settings.live_commentsPanelOpen so
    // live mode keeps its own preference distinct from code review.
    function installCommentsPanelToggle() {
      var btn = document.getElementById('commentCount');
      var openSetting = (shared && shared.getSetting)
        ? shared.getSetting('live_commentsPanelOpen', true)
        : true;
      applyCommentsPanelOpen(!!openSetting);

      function toggle() {
        var next = !state.commentsPanelOpen;
        applyCommentsPanelOpen(next);
        if (shared && shared.setSetting) {
          try { shared.setSetting('live_commentsPanelOpen', next); } catch (_) {}
        }
        if (deps.onPanelToggled) deps.onPanelToggled(next);
      }
      if (btn) {
        btn.setAttribute('aria-controls', 'commentsPanel');
        btn.addEventListener('click', function () { toggle(); });
      }
      updateUnresolvedBadge();
    }

    function activatePinCard(card, targetId) {
      if (!card || !state || !state.comments) return;
      var id = card.dataset && card.dataset.id;
      if (!id) return;
      var comment = findThread(id);
      if (comment && typeof state.openPinAndFocus === 'function') {
        if (targetId === undefined && currentPageFilter && currentPageFilter.checked) {
          var target = findPageTarget(comment);
          if (target) targetId = target.id;
        }
        state.openPinAndFocus(comment, targetId);
      }
    }

    function findThread(id) {
      return (state.comments || []).find(function (thread) { return String(thread.id) === id; });
    }

    function openRelatedThread(id) {
      var thread = findThread(id);
      if (!thread) return;
      if (!_cardEntries.has(id)) {
        threadSearch.value = '';
        currentPageFilter.checked = unreadFilter.checked = false;
        readingThreadId = null;
        document.querySelector('#commentsFilterPill [data-filter="all"]').click();
        renderCommentsPanel();
      }
      var entry = _cardEntries.get(id);
      var card = entry && entry.wrapper.querySelector('.comment-card');
      if (card) {
        card.focus();
        if (card.classList.contains('collapsed')) card.querySelector('.comment-collapse-btn').click();
      }
      state.openPinAndFocus(thread);
    }

    var _cardClickInstalled = false;
    function installPanelCardRendererClick() {
      if (!els.panelBody || _cardClickInstalled) return;
      _cardClickInstalled = true;
      els.panelBody.addEventListener('click', function (e) {
        var card = e.target.closest && e.target.closest('.comment-card[data-id]');
        if (!card) return;
        var related = e.target.closest('a[data-related-thread]');
        if (related) {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          openRelatedThread(related.dataset.relatedThread);
          return;
        }
        var target = e.target.closest('a[data-pin-target]');
        if (target) {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          activatePinCard(card, target.dataset.pinTarget);
          return;
        }
        if (e.target.closest('button, a, input, textarea, .hunkyard-live-saved-steps, .hunkyard-live-inline-target-editor')) return;
        activatePinCard(card);
      });
      els.panelBody.addEventListener('keydown', function (e) {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        var card = e.target;
        if (!card || !card.classList || !card.classList.contains('comment-card')) return;
        if (!card.dataset || !card.dataset.id) return;
        e.preventDefault();
        activatePinCard(card);
      });
    }

    // Resizable side panel. Reuses #commentsPanelResizer. The viewport preset
    // never limits it; only the pane's smallest usable width does. Persisted to hunkyard-settings.live_commentsPanelWidth (separate
    // from code review's commentsPanelWidth so the two modes don't fight).
    //
    // Delegates to shared.installSidebarResize so live-mode picks up the
    // body.sidebar-resizing cursor lock (no flicker when the pointer leaves
    // the strip) and keyboard a11y for free, in lockstep with code-review.
    function installCommentsPanelResize() {
      var handle = document.getElementById('commentsPanelResizer');
      var panel = els.commentsPanel;
      if (!handle || !panel) return;
      if (!shared || typeof shared.installSidebarResize !== 'function') return;
      shared.installSidebarResize(handle, panel, {
        settingKey: 'live_commentsPanelWidth',
        min: 200,
        edge: 'left',
        column: document.getElementById('hunkyardLivePane'),
        columnMin: 360,
      });
    }

    return {
      // Render functions
      renderCommentsPanel: renderCommentsPanel,
      readThread: readThread,
      applyCommentsPanelOpen: applyCommentsPanelOpen,
      updateUnresolvedBadge: updateUnresolvedBadge,
      getReviewChecklistPublication: getReviewChecklistPublication,
      // Installers
      installFilterPillAndExpandAll: installFilterPillAndExpandAll,
      installCommentsPanelToggle: installCommentsPanelToggle,
      installCommentsPanelResize: installCommentsPanelResize,
      installPanelCardRendererClick: installPanelCardRendererClick,
    };
  }

  return { create: create };
});
