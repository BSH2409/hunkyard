// live-mode.js — live-mode chrome controller. Vanilla JS, no build step.
//
// Boot order:
//   1. Wait for /api/session
//   2. Inject live-mode chrome into the existing header (R3) and append
//      a .hunkyard-live-iframe-pane sibling to .main-content (R1)
//   3. Wire viewport selector, drag resize, route detection, comment list
//
// All state on window.hunkyard.live (see contract block below).

(function () {
  'use strict';

  // ----- State namespace contract -----
  /**
   * Live-mode shared state — populated by live-mode.js and mutated by
   * postMessage handlers from the agent.
   *
   * @typedef {object} HunkyardLiveState
   * @property {object|null} session         /api/session payload
   * @property {string[]}    routes          Pathnames seen this session
   * @property {string}      currentRoute    Currently displayed pathname
   * @property {{w:number,h:number,key:string}} viewport
   * @property {"navigate"|"pin"} mode
   * @property {object[]}    comments        Flat list (cached per route)
   * @property {boolean}     pinModeEnabled  Gated until agent reports ready
   * @property {string|null} pendingPinId    Deep-link #pin=<id> target
   */
  window.hunkyard = window.hunkyard || {};
  // Sub-modules (composer, dispatch, deeplink, etc.) load before this
  // file and each set `root.hunkyard.live = root.hunkyard.live || {}` to register
  // their sub-namespaces. That means the object often already exists by the
  // time we get here — we must MERGE defaults onto it rather than skip via
  // `||`, otherwise `state.routes` ends up undefined and recordRoute() throws
  // before boot completes.
  window.hunkyard.live = window.hunkyard.live || {};
  var state = window.hunkyard.live;
  var stateDefaults = {
    session: null,
    routes: [],
    currentRoute: '/',
    currentRouteVariant: '',
    viewport: { w: 1280, h: 800, key: 'desktop' },
    mode: 'pin',
    comments: [],
    pinModeEnabled: false,
    agentConnectionState: 'connecting',
    pendingPinId: null,
    // Per-pin collapse override store (consumed by buildCommentCard via the
    // get/setCollapseOverride callbacks). Map<commentId, boolean>.
    liveCollapseOverrides: new Map(),
  };
  Object.keys(stateDefaults).forEach(function (k) {
    if (state[k] === undefined) state[k] = stateDefaults[k];
  });
  var shared = window.hunkyard.shared;
  var activityTracker = null; // set in boot(); the iframe agent reports through it
  var utils = window.hunkyard.liveUtils;
  var inflightAPI = (window.hunkyard && window.hunkyard.live && window.hunkyard.live.inflight) || null;

  // ===== Tab-Ready Indicator =====
  // Same pattern as app.js: ● in the title when a new round starts while the
  // tab is hidden. Desktop notifications are server-side (notify_on_round_ready).
  var tabReady = (window.hunkyard && window.hunkyard.createTabReady)
    ? window.hunkyard.createTabReady()
    : null;
  function setDocumentTitle(nextBase) {
    if (tabReady) tabReady.setDocumentTitle(nextBase);
    else document.title = nextBase;
  }
  function setTabBadge() {
    if (tabReady) tabReady.setTabBadge();
  }
  function clearTabBadge() {
    if (tabReady) tabReady.clearTabBadge();
  }
  function notifyRoundReady() {
    if (tabReady) tabReady.notifyRoundReady();
    else setTabBadge();
  }

  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'visible') clearTabBadge();
  });

  state.setTabBadge = setTabBadge;
  state.notifyRoundReady = notifyRoundReady;

  if (location.search.includes('test') && tabReady) {
    window.__hunkyardTabBadge = {
      set: setTabBadge,
      clear: clearTabBadge,
      isActive: function () { return tabReady.isBadgeActive(); },
    };
  }

  // Dedup guards for async ops triggerable from multiple sources (button
  // click + Cmd+Enter, double-click, race between Esc-then-Save, etc.).
  // Per-id Sets for comment-scoped ops; singleton flag for finish review.
  var resolveInFlight = inflightAPI ? inflightAPI.makeInFlightSet() : null;
  var replyInFlight = inflightAPI ? inflightAPI.makeInFlightSet() : null;
  var editInFlight = inflightAPI ? inflightAPI.makeInFlightSet() : null;
  var composerInFlight = inflightAPI ? inflightAPI.makeInFlightFlag() : null;
  var finishInFlight = inflightAPI ? inflightAPI.makeInFlightFlag() : null;

  var els = {};
  var connectionCtl = null;

  // Internal installer + panel-refresh registries. Sub-modules append here,
  // not by mutating window.
  var installers = [];
  var panelRefreshFns = [];
  function registerInstaller(fn) { installers.push(fn); }
  function registerPanelRefresh(fn) { panelRefreshFns.push(fn); }

  var _refreshPending = false;
  function refreshPanel() {
    if (_refreshPending) return;
    _refreshPending = true;
    requestAnimationFrame(function () {
      _refreshPending = false;
      panelRefreshFns.forEach(function (fn) { fn(); });
    });
  }

  function announce(msg) {
    var live = document.getElementById('hunkyardLiveAnnouncer');
    if (live) live.textContent = msg;
  }
  state.announce = announce;

  function pinShortcutBinding() {
    var shortcuts = window.hunkyard && window.hunkyard.shortcuts;
    if (!shortcuts || typeof shortcuts.getBinding !== 'function') return 'P';
    return shortcuts.getBinding('toggle_pin_mode') || '';
  }

  function pinShortcutLabel(binding) {
    return binding.length === 1 && /^[a-z]$/i.test(binding) ? binding.toUpperCase() : binding;
  }

  function updateLiveShortcutHints() {
    var shortcuts = window.hunkyard.shortcuts;
    if (!shortcuts) return;
    document.querySelectorAll('[data-live-shortcut]').forEach(function (control) {
      var binding = shortcuts.getBinding(control.dataset.liveShortcut);
      var label = control.getAttribute('aria-label') || control.firstChild.textContent.trim();
      var hint = pinShortcutLabel(binding);
      control.title = label + (hint ? ' (' + hint + ')' : '');
      if (binding) control.setAttribute('aria-keyshortcuts', binding);
      else control.removeAttribute('aria-keyshortcuts');
      if (control.tagName === 'INPUT') {
        control.placeholder = control.title;
        return;
      }
      var key = control.querySelector('kbd');
      if (!key && hint) {
        key = document.createElement('kbd');
        key.setAttribute('aria-hidden', 'true');
        control.appendChild(key);
      }
      if (key) { key.textContent = hint; key.hidden = !hint; }
    });
  }

  // Resilient session poll: delegates to the shared base poll, which
  // handles the 503-until-SetSession-completes window. Cap matches the
  // historical 60 * 250ms = 15s budget; the prior implementation used
  // shared.fetchJSON (which throws on 503) — the new helper polls
  // natively, no error rethrow is needed.
  async function waitForSession() {
    return await shared.waitForSession({
      url: '/api/session',
      intervalMs: 250,
      maxWaitMs: 15000,
    });
  }

  function buildShell() {
    // R1 + R3: do NOT wipe <body>. Inject controls into existing .header-*
    // slots; append iframe pane as a sibling of .main-content inside
    // .main-layout. The existing .comments-panel is reused for the
    // live-mode comment list (R5).

    // Reveal the comments-panel (existing markup is hidden by default).
    var commentsPanel = document.getElementById('commentsPanel');
    if (commentsPanel) commentsPanel.classList.remove('comments-panel-hidden');

    // Sync --header-height + --hunkyard-header-height to the live header height.
    // app.js does this for code-review but doesn't run on /live, so without
    // this the comments-panel + sidebar-resize-handle's sticky offsets fall
    // back to a hard-coded 49px and the resizer's hit area drifts off the
    // panel boundary in some viewports.
    var headerEl = document.querySelector('.header');
    if (headerEl) {
      var hh = headerEl.getBoundingClientRect().height;
      document.documentElement.style.setProperty('--header-height', hh + 'px');
      document.documentElement.style.setProperty('--hunkyard-header-height', hh + 'px');
      if (typeof ResizeObserver !== 'undefined') {
        new ResizeObserver(function () {
          var height = headerEl.getBoundingClientRect().height;
          document.documentElement.style.setProperty('--header-height', height + 'px');
          document.documentElement.style.setProperty('--hunkyard-header-height', height + 'px');
        }).observe(headerEl);
      }
    }

    // --- Header-right: viewport toggle + mode toggle + round counter ---
    var headerRight = document.querySelector('.header .header-right');
    if (headerRight) {
      var vp = document.createElement('div');
      vp.id = 'liveViewportToggle';
      vp.className = 'scope-toggle';
      vp.setAttribute('role', 'group');
      vp.setAttribute('aria-label', 'Viewport size');
      var presetButtons = VIEWPORTS.concat({ key: 'custom', label: 'Custom' }).map(function (preset) {
        var title = preset.w ? preset.label + ' (' + preset.w + ' px)' : preset.label;
        return '<button type="button" class="toggle-btn" data-viewport="' + preset.key +
          '" aria-pressed="false" title="' + title + '">' + preset.label + '</button>';
      });
      // The width field takes the Custom button's place, at the button's width.
      var customButton = presetButtons.pop();
      vp.innerHTML = presetButtons.join('') +
        '<div class="hunkyard-live-viewport-custom">' + customButton +
          '<div class="hunkyard-live-viewport-width" hidden>' +
            '<input type="number" inputmode="numeric" aria-label="Width in pixels"><span aria-hidden="true">px</span>' +
          '</div>' +
        '</div>';

      // Mode toggle (R4): .diff-mode-toggle + .toggle-btn; pin uses native disabled.
      // Default to Comment mode; the button stays disabled until agent-ready.
      var md = document.createElement('div');
      md.className = 'diff-mode-toggle';
      md.id = 'liveModeToggle';
      md.setAttribute('aria-label', 'Interaction mode');
      md.innerHTML =
        '<button type="button" class="toggle-btn" data-mode="navigate" aria-pressed="false">Browse</button>' +
        '<button type="button" class="toggle-btn active" data-mode="pin" disabled title="Loading…" aria-pressed="true" aria-label="Comment mode"><span>Comment</span><kbd id="liveModeShortcut" aria-hidden="true"></kbd></button>' +
        '<button type="button" class="toggle-btn" data-mode="area" data-live-shortcut="toggle_area_mode" disabled aria-pressed="false">Area</button>';

      // Connection status chip (connecting / unavailable only — ready is silent).
      var connStatus = document.createElement('div');
      connStatus.className = 'hunkyard-live-conn-status';
      connStatus.id = 'liveConnStatus';
      connStatus.setAttribute('data-state', 'connecting');
      connStatus.setAttribute('role', 'status');
      connStatus.setAttribute('aria-live', 'polite');
      connStatus.innerHTML =
        '<span class="hunkyard-live-conn-status-dot" aria-hidden="true"></span>' +
        '<span class="hunkyard-live-conn-status-text" id="liveConnStatusText">Connecting…</span>';

      // Round counter: code-review writes its round indicator into
      // #headerNotify (header-left). Reuse that slot so the live-mode
      // counter appears in the same visual position as the code-review one.
      // Hide #viewedCount (used in code-review for the file-viewed counter,
      // irrelevant in live mode).
      var legacyViewed = document.getElementById('viewedCount');
      if (legacyViewed) legacyViewed.style.display = 'none';
      var rc = document.getElementById('headerNotify');
      if (!rc) {
        // Defensive fallback: synthesize the slot if the template ever drops
        // it. Sits in header-left so we can't insert into headerRight here.
        var headerLeftFallback = document.querySelector('.header .header-left');
        if (headerLeftFallback) {
          rc = document.createElement('span');
          rc.id = 'headerNotify';
          rc.className = 'header-notify';
          headerLeftFallback.appendChild(rc);
        }
      }
      if (rc) {
        rc.id = 'liveRoundCounter';
        rc.classList.add('header-notify');
        rc.textContent = '';
        rc.style.display = '';
      }

      // Insert viewport + status + mode toggles before the existing settings
      // toggle (which keeps it as rightmost icon button).
      var settingsToggle = document.getElementById('settingsToggle');
      if (settingsToggle) {
        headerRight.insertBefore(vp, settingsToggle);
        headerRight.insertBefore(connStatus, settingsToggle);
        headerRight.insertBefore(md, settingsToggle);
      } else {
        headerRight.appendChild(vp);
        headerRight.appendChild(connStatus);
        headerRight.appendChild(md);
      }
    }

    // --- Header-left: route breadcrumb chip ---
    var headerLeft = document.querySelector('.header .header-left');
    if (headerLeft) {
      var bc = document.createElement('span');
      bc.className = 'header-chip';
      bc.id = 'liveRouteChip';
      bc.innerHTML =
        '<span id="liveRouteName">/</span>';
      headerLeft.appendChild(bc);
    }

    // --- Iframe pane sibling to .main-content inside .main-layout ---
    var mainLayout = document.querySelector('.main-layout');
    if (mainLayout) {
      var pane = document.createElement('div');
      pane.className = 'hunkyard-live-iframe-pane';
      pane.id = 'hunkyardLivePane';
      pane.innerHTML =
        '<div class="hunkyard-live-context" id="liveModeHint" data-kind="hint" data-mode="pin" hidden role="status">' +
        '<span class="hunkyard-live-context-primary">' +
        '<span id="liveModeHintBody"></span>' +
        '</span>' +
        '<button type="button" class="btn btn-sm hunkyard-live-context-dismiss" id="liveModeHintDismiss" aria-label="Dismiss hint">Dismiss</button>' +
        '<button type="button" class="btn btn-sm" id="liveDraftPickCancel" hidden>Cancel picking</button>' +
        '</div>' +
        '<div class="hunkyard-live-context" id="liveUnavailableFlash" data-kind="flash" hidden role="status">' +
        '<span class="hunkyard-live-context-primary">' +
        '<span><strong>Commenting unavailable</strong> — Hunkyard could not connect to this page.</span>' +
        '</span>' +
        '<p class="hunkyard-live-context-help">You can still browse. Hunkyard cannot inject its commenting agent. ' +
        '<a class="hunkyard-live-context-guide" id="liveUnavailableGuide" href="https://github.com/BSH2409/hunkyard/blob/main/docs/live-mode.md" target="_blank" rel="noopener noreferrer">Troubleshooting guide</a>' +
        '</p>' +
        '</div>' +
        '<div class="hunkyard-live-context" id="liveReanchorPicker" hidden>' +
        '<span class="hunkyard-live-context-primary" id="liveReanchorStatus" role="status"></span>' +
        '<button type="button" class="btn btn-sm" id="liveReanchorCancel" aria-label="Cancel re-anchor">Cancel</button>' +
        '</div>' +
        '<div class="hunkyard-live-iframe-pane-inner">' +
        '<div class="hunkyard-live-iframe-frame" id="hunkyardLiveFrame">' +
        // No `sandbox` attribute by design — see spec security section.
        '<iframe id="hunkyardLiveIframe" title="Live target" referrerpolicy="no-referrer"></iframe>' +
        '<div class="hunkyard-live-iframe-resizer" id="hunkyardLiveResizer" role="separator" aria-orientation="vertical" aria-label="Resize live viewport" tabindex="0"></div>' +
        '</div>' +
        '</div>';
      // Insert before #commentsPanelResizer if present so the resizer stays
      // adjacent to the comments panel (the handle's drag target). Inserting
      // before .comments-panel directly leaves the resizer stranded on the
      // LEFT edge of the iframe pane — visually disconnected from the panel
      // boundary the user wants to drag, so the resize handle never feels
      // hit-testable. Falls back to .comments-panel / append for safety.
      var resizerEl = mainLayout.querySelector('#commentsPanelResizer');
      var commentsPanelEl = mainLayout.querySelector('.comments-panel');
      if (resizerEl) mainLayout.insertBefore(pane, resizerEl);
      else if (commentsPanelEl) mainLayout.insertBefore(pane, commentsPanelEl);
      else mainLayout.appendChild(pane);
      var commentsToggle = document.getElementById('commentCount');
      if (commentsToggle && commentsPanelEl) {
        var edge = document.createElement('div');
        edge.className = 'hunkyard-live-comments-edge';
        commentsToggle.dataset.liveShortcut = 'toggle_comments';
        commentsToggle.querySelector('svg').remove();
        commentsToggle.insertAdjacentHTML('afterbegin', window.hunkyard.icons.ICON_CHEVRON);
        edge.appendChild(commentsToggle);
        pane.after(edge);
        commentsPanelEl.querySelector('.comments-panel-close').remove();
      }
    }

    // --- Live region for a11y ---
    var live = document.createElement('div');
    live.id = 'hunkyardLiveAnnouncer';
    live.className = 'hunkyard-live-sr-only';
    live.setAttribute('role', 'status');
    live.setAttribute('aria-live', 'polite');
    document.body.appendChild(live);

    // Dedicated aria-live announcer (used by announceLive()).
    if (!document.getElementById('hunkyard-live-aria-live')) {
      var live2 = document.createElement('div');
      live2.id = 'hunkyard-live-aria-live';
      live2.className = 'hunkyard-live-sr-only';
      live2.setAttribute('role', 'status');
      live2.setAttribute('aria-live', 'polite');
      document.body.appendChild(live2);
    }

    // Skip-link to the comments panel for keyboard users.
    if (!document.querySelector('.hunkyard-live-skip-link')) {
      var skip = document.createElement('a');
      skip.className = 'hunkyard-live-skip-link';
      skip.href = '#commentsPanel';
      skip.textContent = 'Skip to comments';
      document.body.insertBefore(skip, document.body.firstChild);
    }

    // Cache references.
    els.viewportToggle = document.getElementById('liveViewportToggle');
    els.modeToggle = document.getElementById('liveModeToggle');
    els.routeChip = document.getElementById('liveRouteChip');
    els.routeName = document.getElementById('liveRouteName');
    els.round = document.getElementById('liveRoundCounter');
    els.pane = document.getElementById('hunkyardLivePane');
    els.frame = document.getElementById('hunkyardLiveFrame');
    els.iframe = document.getElementById('hunkyardLiveIframe');
    els.resizer = document.getElementById('hunkyardLiveResizer');
    els.commentsPanel = document.getElementById('commentsPanel');
    els.panelBody = document.getElementById('commentsPanelBody');
  }

  async function boot() {
    // Interaction keeps the review from pausing (idle_pause_minutes).
    if (window.hunkyard.activity) activityTracker = window.hunkyard.activity.start();
    if (shared && shared.applyThemeFromCookie) shared.applyThemeFromCookie();
    state.session = await waitForSession();
    // Drafts live in localStorage, which is per host and port; scope them to
    // this review so another review on the same port never sees them.
    if (window.hunkyard.draft && window.hunkyard.draft.setScope) window.hunkyard.draft.setScope(state.session.session_key);
    if (state.session.review_type !== 'live' && state.session.review_type !== 'preview') {
      console.warn('[live-mode] unexpected review_type:', state.session.review_type);
    }
    state.isPreview = state.session.review_type === 'preview';

    if (state.isPreview) {
      var firstFile = (state.session.files && state.session.files.length)
        ? state.session.files[0].path : 'preview';
      setDocumentTitle('Hunkyard — ' + firstFile);
    } else {
      setDocumentTitle('Hunkyard — ' + (state.session.origin || 'live'));
    }

    // Extract initial route from the origin URL path (e.g.
    // "http://localhost:3333/live.html" → "/live.html") so the iframe
    // loads the correct page instead of always requesting "/".
    if (state.isPreview) {
      state.currentRoute = '/preview-content';
    } else if (state.session.origin) {
      try {
        var origin = new URL(state.session.origin);
        state.currentRoute = origin.pathname;
        state.currentRouteVariant = origin.search + origin.hash;
      } catch (_) { /* malformed origin — keep default "/" */ }
    }

    // Capture proxyOrigin once for the message handler. The agent
    // posts from the proxy origin (the live proxy, or the preview server
    // beside the review port); the chrome lives on the API origin and
    // accepts only that source+origin pair.
    var s = state.session || {};
    var proxyHost = window.location.hostname || 'localhost';
    state.proxyOrigin = 'http://' + proxyHost + ':' + (s.proxy_port || 0);
    buildShell();
    // Cache the iframeWindow once buildShell has inserted it.
    state.iframeWindow = els.iframe ? els.iframe.contentWindow : null;

    // Run installers in registration order.
    installers.forEach(function (fn) {
      try { fn(); } catch (e) { console.error('[live-mode] installer failed:', e); }
    });
  }

  // ============================================================
  // Viewport selector
  // ============================================================
  var VIEWPORTS = [
    { key: 'mobile',  label: 'Mobile',  w: 390,  h: 844 },
    { key: 'tablet',  label: 'Tablet',  w: 768,  h: 1024 },
    { key: 'desktop', label: 'Desktop', w: 1280, h: 800 },
    { key: 'fit',     label: 'Fit',     w: 0,    h: 0 },
  ];
  var MIN_VIEWPORT_WIDTH = 320;
  var MAX_VIEWPORT_WIDTH = 8192;

  function applyCustomViewportWidth(width) {
    var height = parseInt(els.frame.style.height, 10) || 800;
    applyViewport({ key: 'custom', w: width, h: height, label: width + ' px' });
  }

  function applyViewport(vp, opts) {
    state.viewport = { w: vp.w, h: vp.h, key: vp.key };
    var paneRect = els.pane.getBoundingClientRect();
    var w, h;
    if (vp.key === 'fit') {
      var stripH = 0;
      if (els.pane) {
        els.pane.querySelectorAll('.hunkyard-live-context:not([hidden])').forEach(function (el) {
          stripH += Math.ceil(el.getBoundingClientRect().height);
        });
      }
      w = Math.max(MIN_VIEWPORT_WIDTH, paneRect.width - 32);
      h = Math.max(240, paneRect.height - 32 - stripH);
    } else {
      w = vp.w;
      h = vp.h;
    }
    els.frame.style.width = w + 'px';
    els.frame.style.height = h + 'px';

    var custom = vp.key === 'custom';
    els.viewportToggle.querySelectorAll('[data-viewport]').forEach(function (button) {
      var active = button.dataset.viewport === vp.key;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
      button.style.visibility = active && custom ? 'hidden' : '';
    });
    var width = els.viewportToggle.querySelector('input');
    width.parentElement.hidden = !custom;
    if (custom && width.valueAsNumber !== w) width.value = String(w);
    if (!custom || width.valueAsNumber === w) width.removeAttribute('aria-invalid');
    // Silent reflow (strip show/hide) skips the screen-reader announce.
    if (!(opts && opts.silent)) announce('Viewport: ' + vp.label);
    // Tell agent the viewport changed; gate request-resolution on
    // viewport-applied ack.
    if (state.resolutionGate) state.resolutionGate.beginViewportChange();
    if (state.postToAgent && w > 0 && h > 0) {
      state.postToAgent({ type: 'set-viewport', width: w, height: h });
    }
  }

  // Fit subtracts visible context-strip height; ResizeObserver only watches
  // els.pane, so strip show/hide must re-apply Fit explicitly.
  function reflowFitViewport() {
    if (!state.viewport || state.viewport.key !== 'fit') return;
    if (!els.pane || !els.frame) return;
    applyViewport(presetByKey('fit'), { silent: true });
  }

  registerInstaller(function installViewport() {
    if (!els.viewportToggle) return;
    var width = els.viewportToggle.querySelector('input');
    width.min = MIN_VIEWPORT_WIDTH;
    width.max = MAX_VIEWPORT_WIDTH;
    width.title = MIN_VIEWPORT_WIDTH + '\u2013' + MAX_VIEWPORT_WIDTH + ' px';
    els.viewportToggle.addEventListener('click', function (event) {
      var button = event.target.closest('[data-viewport]');
      if (!button) return;
      var key = button.dataset.viewport;
      if (key === 'custom') {
        var currentWidth = Math.round(els.frame.getBoundingClientRect().width);
        applyCustomViewportWidth(Math.min(MAX_VIEWPORT_WIDTH, Math.max(MIN_VIEWPORT_WIDTH, currentWidth)));
        width.focus();
        width.select();
        return;
      }
      var preset = presetByKey(key);
      if (!preset) return;
      applyViewport(preset);
      shared.setSetting('live_viewport', preset.key);
    });
    width.addEventListener('input', function () {
      var valid = width.validity.valid && Number.isInteger(width.valueAsNumber);
      width.setAttribute('aria-invalid', String(!valid));
      if (valid) applyCustomViewportWidth(width.valueAsNumber);
    });

    window.addEventListener('resize', function () {
      if (state.viewport.key === 'fit') applyViewport(presetByKey('fit'));
    });

    if (typeof ResizeObserver !== 'undefined') {
      var ro = new ResizeObserver(function () {
        if (state.viewport.key === 'fit') applyViewport(presetByKey('fit'));
      });
      if (els.pane) ro.observe(els.pane);
    }
  });

  function presetByKey(key) {
    return VIEWPORTS.find(function (v) { return v.key === key; });
  }

  // Without a saved choice, start in Desktop when the pane holds it and in Fit
  // otherwise. Chosen once: a later resize must not re-lay out the reviewed page.
  function applyStartingViewport() {
    if (!els.viewportToggle) return;
    var desktop = presetByKey('desktop');
    var saved = presetByKey(shared.getSetting('live_viewport', null));
    applyViewport(saved || (els.pane.clientWidth - 32 >= desktop.w ? desktop : presetByKey('fit')));
  }

  // ============================================================
  // Browse/Comment toggle activation + set-mode dispatch to agent
  // ============================================================
  function setActiveModeButton() {
    if (!els.modeToggle) return;
    els.modeToggle.querySelectorAll('.toggle-btn').forEach(function (b) {
      var active = b.dataset.mode === state.mode;
      b.classList.toggle('active', active);
      b.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
  }

  function modeHintDismissed() {
    if (shared && shared.getSetting) {
      return !!shared.getSetting('live_mode_hint_dismissed', false)
        || !!shared.getSetting('live_comment_hint_dismissed', false);
    }
    return false;
  }

  function dismissModeHint() {
    if (shared && shared.setSetting) {
      try { shared.setSetting('live_mode_hint_dismissed', true); } catch (_) { /* noop */ }
    }
    updateModeHint();
  }

  // Keyboard instructions, which the stylesheet leaves out on phones.
  function keyboardHint() {
    var hint = document.createElement('span');
    hint.className = 'hunkyard-live-hint-keys';
    hint.append.apply(hint, arguments);
    return hint;
  }

  function updateModeHint() {
    updateLiveShortcutHints();
    var hint = document.getElementById('liveModeHint');
    var body = document.getElementById('liveModeHintBody');
    var key = document.getElementById('liveModeShortcut');
    var binding = pinShortcutBinding();
    var bindingLabel = pinShortcutLabel(binding);
    var isPin = state.mode === 'pin';
    var isArea = state.mode === 'area';
    var ready = state.agentConnectionState === 'ready';
    var pickingOnCanvas = draftPickerHidPanel && pickingDraftTarget;
    var pickCancel = document.getElementById('liveDraftPickCancel');
    var dismiss = document.getElementById('liveModeHintDismiss');
    if (pickCancel) pickCancel.hidden = !pickingOnCanvas;
    if (dismiss) dismiss.hidden = pickingOnCanvas;
    if (key) {
      key.textContent = bindingLabel;
      key.hidden = !binding;
    }
    // Persistent mode strip — stays visible across Browse↔Comment so the
    // chrome doesn't jump. Cookie-gated after Dismiss. Hidden while the
    // agent is still connecting / unavailable (Flash covers that case).
    if (hint) {
      hint.dataset.mode = state.mode;
      hint.hidden = !ready || !!state.readOnly || !!state.reanchorPending || (!isArea && !pickingOnCanvas && modeHintDismissed());
    }
    if (body && pickingOnCanvas) {
      body.textContent = targetToReplace ? 'Select a replacement element on this page.' :
        'Select an element on this page. Use Browse to switch pages.';
    } else if (body) {
      body.replaceChildren();
      var strong = document.createElement('strong');
      strong.textContent = isArea ? 'Drawing an area' : isPin ? 'Commenting' : 'Browsing';
      body.appendChild(strong);
      if (isArea) {
        body.append(' — drag or choose two corners.', keyboardHint(' Use arrow keys and Enter from the keyboard. Esc cancels.'));
      } else if (isPin) {
        var pinKbd = document.createElement('kbd');
        pinKbd.textContent = bindingLabel || 'P';
        body.append(' — click or tap an element to leave feedback.',
          keyboardHint(' Press Enter on a focused control, or ', pinKbd, ' to browse.'));
      } else if (binding) {
        body.append(' — press ');
        var navKbd = document.createElement('kbd');
        navKbd.textContent = bindingLabel;
        body.appendChild(navKbd);
        body.append(' or choose Comment to leave feedback.');
      } else {
        body.append(' — choose Comment to leave feedback.');
      }
    }
    var commentBtn = els.modeToggle && els.modeToggle.querySelector('.toggle-btn[data-mode="pin"]');
    // Keep the Loading… title while the pin button is still disabled.
    if (commentBtn && !commentBtn.hasAttribute('disabled')) {
      var ariaLabel = binding ? 'Comment mode (' + bindingLabel + ')' : 'Comment mode';
      commentBtn.setAttribute('aria-label', ariaLabel);
      commentBtn.setAttribute('title', ariaLabel);
    }
    reflowFitViewport();
  }

  function updatePinButton() {
    if (!els.modeToggle) return;
    var pinBtn = els.modeToggle.querySelector('.toggle-btn[data-mode="pin"]');
    if (!pinBtn) return;
    var ready = state.agentConnectionState === 'ready' && !state.readOnly;
    els.modeToggle.querySelector('[data-mode="area"]').disabled = !ready;
    if (ready) {
      pinBtn.removeAttribute('disabled');
    } else {
      pinBtn.setAttribute('disabled', '');
      // Keep a Loading… title while unavailable/connecting so the disabled
      // button's purpose is clear.
      if (state.agentConnectionState === 'unavailable') {
        pinBtn.setAttribute('title', 'Commenting unavailable');
      } else {
        pinBtn.setAttribute('title', 'Loading…');
      }
    }
    updateModeHint();
  }

  function updateConnectionUI() {
    var chip = document.getElementById('liveConnStatus');
    var textEl = document.getElementById('liveConnStatusText');
    var flash = document.getElementById('liveUnavailableFlash');
    var s = state.agentConnectionState || 'connecting';
    // Navbar chip: connecting / unavailable only. Ready is silent.
    if (chip) {
      chip.dataset.state = s;
      if (s === 'ready') {
        chip.hidden = true;
      } else {
        chip.hidden = false;
        if (textEl) {
          textEl.textContent = s === 'connecting' ? 'Connecting…' : 'Unavailable';
        }
      }
    }
    // Non-dismissible Flash when commenting cannot start. Guide link lives
    // in the markup — Retry was removed (iframe reload rarely fixes CSP /
    // missing </body> / meta CSP failures).
    if (flash) flash.hidden = s !== 'unavailable';
    if (s === 'unavailable' && state.mode !== 'navigate') {
      // Force Browse so the toggle matches what the user can actually do.
      state.mode = 'navigate';
      setActiveModeButton();
    }
    if (s === 'connecting') {
      announce('Connecting to Hunkyard');
    } else if (s === 'ready') {
      announce('Ready to comment');
    } else {
      announce('Commenting unavailable');
    }
    updatePinButton();
    updateStepRecordingControl();
    reflowFitViewport();
  }

  var previousAreaMode = 'navigate';
  function cancelArea() {
    setMode(previousAreaMode);
    els.modeToggle.querySelector('[data-mode="area"]').focus();
  }

  function setMode(value) {
    var next = value === 'area' ? 'area' : value === 'pin' ? 'pin' : 'navigate';
    if (state.mode === next) return;
    // Pin mode requires a connected agent. Navigate is always allowed so the
    // user can browse even when commenting is unavailable.
    if (next !== 'navigate' && (state.readOnly || state.agentConnectionState !== 'ready')) return;
    if (next === 'area') {
      if (composerAnchor || state.reanchorPending) {
        showToast('Save or cancel the active selection before drawing an area.');
        return;
      }
      previousAreaMode = state.mode;
    }
    if (state.reanchorPending) endReanchor('navigation');
    if (next === 'navigate') cancelDraftTargetPicking();
    state.mode = next;
    if (next !== 'navigate') finishStepRecording();
    updateStepRecordingControl();
    postToAgent({ type: 'set-mode', value: next });
    // Also flip marker tabindex so Tab does not jump into the iframe
    // while Pin mode is active.
    postToAgent({ type: 'set-marker-tabindex', value: next === 'navigate' ? 0 : -1 });
    setActiveModeButton();
    updateModeHint();
    // Announce mode change so the user knows it took effect.
    announce(next === 'area' ? 'Area mode enabled. Drag or choose two corners.' :
      next === 'pin' ? 'Comment mode enabled. Click an element to leave a comment.' : 'Browse mode enabled.');
  }
  state.setMode = setMode;

  registerInstaller(function installMode() {
    if (!els.modeToggle) return;
    // Keep Pin disabled until the agent reports ready, so a click
    // never races the iframe→agent boot. updatePinButton() re-enables.
    updatePinButton();
    els.modeToggle.addEventListener('click', function (e) {
      var btn = e.target.closest('.toggle-btn');
      if (!btn || btn.hasAttribute('disabled')) return;
      var key = btn.dataset.mode;
      if (key === 'area' && state.mode === 'area') { cancelArea(); return; }
      if (key !== 'navigate' && key !== 'pin' && key !== 'area') return;
      setMode(key);
    });
    setActiveModeButton();
    updateModeHint();
  });

  // ============================================================
  // Iframe src wired to proxy_port
  // ============================================================
  function proxyURL(pathname, routeVariant) {
    var s = state.session || {};
    var port = s.proxy_port || 0;
    if (!port) return 'about:blank';
    var p = pathname || '/';
    if (state.isPreview && p.indexOf('/preview-content') !== 0) p = '/preview-content' + p;
    var host = window.location.hostname || 'localhost';
    var url = new URL('http://' + host + ':' + port);
    url.pathname = p;
    return url.href + (/^[?#]/.test(routeVariant) ? routeVariant : '');
  }

  // Set when agent-ready arrives for the in-flight iframe navigation.
  // The iframe `load` event fires *after* deferred/sync scripts run, so
  // agent-ready usually beats `load`. Restarting the connection timer on
  // every load would wipe that ready state and falsely time out.
  var agentReadyForCurrentLoad = false;

  // Assign iframe.src for a new document. Always clear the ready latch so a
  // prior page's agent-ready cannot mask a failed injection on the next load.
  function loadIframe(url) {
    agentReadyForCurrentLoad = false;
    state.agentReady = false;
    if (composerAnchor) {
      stopDraftTargetPicking();
      refreshDraftTargets();
    }
    if (!els || !els.iframe) return;
    els.iframe.src = url;
  }

  function startConnectionTracking() {
    var connMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.connection;
    if (!connMod || !connMod.makeConnectionState) return;
    if (connectionCtl) connectionCtl.destroy();
    agentReadyForCurrentLoad = false;
    state.agentReady = false;
    state.agentConnectionState = 'connecting';
    updateConnectionUI();
    connectionCtl = connMod.makeConnectionState({
      timeoutMs: 10000,
      onChange: function (s, reason) {
        state.agentConnectionState = s;
        updateConnectionUI();
        if (s === 'unavailable') {
          try { console.warn('[live-mode] agent connection unavailable:', reason || 'timeout'); } catch (_) {}
        }
      },
    });
  }

  function onIframeLoad() {
    // Scripts (hunkyard-agent) run before `load`. If agent-ready already landed
    // for this document, keep Ready — do not recreate the timer.
    if (agentReadyForCurrentLoad) {
      // Consume the latch so the next navigation cannot inherit Ready.
      agentReadyForCurrentLoad = false;
      if (connectionCtl) connectionCtl.setReady();
      state.agentConnectionState = 'ready';
      updateConnectionUI();
      return;
    }
    // Load finished with no matching agent-ready (blocked injection, or an
    // in-iframe navigation to a page where the agent could not boot).
    startConnectionTracking();
  }

  registerInstaller(function installIframe() {
    state.currentRoute = utils.normaliseRoute(state.currentRoute);
    if (!els.iframe) return;
    els.iframe.addEventListener('load', onIframeLoad);
    loadIframe(proxyURL(state.currentRoute, state.currentRouteVariant));
    startConnectionTracking();
  });

  registerInstaller(function installModeHintDismiss() {
    var dismissBtn = document.getElementById('liveModeHintDismiss');
    if (!dismissBtn) return;
    dismissBtn.addEventListener('click', function () {
      dismissModeHint();
    });
    document.getElementById('liveDraftPickCancel').addEventListener('click', cancelDraftTargetPicking);
  });

  // ============================================================
  // Drag-resize handle on iframe right edge
  // ============================================================
  registerInstaller(function installResizer() {
    if (!els.resizer || !els.frame) return;
    var dragging = false;
    var startX = 0, startW = 0;
    var activePointerId = null;

    function onPointerMove(e) {
      if (!dragging || e.pointerId !== activePointerId) return;
      var dx = e.clientX - startX;
      var newW = Math.min(MAX_VIEWPORT_WIDTH, Math.max(MIN_VIEWPORT_WIDTH, startW + dx));
      els.frame.style.width = newW + 'px';
    }
    function onPointerUp(e) {
      if (!dragging || e.pointerId !== activePointerId) return;
      dragging = false;
      document.body.style.userSelect = '';
      try { els.resizer.releasePointerCapture(activePointerId); } catch (_) {}
      els.resizer.removeEventListener('pointermove', onPointerMove);
      els.resizer.removeEventListener('pointerup', onPointerUp);
      els.resizer.removeEventListener('pointercancel', onPointerUp);
      activePointerId = null;
      var width = Math.round(els.frame.getBoundingClientRect().width);
      if (width !== Math.round(startW)) applyCustomViewportWidth(width);
    }

    els.resizer.addEventListener('pointerdown', function (e) {
      e.preventDefault();
      dragging = true;
      activePointerId = e.pointerId;
      startX = e.clientX;
      startW = els.frame.getBoundingClientRect().width;
      document.body.style.userSelect = 'none';
      try { els.resizer.setPointerCapture(e.pointerId); } catch (_) {}
      els.resizer.addEventListener('pointermove', onPointerMove);
      els.resizer.addEventListener('pointerup', onPointerUp);
      els.resizer.addEventListener('pointercancel', onPointerUp);
    });

    els.resizer.addEventListener('keydown', function (e) {
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
      e.preventDefault();
      var delta = e.key === 'ArrowLeft' ? -16 : 16;
      var width = Math.round(els.frame.getBoundingClientRect().width) + delta;
      applyCustomViewportWidth(Math.min(MAX_VIEWPORT_WIDTH, Math.max(MIN_VIEWPORT_WIDTH, width)));
    });
  });

  // ============================================================
  // Route detection via postMessage
  // ============================================================
  function renderBreadcrumb() {
    if (!els.routeName) return;
    if (state.isPreview && state.session && state.session.files && state.session.files.length) {
      els.routeName.textContent = state.session.files[0].path;
    } else {
      els.routeName.textContent = state.currentRoute;
    }
    els.routeName.title = els.routeName.textContent;
  }

  function recordRoute(pathname) {
    var route = utils.normaliseRoute(pathname || '/');
    state.currentRoute = route;
    if (state.routes.indexOf(route) === -1) {
      state.routes.push(route);
    }
    renderBreadcrumb();
    refreshPanel();
    // Scroll the first card for this route into view in the comments panel.
    try {
      var sel = '.comment-card[data-live-route="' + (window.CSS && CSS.escape ? CSS.escape(route) : route) + '"]';
      var first = document.querySelector(sel);
      if (first) first.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    } catch (_) {}
    announce('Route: ' + route);
  }

  registerInstaller(function installRouteDetection() {
    // Initial breadcrumb render. Subsequent route-change messages are handled
    // by the agent bridge (handleRouteChange) which calls recordRoute().
    recordRoute(state.currentRoute);
  });

  // ============================================================
  // Round counter from /api/session.review_round.
  // /api/review-cycle is POST-only (405 on GET); session payload already
  // carries review_round, and SSE live-round-start updates it on bumps.
  // ============================================================
  registerInstaller(function installRound() {
    if (!els.round) return;
    var n = (state.session && state.session.review_round) || 1;
    state.currentRound = n;
    els.round.textContent = n > 1 ? 'Round #' + n : '';
  });

  // ============================================================
  // Comments panel — empty state + grouped renderer + filter pill +
  // expand-all + show/hide toggle + resize. All concerns are scoped to
  // the right-side panel and live in live-mode.panel-render.js. We
  // create a controller bound to local state/els here, then register its
  // installers and refresh hooks.
  // ============================================================
  var panelHelpers = (window.hunkyard && window.hunkyard.live && window.hunkyard.live.panel) || null;
  var panelRenderMod = (window.hunkyard && window.hunkyard.live && window.hunkyard.live.panelRender) || null;
  var panelCtl = panelRenderMod && panelRenderMod.create({
    state: state,
    els: els,
    utils: utils,
    shared: shared,
    refreshPanel: refreshPanel,
    panelHelpers: panelHelpers,
    onPanelToggled: onCommentsPanelToggled,
    isEditingTargets: function (id) { return !!targetEdit && targetEdit.pinId === id; },
    mountTargetEditor: mountTargetEditor,
  });
  registerPanelRefresh(function () {
    if (targetEdit && !lookupPin(targetEdit.pinId)) closeComposer();
    if (panelCtl) panelCtl.renderCommentsPanel();
  });
  registerPanelRefresh(function () { if (panelCtl) panelCtl.updateUnresolvedBadge(); });
  registerPanelRefresh(updateLiveShortcutHints);
  registerInstaller(function installMarkerVisibility() {
    var markerSetting = 'hunkyard:hide-live-markers:' + state.session.session_key;
    try { state.markersHidden = localStorage.getItem(markerSetting) === 'true'; } catch (_) { state.markersHidden = false; }
    var actions = els.commentsPanel && els.commentsPanel.querySelector('.comments-panel-header-actions');
    if (!actions) return;
    var toggle = document.createElement('button');
    toggle.type = 'button';
    toggle.className = 'btn btn-sm hunkyard-live-markers-toggle';
    toggle.textContent = 'Hide markers';
    toggle.dataset.liveShortcut = 'toggle_live_markers';
    toggle.setAttribute('aria-pressed', String(state.markersHidden));
    toggle.addEventListener('click', function () {
      state.markersHidden = !state.markersHidden;
      toggle.setAttribute('aria-pressed', String(state.markersHidden));
      try { localStorage.setItem(markerSetting, String(state.markersHidden)); } catch (_) {}
      pushPinsToAgent();
    });
    actions.appendChild(toggle);
  });
  registerInstaller(function installPanel() { refreshPanel(); });
  registerInstaller(function installFilterPillAndExpandAll() {
    if (panelCtl) panelCtl.installFilterPillAndExpandAll();
  });
  registerInstaller(function installCommentsPanelToggle() {
    if (panelCtl) panelCtl.installCommentsPanelToggle();
  });
  registerInstaller(function installCommentsPanelResize() {
    if (panelCtl) panelCtl.installCommentsPanelResize();
  });
  // Runs once the comments panel has its saved state and width.
  registerInstaller(applyStartingViewport);
  registerInstaller(function installPanelCardRendererClick() {
    if (panelCtl) panelCtl.installPanelCardRendererClick();
  });

  var stepRecording = null;
  var stepRecordingID = 0;
  var stepRecordingTimer;
  var recordStepsButton;

  var MAX_STEP_RECORDINGS = 4;

  function updateStepRecordingControl() {
    if (!recordStepsButton) return;
    recordStepsButton.hidden = !stepRecording && (state.mode !== 'navigate' || !!targetEdit || draftStepRecordings.length > 0);
    recordStepsButton.disabled = !stepRecording && !state.agentReady;
    var label = stepRecording ? 'Stop recording' : 'Record steps';
    recordStepsButton.title = label;
    recordStepsButton.setAttribute('aria-label', label);
    recordStepsButton.innerHTML = (stepRecording ? window.hunkyard.icons.ICON_STOP : window.hunkyard.icons.ICON_RECORD) +
      '<span class="hunkyard-live-step-label">' + (stepRecording ? 'Stop' : 'Record') + '</span>';
    updateLiveShortcutHints();
    recordStepsButton.toggleAttribute('data-recording', !!stepRecording);
  }

  function syncStepRecording() {
    if (stepRecording) postToAgent({
      type: 'set-step-recording', recording_id: stepRecording.id, until: stepRecording.until,
    });
  }

  function startStepRecording() {
    if (stepRecording || !state.agentReady || targetEdit ||
        draftStepRecordings.length >= MAX_STEP_RECORDINGS || (composerInFlight && composerInFlight.busy())) return;
    setMode('navigate');
    var duration = window.hunkyard.agentProtocol.STEP_RECORDING.durationMs;
    stepRecording = { id: ++stepRecordingID, until: Date.now() + duration, steps: [] };
    stepRecordingTimer = setTimeout(finishStepRecording, duration);
    ensureComposerHost().hidden = true;
    if (panelCtl && state.commentsPanelOpen && window.matchMedia('(max-width: 900px)').matches) {
      panelCtl.applyCommentsPanelOpen(false);
    }
    syncStepRecording();
    updateStepRecordingControl();
    recordStepsButton.focus();
    announce('Recording steps');
  }

  function takeRecordedSteps() {
    if (!stepRecording) return;
    clearTimeout(stepRecordingTimer);
    stepRecording.until = 0;
    syncStepRecording();
    var steps = stepRecording.steps;
    stepRecording = null;
    ensureComposerHost().hidden = false;
    updateStepRecordingControl();
    return steps;
  }

  function finishStepRecording(focusDraft) {
    var steps = takeRecordedSteps();
    if (!steps) return;
    var host = ensureComposerHost();
    if (steps.length) draftStepRecordings.push(steps);
    if (!steps.length && !host.dataset.active) {
      showToast('No steps recorded.');
      return;
    }
    if (!state.commentsPanelOpen && panelCtl) panelCtl.applyCommentsPanelOpen(true);
    if (!host.dataset.active) {
      host.innerHTML = window.hunkyard.live.composer.renderComposerHTML(null);
      host.dataset.active = '1';
      bindNewComposer(host, null);
    } else {
      refreshDraftRecordings();
    }
    refreshComposerThreadChoice();
    updateStepRecordingControl();
    if (focusDraft) host.querySelector('.hunkyard-live-composer-body').focus();
    announce(steps.length ? 'Recording added to comment draft' : 'No steps recorded');
  }

  function clearPageRecordings() {
    takeRecordedSteps();
    draftStepRecordings = [];
    refreshDraftRecordings();
  }

  function handleRecordedStep(message) {
    if (!stepRecording || message.recording_id !== stepRecording.id) return;
    if (Date.now() >= stepRecording.until) { finishStepRecording(); return; }
    stepRecording.steps.push({ action: message.action, target: message.target, label: message.label });
    if (stepRecording.steps.length >= window.hunkyard.agentProtocol.STEP_RECORDING.maxSteps) finishStepRecording();
  }

  registerInstaller(function installStepRecording() {
    if (!els.modeToggle) return;
    recordStepsButton = document.createElement('button');
    recordStepsButton.type = 'button';
    recordStepsButton.className = 'btn btn-sm hunkyard-live-step-control';
    recordStepsButton.dataset.liveShortcut = 'toggle_step_recording';
    els.viewportToggle.before(recordStepsButton);
    recordStepsButton.addEventListener('click', function () {
      if (stepRecording) finishStepRecording(true);
      else startStepRecording();
    });
    window.addEventListener('pagehide', clearPageRecordings);
    updateStepRecordingControl();
  });


  // Finish Review (parity with code-review's finish flow)
  //
  // - "no changes this round" warns when all unresolved comments were carried
  //   forward and the user hasn't acted this round
  // - waitingOverlay + clipboard + back-to-editing reuse the existing modal
  // ============================================================
  function updateFinishBtn() {
    var btn = document.getElementById('finishBtn');
    if (!btn) return;
    if (state.uiState === 'waiting') return;
    btn.textContent = 'Review changes';
    btn.disabled = false;
    btn.classList.add('btn-primary');
    shared.lockFinishBtnIfStopped(btn);
  }
  registerPanelRefresh(updateFinishBtn);

  function setUIState(s) {
    state.uiState = s;
    var btn = document.getElementById('finishBtn');
    var overlay = document.getElementById('waitingOverlay');
    if (s === 'reviewing') {
      // Leaving the waiting dialog ("Back to editing", backdrop click, a new
      // round arriving) must kill any auto-close countdown — otherwise it
      // keeps ticking behind the dismissed overlay and closes the tab.
      shared.clearAutoCloseTimers();
      if (btn) {
        btn.disabled = false;
        btn.classList.add('btn-primary');
      }
      if (overlay) shared.closeModal(overlay);
      var edits = document.getElementById('waitingEdits');
      if (edits) edits.textContent = '';
      updateFinishBtn();
    } else if (s === 'waiting') {
      if (btn) {
        btn.textContent = 'Waiting…';
        btn.disabled = true;
        btn.classList.remove('btn-primary');
        shared.lockFinishBtnIfStopped(btn);
      }
      var edits2 = document.getElementById('waitingEdits');
      if (edits2) edits2.textContent = '';
      var prompt = document.getElementById('waitingPrompt');
      if (prompt) prompt.style.display = '';
      var clip = document.getElementById('waitingClipboard');
      if (clip) clip.style.display = '';
      var copyRow = document.getElementById('promptCopyRow');
      if (copyRow) copyRow.style.display = '';
      if (overlay) {
        shared.openModal(overlay, {
          focus: document.getElementById('backToEditing'),
          opener: btn,
          onCancel: function () { setUIState('reviewing'); },
        });
      }
    }
  }

  function canSubmitLiveReview() {
    if (state.reanchorPending) {
      showToast('Select a new target or cancel re-anchoring before submitting the review.');
      return false;
    }
    if ((composerInFlight && composerInFlight.busy()) ||
        (replyInFlight && replyInFlight.size()) ||
        (editInFlight && editInFlight.size())) {
      showToast('Feedback is still saving. Submit the review when it finishes.');
      return false;
    }
    if (hasTargetEdits()) {
      showToast('Save or cancel your target edits before submitting the review.');
      if (draftPickerHidPanel) cancelDraftTargetPicking();
      if (!state.commentsPanelOpen && panelCtl) panelCtl.applyCommentsPanelOpen(true);
      focusTargetEditorAction();
      return false;
    }

    if (stepRecording) {
      showToast('Stop recording before submitting the review.');
      recordStepsButton.focus();
      return false;
    }
    var pinDraft = document.querySelector('.hunkyard-live-composer-body');
    if (pinDraft && !pinDraft.value.trim() && !draftStepRecordings.length) pinDraft = null;
    var thread = (state.comments || []).find(function (c) {
      return c && ((c._replyOpen && (c._replyDraft || '').trim()) ||
        (c._editOpen && c._editDraft != null && c._editDraft.trim() !== (c.body || '').trim()) ||
        changedReplyEditID(c));
    });
    if (!pinDraft && !thread) return true;

    showToast('Save or cancel your draft before submitting the review.');
    if (draftPickerHidPanel) cancelDraftTargetPicking();
    if (!state.commentsPanelOpen && panelCtl) panelCtl.applyCommentsPanelOpen(true);
    if (pinDraft) {
      pinDraft.focus();
    } else {
      if ((state.liveFilter === 'open' && thread.resolved) ||
          (state.liveFilter === 'resolved' && !thread.resolved)) {
        document.querySelector('#commentsFilterPill [data-filter="all"]').click();
      }
      var replyID = changedReplyEditID(thread);
      var editor = replyID ? replyEditSelector(replyID)
        : thread._replyOpen && (thread._replyDraft || '').trim()
          ? '.hunkyard-live-reply-textarea' : '.hunkyard-live-edit-textarea';
      focusThreadEditor(thread.id, editor);
    }
    return false;
  }

  async function doFinishReview() {
    if (!canSubmitLiveReview()) return null;
    return await shared.runFinishReview({
      dedup: finishInFlight,
      canSubmit: canSubmitLiveReview,
      onApproved: function () { setUIState('waiting'); },
      onWaiting: function () { setUIState('waiting'); },
      onError: function (err) {
        console.error('[live-mode] finish review failed:', err);
        showToast('Failed to finish review');
      },
    });
  }
  // Finishes only if every comment was resolved, so a failure never ships
  // comments the reviewer meant to close.
  async function resolveAllAndFinish() {
    if (!canSubmitLiveReview()) return;
    var failed = await finishInFlight.run(resolveAllComments);
    if (failed === undefined) return;
    refreshPanel();
    if (failed > 0) {
      showToast('Could not resolve ' + failed + (failed === 1 ? ' comment' : ' comments') + '; the review was not finished.');
      return;
    }
    await doFinishReview();
  }

  // Resolves every open comment and returns how many could not be resolved.
  async function resolveAllComments() {
    var failed = 0;
    var all = state.comments || [];
    for (var i = 0; i < all.length; i++) {
      var c = all[i];
      if (!c || c.resolved) continue;
      var path = commentStoragePath(c);
      try {
        var rr = await fetch('/api/comment/' + encodeURIComponent(c.id) + '/resolve?path=' + encodeURIComponent(path), {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ resolved: true }),
        });
        if (!rr.ok) throw new Error('resolve-all HTTP ' + rr.status);
        c.resolved = true;
      } catch (e) {
        console.warn('[live-mode] could not resolve comment:', c.id, e);
        failed++;
      }
    }
    return failed;
  }

  registerInstaller(function installFinishReview() {
    var finishBtn = document.getElementById('finishBtn');
    if (!finishBtn) return;
    state.uiState = 'reviewing';
    updateFinishBtn();

    finishBtn.addEventListener('click', function () {
      if (state.uiState !== 'reviewing' || !canSubmitLiveReview()) return;
      var all = state.comments || [];
      var unresolved = 0;
      var hasNew = false;
      for (var i = 0; i < all.length; i++) {
        var c = all[i];
        if (!c) continue;
        if (!c.resolved) unresolved++;
        if (!c.carried_forward) hasNew = true;
      }
      if (!state.userActedThisRound && !hasNew && unresolved > 0) {
        var overlay = document.getElementById('noChangesOverlay');
        if (overlay) {
          shared.openModal(overlay, { focus: document.getElementById('noChangesGoBack'), onCancel: hideNoChanges });
        }
        return;
      }
      doFinishReview();
    });

    var back = document.getElementById('backToEditing');
    if (back) back.addEventListener('click', function () { setUIState('reviewing'); });

    var overlay = document.getElementById('waitingOverlay');
    if (overlay) {
      overlay.addEventListener('click', function (e) {
        if (e.target === overlay) setUIState('reviewing');
      });
    }

    var clip = document.getElementById('waitingClipboard');
    if (clip) {
      clip.addEventListener('click', async function () {
        var p = document.getElementById('waitingPrompt');
        var text = p ? p.textContent : '';
        try {
          await navigator.clipboard.writeText(text);
          var label = clip.querySelector('.copy-label');
          if (label) label.textContent = 'Copied';
          clip.classList.add('copied');
          clip.setAttribute('aria-label', 'Copied');
          setTimeout(function () {
            if (label) label.textContent = 'Copy';
            clip.classList.remove('copied');
            clip.setAttribute('aria-label', 'Copy prompt to clipboard');
          }, 2000);
        } catch (_) {}
      });
    }

    function hideNoChanges() {
      var ov = document.getElementById('noChangesOverlay');
      if (ov) shared.closeModal(ov);
    }
    var resolveAll = document.getElementById('noChangesResolveAll');
    if (resolveAll) resolveAll.addEventListener('click', async function () {
      hideNoChanges();
      await resolveAllAndFinish();
    });
    var sendAnyway = document.getElementById('noChangesSendAnyway');
    if (sendAnyway) sendAnyway.addEventListener('click', async function () {
      hideNoChanges();
      await doFinishReview();
    });
    var goBack = document.getElementById('noChangesGoBack');
    if (goBack) goBack.addEventListener('click', hideNoChanges);
  });

  // loadAllComments delegates to the shared comments-loader module. The
  // loader refetches /api/session before reading files so a stale cached
  // `files: []` (the live daemon's pre-first-pin state captured at boot)
  // doesn't suppress every subsequent reload. Without that refresh, a
  // reply posted via `hunkyard comment --reply-to` between rounds was
  // invisible until a full browser refresh — see the module header for
  // the full failure mode.
  var _commentsLoader = null;
  function getCommentsLoader() {
    if (_commentsLoader) return _commentsLoader;
    var mod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.commentsLoader;
    if (mod && typeof mod.create === 'function') {
      _commentsLoader = mod.create({ state: state, shared: shared });
    }
    return _commentsLoader;
  }
  async function loadAllComments() {
    var loader = getCommentsLoader();
    if (loader && loader.loadAllComments) return loader.loadAllComments();
    // Defensive fallback: should never happen in production (the loader
    // module is loaded by index.html before live-mode.js runs).
    return Promise.resolve();
  }

  registerInstaller(function loadComments() {
    loadAllComments().then(function () {
      refreshPanel();
      pushPinsToAgent();
    });
  });

  // ============================================================
  // Resolve / Reopen click on live pin rows. Full edit/reply parity
  // with code-review's renderCommentCard requires refactoring large
  // chunks of app.js into a shared module — deferred.
  // ============================================================
  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-comment-resolve');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    if (!id) return;
    var c = (state.comments || []).find(function (x) { return x && x.id === id; });
    var path = btn.dataset.pathname || (c && commentStoragePath(c)) || '/';
    var resolved = c ? !c.resolved : true;
    // Dedup: second click (or click on a different button targeting the same
    // pin from the panel vs. a thread row) while the first PUT is in flight
    // would race optimistic state. Per-id Set survives the async tail even
    // if the originating button is removed by refreshPanel.
    if (resolveInFlight && resolveInFlight.has(id)) return;
    if (resolveInFlight) resolveInFlight.add(id);
    btn.disabled = true;
    fetch('/api/comment/' + encodeURIComponent(id) + '/resolve?path=' + encodeURIComponent(path), {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ resolved: resolved }),
    }).then(function (r) {
      if (!r.ok) throw new Error('resolve failed: ' + r.status);
      if (c) c.resolved = resolved;
      state.userActedThisRound = true;
      refreshPanel();
      // Repaint the iframe overlay: live-mode-pin-filter drops resolved
      // pins from the set-pins payload, so the marker for the just-resolved
      // (or just-reopened) pin must be re-pushed in the originating tab.
      // Without this, the marker stays painted until the next chrome boot.
      pushPinsToAgent();
    }).catch(function (err) {
      showToast('Resolve failed: ' + (err && err.message || err));
    }).finally(function () {
      btn.disabled = false;
      if (resolveInFlight) resolveInFlight.delete(id);
    });
  });

  // ============================================================
  // Reply on live-mode comment rows.
  // Endpoint: POST /api/comment/{id}/replies?path=<pathname>
  // The row template renders an inline composer when c._replyOpen is set.
  // Draft text is held on c._replyDraft so it survives panel re-renders
  // (matching code-review's activeReplyForms behaviour).
  // ============================================================
  function findCommentById(id) {
    return (state.comments || []).find(function (x) { return x && x.id === id; });
  }

  function commentStoragePath(c) {
    if (!c) return '/';
    return c.file_path || (c.dom_anchor && c.dom_anchor.pathname) || c.path || '/';
  }

  function focusThreadEditor(id, editor) {
    requestAnimationFrame(function () {
      var card = document.querySelector('.hunkyard-live-comment-row[data-comment-id="' + (window.CSS && CSS.escape ? CSS.escape(id) : id) + '"]');
      if (!card) return;
      var ta = card.querySelector(editor);
      if (!ta) return;
      var expand = card.querySelector('.comment-collapse-btn[aria-label="Expand comment"]');
      if (expand) expand.click();
      ta.focus();
      try { ta.setSelectionRange(ta.value.length, ta.value.length); } catch (_) {}
    });
  }

  function closeReplyComposer(c) {
    if (!c) return;
    c._replyOpen = false;
    c._replyDraft = '';
    if (c.id) draftMod.clearDraft('live-reply-' + c.id);
    refreshPanel();
  }

  document.addEventListener('click', function (e) {
    // Don't open the reply-create composer when the user clicked Edit/Delete
    // affordances inside an existing reply, or the parent-comment Delete
    // button (those have their own handlers and would otherwise double-fire
    // and `refreshPanel` would wipe our inline edit textarea).
    if (e.target.closest && (
      e.target.closest('.hunkyard-live-reply-edit') ||
      e.target.closest('.hunkyard-live-reply-delete') ||
      e.target.closest('.hunkyard-live-comment-delete')
    )) return;
    var btn = e.target.closest && e.target.closest('button.hunkyard-live-comment-reply');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    if (!id) return;
    var c = findCommentById(id);
    if (!c) return;
    c._replyOpen = true;
    var saved = draftMod.loadDraft('live-reply-' + id);
    if (saved && saved.body && !c._replyDraft) { c._replyDraft = saved.body; }
    refreshPanel();
    focusThreadEditor(id, '.hunkyard-live-reply-textarea');
  });

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-reply-cancel');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    var c = findCommentById(id);
    if (!c) return;
    var ta = btn.closest('.hunkyard-live-reply-composer').querySelector('textarea');
    var dirty = ta.value.trim().length > 0;
    if (dirty) {
      var ok = window.confirm('Discard reply?');
      if (!ok) return;
    }
    closeReplyComposer(c);
  });

  async function submitReply(c, pathname, body, saveBtn, errEl) {
    if (!c || !c.id || !body) return;
    // Dedup: Cmd+Enter inside the textarea synthesizes saveBtn.click(), so
    // a fast double-tap or a click+Cmd+Enter race could double-post.
    if (replyInFlight && replyInFlight.has(c.id)) return;
    if (replyInFlight) replyInFlight.add(c.id);
    if (saveBtn) saveBtn.disabled = true;
    if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
    try {
      var url = '/api/comment/' + encodeURIComponent(c.id) + '/replies?path=' + encodeURIComponent(pathname || '/');
      var res = await fetch(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ body: body, author: (state.config && state.config.author) || '' }),
      });
      if (!res.ok) throw new Error('Server returned ' + res.status);
      var reply = await res.json();
      c.replies = Array.isArray(c.replies) ? c.replies : [];
      c.replies.push(reply);
      c._replyOpen = false;
      c._replyDraft = '';
      if (c.id) draftMod.clearDraft('live-reply-' + c.id);
      state.userActedThisRound = true;
      refreshPanel();
    } catch (err) {
      if (errEl) {
        errEl.hidden = false;
        errEl.textContent = String(err && err.message || err);
      } else {
        showToast('Reply failed: ' + (err && err.message || err));
      }
      if (saveBtn) saveBtn.disabled = false;
    } finally {
      if (replyInFlight) replyInFlight.delete(c.id);
    }
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-reply-save');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    var c = findCommentById(id);
    if (!c) return;
    var path = btn.dataset.pathname || commentStoragePath(c) || '/';
    var form = btn.closest('.hunkyard-live-reply-composer');
    var errEl = form.querySelector('.hunkyard-live-text-form-error');
    var body = form.querySelector('textarea').value.trim();
    if (window.hunkyard.shared.hasPendingUpload(body)) {
      errEl.hidden = false;
      errEl.textContent = 'Wait for the image to finish uploading.';
      return;
    }
    submitReply(c, path, body, btn, errEl);
  });

  // ============================================================
  // Reply edit / delete — parity with code-review's `editReply` /
  // `deleteReply` (app.js: renderReplyList wires these directly on each
  // reply's edit/delete buttons). Live-mode renders the same chrome via
  // makeReplyListBuilder (see live-mode.row.js: .hunkyard-live-reply-edit /
  // .hunkyard-live-reply-delete) but the click wiring lived nowhere — replies
  // appeared editable but nothing happened on click.
  //
  // Endpoints are mode-agnostic:
  //   PUT    /api/comment/{id}/replies/{rid}?path=<pathname>
  //   DELETE /api/comment/{id}/replies/{rid}?path=<pathname>
  // ============================================================
  function replyMutationUrl(commentId, replyId, pathname) {
    return '/api/comment/' + encodeURIComponent(commentId) +
      '/replies/' + encodeURIComponent(replyId) +
      '?path=' + encodeURIComponent(pathname || '/');
  }

  function findReply(comment, replyId) {
    return ((comment && comment.replies) || []).find(function (r) { return r && r.id === replyId; });
  }

  function changedReplyEditID(comment) {
    return Object.keys(comment._replyEdits || {}).find(function (replyId) {
      var reply = findReply(comment, replyId);
      return reply && comment._replyEdits[replyId].trim() !== (reply.body || '').trim();
    });
  }

  function replyEditSelector(replyId) {
    return '.hunkyard-live-reply-edit-textarea[data-reply-id="' + CSS.escape(replyId) + '"]';
  }

  function closeReplyEdit(comment, replyId) {
    delete (comment._replyEdits || {})[replyId];
    refreshPanel();
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-reply-edit');
    if (!btn) return;
    e.stopPropagation();
    var c = findCommentById(btn.dataset.commentId);
    var reply = findReply(c, btn.dataset.replyId);
    if (!reply) return;
    c._replyEdits = c._replyEdits || {};
    if (c._replyEdits[reply.id] === undefined) c._replyEdits[reply.id] = reply.body || '';
    refreshPanel();
    focusThreadEditor(c.id, replyEditSelector(reply.id));
  });

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-reply-edit-cancel');
    if (!btn) return;
    e.stopPropagation();
    var c = findCommentById(btn.dataset.commentId);
    if (c) closeReplyEdit(c, btn.dataset.replyId);
  });

  document.addEventListener('click', async function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-reply-edit-save');
    if (!btn) return;
    e.stopPropagation();
    var commentId = btn.dataset.commentId;
    var replyId = btn.dataset.replyId;
    var c = findCommentById(commentId);
    if (!c) return;
    var form = btn.closest('.hunkyard-live-reply-edit-form');
    var errEl = form.querySelector('.hunkyard-live-text-form-error');
    var body = form.querySelector('textarea').value.trim();
    if (!body) return;
    if (window.hunkyard.shared.hasPendingUpload(body)) {
      errEl.hidden = false;
      errEl.textContent = 'Wait for the image to finish uploading.';
      return;
    }
    var editKey = 'reply:' + replyId;
    if (editInFlight && editInFlight.has(editKey)) return;
    if (editInFlight) editInFlight.add(editKey);
    btn.disabled = true;
    try {
      var res = await fetch(replyMutationUrl(commentId, replyId, commentStoragePath(c)), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ body: body }),
      });
      if (!res.ok) throw new Error('Server returned ' + res.status);
    } catch (err) {
      btn.disabled = false;
      showToast('Edit failed: ' + (err && err.message || err));
      return;
    } finally {
      if (editInFlight) editInFlight.delete(editKey);
    }
    // Optimistic local update — comment-changed SSE refreshes canonical state.
    var latest = findCommentById(commentId) || c;
    var reply = findReply(latest, replyId);
    if (reply) reply.body = body;
    state.userActedThisRound = true;
    closeReplyEdit(latest, replyId);
  });

  document.addEventListener('input', function (e) {
    var ta = e.target;
    if (!ta || !ta.classList || !ta.classList.contains('hunkyard-live-reply-edit-textarea')) return;
    var c = findCommentById(ta.dataset.commentId);
    if (c && c._replyEdits) c._replyEdits[ta.dataset.replyId] = ta.value;
  });

  document.addEventListener('keydown', function (e) {
    var ta = e.target;
    if (!ta || !ta.classList || !ta.classList.contains('hunkyard-live-reply-edit-textarea') || e.isComposing) return;
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      e.stopPropagation();
      ta.closest('.hunkyard-live-reply-edit-form').querySelector('.hunkyard-live-reply-edit-save').click();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      var c = findCommentById(ta.dataset.commentId);
      if (c) closeReplyEdit(c, ta.dataset.replyId);
    }
  });

  // Typing answers the form's complaint.
  document.addEventListener('input', function (e) {
    var form = e.target.closest && e.target.closest('.hunkyard-live-text-form, .hunkyard-live-composer');
    var error = form && form.querySelector('.hunkyard-live-text-form-error, .hunkyard-live-composer-error');
    if (error) error.hidden = true;
  });

  document.addEventListener('click', async function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-reply-delete');
    if (!btn) return;
    e.stopPropagation();
    var commentId = btn.dataset.commentId;
    var replyId = btn.dataset.replyId;
    if (!commentId || !replyId) return;
    var c = findCommentById(commentId);
    if (!c) return;
    await shared.deleteWithUndo({
      url: replyMutationUrl(commentId, replyId, commentStoragePath(c)),
      noun: 'Reply',
      returnFocus: function () { focusThreadEditor(commentId, '.comment-collapse-btn'); },
      onDeleted: function () {
        var latest = findCommentById(commentId) || c;
        if (Array.isArray(latest.replies)) {
          latest.replies = latest.replies.filter(function (r) { return r && r.id !== replyId; });
        }
        if (latest._replyEdits) delete latest._replyEdits[replyId];
        state.userActedThisRound = true;
        refreshPanel();
      },
      onRestored: async function (undoFromKeyboard) {
        await reloadRestoredPins();
        if (undoFromKeyboard) focusThreadEditor(commentId, '.hunkyard-live-reply-delete[data-reply-id="' + CSS.escape(replyId) + '"]');
      },
    });
  });

  async function reloadRestoredPins() {
    state.userActedThisRound = true;
    await loadAllComments();
    refreshPanel();
    pushPinsToAgent();
  }

  // Delete top-level live pin — DELETE /api/comment/{id}?path=<pathname>.
  // Mirrors code-review's deleteComment in app.js (no confirm prompt) but
  // routes through the live-mode state path so SSE/round-state updates
  // stay consistent.
  document.addEventListener('click', async function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-comment-delete');
    if (!btn) return;
    e.stopPropagation();
    var commentId = btn.dataset.commentId;
    if (!commentId) return;
    var c = findCommentById(commentId);
    if (!c) return;
    var pathname = btn.dataset.pathname || commentStoragePath(c) || '/';
    await shared.deleteWithUndo({
      url: '/api/comment/' + encodeURIComponent(commentId) + '?path=' + encodeURIComponent(pathname),
      noun: 'Comment',
      returnFocus: function () {
        var remaining = document.querySelector('.hunkyard-live-comment-row .comment-collapse-btn');
        if (remaining) remaining.focus();
      },
      onDeleted: function () {
        if (Array.isArray(state.comments)) {
          state.comments = state.comments.filter(function (cc) { return cc && cc.id !== commentId; });
        }
        state.userActedThisRound = true;
        refreshPanel();
        pushPinsToAgent();
      },
      onRestored: async function (undoFromKeyboard) {
        await reloadRestoredPins();
        if (undoFromKeyboard) focusThreadEditor(commentId, '.hunkyard-live-comment-delete');
      },
    });
  });

  // Keep the in-memory draft in sync so refreshPanel doesn't drop typed text.
  // Also persist to localStorage via hunkyard-draft module.
  document.addEventListener('input', function (e) {
    var ta = e.target;
    if (!ta.matches || !ta.matches('.hunkyard-live-reply-textarea')) return;
    var card = ta.closest('.hunkyard-live-comment-row');
    var id = card && card.dataset.commentId;
    if (!id) return;
    var c = findCommentById(id);
    if (!c) return;
    c._replyDraft = ta.value;
    draftMod.saveDraft('live-reply-' + id, { body: ta.value, savedAt: Date.now() });
  });

  document.addEventListener('keydown', function (e) {
    var ta = e.target;
    if (!ta || !ta.classList || !ta.classList.contains('hunkyard-live-reply-textarea')) return;
    if (e.isComposing) return;
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      e.stopPropagation();
      ta.closest('.hunkyard-live-reply-composer').querySelector('.hunkyard-live-reply-save').click();
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      var card2 = ta.closest('.hunkyard-live-comment-row');
      var id = card2 && card2.dataset.commentId;
      var c = id ? findCommentById(id) : null;
      if (!c) return;
      var dirty = ta.value.trim().length > 0;
      if (dirty) {
        var ok = window.confirm('Discard reply?');
        if (!ok) return;
      }
      closeReplyComposer(c);
    }
  });

  // ============================================================
  // Edit on live-mode comment rows.
  // Endpoint: PUT /api/comment/{id}?path=<pathname>
  // The row template renders an inline editor when c._editOpen is set.
  // Draft text held on c._editDraft so it survives panel re-renders.
  // ============================================================
  function closeEditComposer(c) {
    if (!c) return;
    c._editOpen = false;
    c._editDraft = null;
    if (c.id) draftMod.clearDraft('live-edit-' + c.id);
    refreshPanel();
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-comment-edit');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    if (!id) return;
    var c = findCommentById(id);
    if (!c) return;
    c._editOpen = true;
    var savedEdit = draftMod.loadDraft('live-edit-' + id);
    c._editDraft = (savedEdit && savedEdit.body) ? savedEdit.body : (c.body || '');
    refreshPanel();
    focusThreadEditor(id, '.hunkyard-live-edit-textarea');
  });

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-edit-cancel');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    var c = findCommentById(id);
    if (!c) return;
    var ta = btn.closest('.hunkyard-live-edit-composer').querySelector('textarea');
    var dirty = ta.value.trim() !== (c.body || '').trim();
    if (dirty) {
      var ok = window.confirm('Discard edit?');
      if (!ok) return;
    }
    closeEditComposer(c);
  });

  async function submitEdit(c, pathname, body, saveBtn, errEl) {
    if (!c || !c.id) return;
    // Dedup: same multi-source-trigger surface as reply submit.
    if (editInFlight && editInFlight.has(c.id)) return;
    if (editInFlight) editInFlight.add(c.id);
    if (saveBtn) saveBtn.disabled = true;
    if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
    try {
      var url = '/api/comment/' + encodeURIComponent(c.id) + '?path=' + encodeURIComponent(pathname || '/');
      var res = await fetch(url, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ body: body }),
      });
      if (!res.ok) throw new Error('Server returned ' + res.status);
      // Optimistic update — update body and close editor; comment-changed SSE
      // will refresh from canonical state.
      c.body = body;
      c._editOpen = false;
      c._editDraft = null;
      if (c.id) draftMod.clearDraft('live-edit-' + c.id);
      state.userActedThisRound = true;
      refreshPanel();
    } catch (err) {
      if (errEl) {
        errEl.hidden = false;
        errEl.textContent = String(err && err.message || err);
      } else {
        showToast('Edit failed: ' + (err && err.message || err));
      }
      if (saveBtn) saveBtn.disabled = false;
    } finally {
      if (editInFlight) editInFlight.delete(c.id);
    }
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.hunkyard-live-edit-save');
    if (!btn) return;
    e.stopPropagation();
    var id = btn.dataset.commentId;
    var c = findCommentById(id);
    if (!c) return;
    var path = btn.dataset.pathname || commentStoragePath(c) || '/';
    var form = btn.closest('.hunkyard-live-edit-composer');
    var errEl = form.querySelector('.hunkyard-live-text-form-error');
    var body = form.querySelector('textarea').value.trim();
    if (!body) return;
    if (window.hunkyard.shared.hasPendingUpload(body)) {
      errEl.hidden = false;
      errEl.textContent = 'Wait for the image to finish uploading.';
      return;
    }
    submitEdit(c, path, body, btn, errEl);
  });

  // Keep edit draft in sync so refreshPanel doesn't drop typed text.
  // Also persist to localStorage via hunkyard-draft module.
  document.addEventListener('input', function (e) {
    var ta = e.target;
    if (!ta || !ta.classList || !ta.classList.contains('hunkyard-live-edit-textarea')) return;
    var card = ta.closest('.hunkyard-live-comment-row');
    var id = card && card.dataset.commentId;
    if (!id) return;
    var c = findCommentById(id);
    if (!c) return;
    c._editDraft = ta.value;
    draftMod.saveDraft('live-edit-' + id, { body: ta.value, savedAt: Date.now() });
  });

  document.addEventListener('keydown', function (e) {
    var ta = e.target;
    if (!ta || !ta.classList || !ta.classList.contains('hunkyard-live-edit-textarea')) return;
    if (e.isComposing) return;
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      e.stopPropagation();
      ta.closest('.hunkyard-live-edit-composer').querySelector('.hunkyard-live-edit-save').click();
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      var card2 = ta.closest('.hunkyard-live-comment-row');
      var id = card2 && card2.dataset.commentId;
      var c = id ? findCommentById(id) : null;
      if (!c) return;
      var dirty = ta.value.trim() !== (c.body || '').trim();
      if (dirty) {
        var ok = window.confirm('Discard edit?');
        if (!ok) return;
      }
      closeEditComposer(c);
    }
  });

  // ============================================================
  // Settings overlay: live mode mounts the same Settings overlay as
  // code review by delegating Settings/Updates/Shortcuts/About tabs to
  // hunkyard-settings-panes.js.
  // Mode-specific behaviour (no width pill; live-scoped hide-resolved)
  // is supplied via the hooks/show options.
  // ============================================================
  registerInstaller(function installSettingsOverlay() {
    var toggle = document.getElementById('settingsToggle');
    var overlay = document.getElementById('settingsOverlay');
    if (!toggle || !overlay) return;

    // Live mode persists hide-resolved under its own key so it doesn't
    // collide with code-review's preference (each mode toggles its own).
    function getHideResolved() {
      return !!(shared.getSetting && shared.getSetting('live_hideResolved', false));
    }
    function setHideResolved(v) {
      if (shared.setSetting) shared.setSetting('live_hideResolved', !!v);
      document.body.classList.toggle('hide-resolved', !!v);
    }
    function applyTheme(t) {
      if (shared.setSetting) shared.setSetting('theme', t);
      if (shared.applyThemeFromCookie) shared.applyThemeFromCookie();
    }

    function renderAllPanes() {
      var panes = window.hunkyard && window.hunkyard.settingsPanes;
      if (!panes) return;
      var cfg = (state && state.config) || {};
      var sess = (state && state.session) || {};
      var sessionDescriptor = {
        mode: 'live',
        vcs_name: 'live',
        review_round: sess.review_round || state.currentRound || 1,
        upstream_url: sess.upstream_url || state.upstreamURL,
      };
      if (panes.renderSettingsTab) {
        panes.renderSettingsTab(overlay.querySelector('#settingsPane'), {
          mode: 'live',
          cfg: cfg,
          hooks: {
            applyTheme: applyTheme,
            // Light/dark theme choice (UI palette); live mode has no code view.
            themePalettes: window.hunkyard.palettes,
            paletteDefaults: window.hunkyard.themePalette && window.hunkyard.palettes
              ? window.hunkyard.themePalette.pair({ lightPalette: shared.getSetting('lightPalette'), darkPalette: shared.getSetting('darkPalette') }, window.hunkyard.palettes)
              : undefined,
            onRendererSettingChange: function (key, value) {
              if (shared.setSetting) shared.setSetting(key, value);
              if (shared.applyThemeFromCookie) shared.applyThemeFromCookie();
            },
            getHideResolved: getHideResolved,
            setHideResolved: setHideResolved,
            onHideResolvedChange: function () {
              // No file-list re-render in live mode; the body class
              // (toggled by setHideResolved) drives CSS visibility on pin
              // rows + comment cards.
            },
          },
        });
      }
      if (panes.renderUpdatesPane) {
        panes.renderUpdatesPane(overlay.querySelector('#updatesPane'), cfg);
      }
      if (panes.renderShortcutsPane) {
        panes.renderShortcutsPane(overlay.querySelector('#shortcutsPane'), {
          mode: 'live',
          onChange: updateModeHint,
        });
      }
      if (panes.renderAboutPane) {
        panes.renderAboutPane(overlay.querySelector('#aboutPane'), cfg, sessionDescriptor);
      }
    }

    // Apply persisted hide-resolved on boot so the body class is in sync
    // before the overlay is opened the first time.
    document.body.classList.toggle('hide-resolved', getHideResolved());

    // The overlay shell (open/close/Esc/?/focus-trap/sliding-underline/tab
    // click + arrow-key nav) is shared with code-review via
    // hunkyard-settings-overlay.js. Pane content rendering happens in onOpen and
    // is re-rendered after /api/config + /api/session resolve.
    var overlayApi = window.hunkyard && window.hunkyard.settingsOverlay;
    if (!overlayApi || !overlayApi.install) return;
    var closeBtn = overlay.querySelector && overlay.querySelector('#settingsClose');
    state.settingsOverlay = overlayApi.install({
      overlay: overlay,
      toggle: toggle,
      closeBtn: closeBtn,
      initialTab: 'settings',
      onOpen: function () {
        // Ensure all tabs are visible (some flows hide tabs; reset on open).
        var tabs = overlay.querySelectorAll('.settings-tab[role="tab"]');
        for (var i = 0; i < tabs.length; i++) tabs[i].style.display = '';
        renderAllPanes();
        var pending = 2;
        function done() { pending--; if (pending === 0) renderAllPanes(); }
        try {
          fetch('/api/config').then(function (r) { return r.ok ? r.json() : {}; }).then(function (c) {
            state.config = c || {};
          }).catch(function () {}).finally(done);
          fetch('/api/session').then(function (r) { return r.ok ? r.json() : {}; }).then(function (s) {
            state.session = s || {};
          }).catch(function () {}).finally(done);
        } catch (_) {
          // best-effort
        }
      },
    });
  });

  // ============================================================
  // Theme — re-apply on focus (catches changes made in another tab).
  // ============================================================
  window.addEventListener('focus', function () {
    if (window.hunkyard && window.hunkyard.shared) window.hunkyard.shared.applyThemeFromCookie();
  });

  // ============================================================
  // Deep-link #pin=<id> parsing — activation lives below.
  // ============================================================
  var deepLink = window.hunkyard.live.deeplink;
  var initialPinLink = deepLink.parseDeepLink(window.location.hash);
  state.pendingPinId = initialPinLink && initialPinLink.pinId;
  state.pendingPinTargetId = initialPinLink && initialPinLink.targetId;
  state.pendingPinCaptureId = initialPinLink && initialPinLink.captureId;
  state.pendingFlashOnLoad = false;
  state.pendingCardHighlightClear = false;
  state.resolutionCache = state.resolutionCache || {};
  state.currentRound = state.currentRound || 1;
  state.openPin = state.openPin || null;
  state.pendingByPath = state.pendingByPath || {};
  state.pendingResolutionPaths = state.pendingResolutionPaths || null;
  state.liveFilter = state.liveFilter || 'all';
  state.liveExpandAll = !!state.liveExpandAll;
  state.userActedThisRound = !!state.userActedThisRound;

  // ============================================================
  // Iframe load-error banner
  // ============================================================
  function showIframeError() {
    if (!els.frame) return;
    var existing = document.querySelector('.hunkyard-live-iframe-error');
    if (existing) return;
    var box = document.createElement('div');
    box.className = 'hunkyard-live-iframe-error';
    box.innerHTML =
      '<p>Upstream unreachable.</p>' +
      '<button type="button" class="btn btn-sm btn-primary">Retry</button>';
    box.querySelector('button').addEventListener('click', function () {
      box.remove();
      loadIframe(proxyURL(state.currentRoute, state.currentRouteVariant));
    });
    els.frame.appendChild(box);
  }
  registerInstaller(function installIframeError() {
    if (els.iframe) els.iframe.addEventListener('error', showIframeError);
  });

  // Cross-origin redirect notice + Esc dismissal — installed by the
  // dedicated module so the message-listener and the keydown handler stay
  // co-located. Runs as an installer to ensure els.iframe / els.frame are
  // populated before the listener captures the iframe contentWindow.
  registerInstaller(function installRedirectNotice() {
    var mod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.redirectNotice;
    if (mod && mod.install) mod.install({ els: els, shared: shared });
  });

  // ============================================================
  // Agent ↔ chrome wiring: dispatcher, queue, origin guard, composer,
  // ancestor menu, focus state, save flow.
  // ============================================================
  var _sender = null;
  function postToAgent(m) {
    if (_sender) _sender.send(m);
  }
  state.postToAgent = postToAgent;

  // Delegates to the unified hunkyard.shared.showToast helper (hunkyard-shared.js).
  // Previously called .remove() directly on the element — violated
  // frontend-js.md "Never call .remove() on elements with CSS exit
  // animations". The shared helper uses transitionend cleanup.
  function showToast(message) {
    if (window.hunkyard && window.hunkyard.shared && window.hunkyard.shared.showToast) {
      // Prior behaviour used a 4s timeout; preserved here for live-mode.
      window.hunkyard.shared.showToast(message, { timeout: 4000 });
    }
  }
  state.showToast = showToast;

  // ---- composer ----
  function ensureComposerHost() {
    if (targetEdit) return targetEdit.host;
    var h = document.querySelector('.hunkyard-live-composer-host');
    if (h) return h;
    h = document.createElement('div');
    h.className = 'hunkyard-live-composer-host';
    var panel = document.querySelector('.comments-panel') || document.body;
    panel.appendChild(h);
    return h;
  }

  // ===== Draft persistence (delegates to window.hunkyard.draft) =====
  var draftMod = window.hunkyard.draft;
  var activeComposerKey = null;
  var composerLabels = null;
  var composerAnchor = null;
  var draftTargets = [];
  var draftRelatedThreadIDs = [];
  var draftStepRecordings = [];
  var targetEdit = null;
  var pickingDraftTarget = false;
  var draftPickerHidPanel = false;
  var targetToReplace = null;
  var MAX_PIN_TARGETS = 8;
  var MAX_RELATED_THREADS = 8;

  function sameTarget(a, b) {
    return a.pathname === b.pathname && (a.route_variant || '') === (b.route_variant || '') &&
      a.css_selector === b.css_selector && a.tag_chain.join('>') === b.tag_chain.join('>');
  }

  // One line of a comment, short enough for a menu entry.
  function commentExcerpt(body) {
    var letters = Array.from((body || '').replace(/\s+/g, ' ').trim());
    return letters.length > 64 ? letters.slice(0, 64).join('') + '…' : letters.join('');
  }

  function refreshComposerThreadChoice() {
    if (!composerAnchor || targetEdit) return;
    var host = document.querySelector('.hunkyard-live-composer-host');
    var choice = host.querySelector('.hunkyard-live-composer-thread');
    var select = choice.querySelector('select');
    var summary = choice.querySelector('.hunkyard-live-composer-thread-summary');
    var replyBtn = host.querySelector('.hunkyard-live-composer-reply');
    var saveBtn = host.querySelector('.hunkyard-live-composer-save');
    var threads = draftTargets.length || draftRelatedThreadIDs.length || draftStepRecordings.length || composerAnchor.area ? [] :
      window.hunkyard.live.composer.matchingOpenThreads(state.comments || [], composerAnchor);
    var options = threads.map(function (thread) {
      var preview = commentExcerpt(thread.body);
      var label = '#' + thread.pin_number;
      if (preview) label += ' · ' + preview;
      return [thread.id, label];
    });
    var previousThreadId = replyBtn.dataset.threadId;
    var changedDestination = previousThreadId && options.length === 1 && options[0][0] !== previousThreadId;
    var needsThreadSelection = options.length > 1 || changedDestination || choice.dataset.requiresSelection === 'true';
    choice.dataset.requiresSelection = String(needsThreadSelection);
    var optionsKey = JSON.stringify(options);
    if (choice.dataset.options !== optionsKey) {
      choice.dataset.options = optionsKey;
      var selected = select.value;
      select.replaceChildren(new Option('Choose a thread', ''));
      options.forEach(function (option) { select.add(new Option(option[1], option[0])); });
      select.value = options.some(function (option) { return option[0] === selected; }) ? selected : '';
      summary.textContent = options.length === 1 ? 'Open thread ' + options[0][1] : '';
    }
    var saving = !!(composerInFlight && composerInFlight.busy());
    choice.hidden = replyBtn.hidden = options.length === 0;
    select.hidden = !needsThreadSelection;
    select.disabled = saving;
    summary.hidden = needsThreadSelection;
    replyBtn.dataset.threadId = options.length === 1 && !needsThreadSelection ? options[0][0] : select.value;
    replyBtn.disabled = saving || !replyBtn.dataset.threadId;
    host.querySelector('.hunkyard-live-link-thread').disabled = saving || draftRelatedThreadIDs.length >= MAX_RELATED_THREADS ||
      !(state.comments || []).some(function (thread) {
        return thread.dom_anchor && !draftRelatedThreadIDs.includes(thread.id);
      });
    saveBtn.textContent = options.length ? 'Start new thread' : 'Comment';
    saveBtn.disabled = saving || !host.querySelector('.hunkyard-live-composer-body').value.trim();
    var labels = composerLabels.getValue();
    var labelled = !!(labels.label || labels.blocking);
    if (labelled) replyBtn.disabled = true;
    host.querySelector('.hunkyard-live-composer-label-note').hidden = !labelled || replyBtn.hidden;
  }
  registerPanelRefresh(refreshComposerThreadChoice);

  function saveComposerDraft(immediate) {
    var body = ensureComposerHost().querySelector('.hunkyard-live-composer-body');
    if (!body || !activeComposerKey) return;
    var routeConsent = ensureComposerHost().querySelector('.hunkyard-live-composer-route input').checked;
    var data = { body: body.value, labels: composerLabels.getValue(), savedAt: Date.now(), routeConsent: routeConsent, relatedThreadIDs: draftRelatedThreadIDs, targets: draftTargets.map(function (target) {
      var anchor = Object.assign({}, target.dom_anchor);
      if (!routeConsent) delete anchor.route_variant;
      return anchor;
    }) };
    if (immediate) draftMod.saveDraftImmediate(activeComposerKey, data);
    else draftMod.saveDraft(activeComposerKey, data);
  }

  function refreshDraftRecordings() {
    var row = document.querySelector('.hunkyard-live-draft-steps');
    if (!row) return;
    var saving = !!(composerInFlight && composerInFlight.busy());
    var list = row.querySelector('[data-step-recordings]');
    list.replaceChildren();
    draftStepRecordings.forEach(function (steps, index) {
      var item = document.createElement('div');
      item.className = 'hunkyard-live-draft-recording';
      var details = window.hunkyard.live.composer.renderStepRecording(steps, index + 1);
      var remove = document.createElement('button');
      remove.type = 'button';
      remove.className = 'btn btn-sm';
      remove.textContent = 'Remove';
      remove.setAttribute('aria-label', 'Remove recording ' + (index + 1));
      remove.disabled = saving;
      remove.addEventListener('click', function () {
        draftStepRecordings.splice(index, 1);
        refreshDraftRecordings();
        refreshComposerThreadChoice();
        ensureComposerHost().querySelector('.hunkyard-live-composer-body').focus();
      });
      item.append(details, remove);
      list.appendChild(item);
    });
    var record = row.querySelector('[data-record-more]');
    var full = draftStepRecordings.length >= MAX_STEP_RECORDINGS;
    var recordLabel = full ? 'Recording limit reached' : draftStepRecordings.length ? 'Record more' : 'Record steps';
    record.innerHTML = window.hunkyard.icons.ICON_RECORD + recordLabel;
    record.disabled = saving || !state.agentReady || full;
    row.hidden = !!composerAnchor && !draftStepRecordings.length;
    updateStepRecordingControl();
  }

  function removableChip(label) {
    var chip = document.createElement('button');
    chip.type = 'button';
    chip.className = 'hunkyard-live-composer-chip hunkyard-live-target-chip';
    var text = document.createElement('span');
    text.textContent = label;
    chip.appendChild(text);
    chip.insertAdjacentHTML('beforeend', window.hunkyard.icons.ICON_CLOSE);
    return chip;
  }

  function refreshDraftThreadLinks() {
    var host = ensureComposerHost();
    var links = host.querySelector('.hunkyard-live-draft-links');
    if (!links) return;
    var trigger = host.querySelector('.hunkyard-live-link-thread');
    var picker = links.querySelector('select');
    var chips = links.querySelector('.hunkyard-live-draft-targets');
    var saving = !!(composerInFlight && composerInFlight.busy());
    if (trigger.disabled) picker.hidden = true;
    picker.disabled = saving;
    trigger.setAttribute('aria-expanded', String(!picker.hidden));
    if (!picker.hidden) {
      picker.replaceChildren(new Option('Choose a thread', ''));
      (state.comments || []).forEach(function (thread) {
        if (!thread.dom_anchor || draftRelatedThreadIDs.includes(thread.id)) return;
        picker.add(new Option('#' + thread.pin_number + ' · ' + thread.dom_anchor.pathname + ' · ' + commentExcerpt(thread.body), thread.id));
      });
    }
    chips.replaceChildren();
    draftRelatedThreadIDs.forEach(function (id) {
      var thread = lookupPin(id);
      var label = thread ? 'Thread #' + thread.pin_number : 'Unavailable thread';
      var remove = removableChip(label);
      remove.setAttribute('aria-label', 'Remove link to ' + label.toLowerCase());
      remove.disabled = saving;
      remove.addEventListener('click', function () {
        draftRelatedThreadIDs = draftRelatedThreadIDs.filter(function (relatedID) { return relatedID !== id; });
        saveComposerDraft(true);
        refreshComposerThreadChoice();
        refreshDraftThreadLinks();
        (trigger.disabled ? host.querySelector('.hunkyard-live-composer-body') : trigger).focus();
      });
      chips.appendChild(remove);
    });
    chips.hidden = draftRelatedThreadIDs.length === 0;
    links.hidden = chips.hidden && picker.hidden;
  }

  function refreshDraftTargets() {
    var host = ensureComposerHost();
    var list = host.querySelector('.hunkyard-live-draft-targets');
    if (!list) return;
    var button = host.querySelector('.hunkyard-live-add-target');
    var hint = host.querySelector('.hunkyard-live-target-hint');
    var routeConsent = host.querySelector('.hunkyard-live-composer-route');
    var anchors = [composerAnchor].concat(draftTargets.map(function (target) { return target.dom_anchor; }));
    routeConsent.hidden = targetEdit
      ? !draftTargets.some(function (target) { return (!target.id || target.replaced) && !!target.dom_anchor.route_variant; })
      : !anchors.some(function (anchor) { return !!anchor.route_variant; });
    var full = draftTargets.length >= MAX_PIN_TARGETS - 1;
    var saving = !!(composerInFlight && composerInFlight.busy());
    button.textContent = pickingDraftTarget ? 'Cancel picking' : 'Add target';
    button.disabled = (!pickingDraftTarget && full) || saving || !state.agentReady;
    hint.textContent = pickingDraftTarget
      ? (targetToReplace ? 'Select a replacement element on this page.' : 'Select an element on this page. Use Browse to switch pages.')
      : full ? 'Eight targets attached.' : '';
    list.hidden = draftTargets.length === 0;
    list.replaceChildren();
    draftTargets.forEach(function (target) {
      var label = window.hunkyard.live.composer.chipLabel(target.dom_anchor);
      if (target.dom_anchor.pathname !== composerAnchor.pathname) label += ' · ' + target.dom_anchor.pathname;
      var chip = removableChip(label);
      chip.setAttribute('aria-label', 'Remove target ' + label);
      chip.title = label;
      chip.disabled = saving;
      chip.addEventListener('click', function () {
        pinShots.close(target.selectionId);
        if (targetToReplace === target) {
          stopDraftTargetPicking();
        }
        draftTargets = draftTargets.filter(function (item) { return item !== target; });
        saveComposerDraft(true);
        refreshDraftTargets();
        if (targetEdit) focusTargetEditorAction();
        else host.querySelector('.hunkyard-live-composer-body').focus();
      });
      if (!targetEdit || !target.id) {
        list.appendChild(chip);
        return;
      }
      var entry = document.createElement('span');
      entry.className = 'hunkyard-live-target-entry';
      var replace = document.createElement('button');
      replace.type = 'button';
      replace.className = 'hunkyard-live-composer-chip hunkyard-live-target-chip';
      replace.textContent = label;
      replace.title = 'Re-anchor ' + label;
      replace.setAttribute('aria-label', 'Re-anchor target ' + label);
      replace.disabled = saving || !state.agentReady;
      replace.addEventListener('click', function () { startDraftTargetPicking(target); });
      chip.className = 'icon-btn';
      chip.innerHTML = window.hunkyard.icons.ICON_CLOSE;
      chip.title = 'Remove ' + label;
      entry.append(replace, chip);
      list.appendChild(entry);
    });
    if (state.agentReady && !composerAnchor.area) postToAgent({ type: 'set-draft-targets', anchors: anchors, picking: pickingDraftTarget });
    if (targetEdit) host.querySelector('.hunkyard-live-composer-save').disabled = saving || !hasTargetEdits();
    refreshComposerThreadChoice();
  }

  function startDraftTargetPicking(replacement) {
    setMode('pin');
    targetToReplace = replacement || null;
    pickingDraftTarget = true;
    refreshDraftTargets();
    if (panelCtl && state.commentsPanelOpen && window.matchMedia('(max-width: 900px)').matches) {
      draftPickerHidPanel = true;
      panelCtl.applyCommentsPanelOpen(false);
      updateModeHint();
    }
    announce(replacement ? 'Select a replacement element on this page.' : 'Select an element on this page.');
    if (els.iframe) els.iframe.focus();
  }

  function bindDraftTargetPicker(host) {
    host.querySelector('.hunkyard-live-add-target').addEventListener('click', function () {
      if (pickingDraftTarget) {
        cancelDraftTargetPicking();
        return;
      }
      startDraftTargetPicking();
    });
  }

  function stopDraftTargetPicking() {
    pickingDraftTarget = false;
    targetToReplace = null;
    if (draftPickerHidPanel) {
      draftPickerHidPanel = false;
      panelCtl.applyCommentsPanelOpen(true);
      updateModeHint();
    }
  }

  function cancelDraftTargetPicking() {
    if (!pickingDraftTarget) return;
    stopDraftTargetPicking();
    refreshDraftTargets();
    var button = document.querySelector('.hunkyard-live-add-target');
    if (button && !button.disabled) button.focus();
  }

  function onCommentsPanelToggled(open) {
    updateLiveShortcutHints();
    if (!open || !window.matchMedia('(max-width: 900px)').matches) return;
    if (draftPickerHidPanel) cancelDraftTargetPicking();
    else if (targetEdit) focusTargetEditorAction();
    else {
      var draft = els.commentsPanel.querySelector('.hunkyard-live-composer-body') ||
        els.panelBody.querySelector('.hunkyard-live-text-form textarea');
      if (draft) draft.focus();
    }
  }

  function releaseDraftTargets() {
    draftTargets.forEach(function (target) {
      if (!composerSelectionId || composerSelectionId !== savingSelectionId) pinShots.close(target.selectionId);
    });
    draftTargets = [];
    stopDraftTargetPicking();
  }

  function composerDraftKey(domAnchor) {
    // Stable key per page path + selector so re-opening the same element restores text.
    var base = (domAnchor && domAnchor.pathname || '/') + '|' + (domAnchor && domAnchor.css_selector || '');
    if (domAnchor && domAnchor.route_variant) base += '|' + domAnchor.route_variant;
    if (domAnchor && domAnchor.area) base += '|' + JSON.stringify(domAnchor.area);
    // Simple hash to keep key short.
    var h = 0;
    for (var i = 0; i < base.length; i++) { h = ((h << 5) - h + base.charCodeAt(i)) | 0; }
    return 'live-new-' + (h >>> 0).toString(36);
  }

  function closeComposer(restoreFocus) {
    takeRecordedSteps();
    pinShots.close(composerSelectionId);
    var previousEdit = targetEdit;
    targetEdit = null;
    releaseDraftTargets();
    draftRelatedThreadIDs = [];
    draftStepRecordings = [];
    var selectionId = composerSelectionId;
    composerSelectionId = null;
    composerAnchor = null;
    if (activeComposerKey) { draftMod.clearDraft(activeComposerKey); activeComposerKey = null; }
    var h = document.querySelector('.hunkyard-live-composer-host');
    if (h) { h.innerHTML = ''; delete h.dataset.active; }
    updateStepRecordingControl();
    // Drop the sustained outline on the captured element.
    try {
      postToAgent(restoreFocus && selectionId
        ? { type: 'clear-highlight', restore_selection: selectionId }
        : { type: 'clear-highlight' });
    } catch (_) {}
    if (previousEdit) {
      previousEdit.host.before(previousEdit.host.querySelector('.comment-body'));
      previousEdit.host.remove();
      previousEdit.targetList.hidden = false;
      if (restoreFocus) refreshPanel();
    }
    if (restoreFocus && previousEdit) {
      var button = document.querySelector('.hunkyard-live-edit-targets-btn[data-pin-id="' + CSS.escape(previousEdit.pinId) + '"]');
      if (button) button.focus();
    } else if (restoreFocus && !selectionId && recordStepsButton && !recordStepsButton.hidden) {
      recordStepsButton.focus();
    }
    // Intentional: do not change state.mode here — keep Pin mode for rapid pinning.
  }

  function hasTargetEdits() {
    return !!targetEdit && (targetEdit.expectedIDs.length !== draftTargets.length ||
      draftTargets.some(function (target, i) { return target.replaced || target.id !== targetEdit.expectedIDs[i]; }));
  }

  function focusTargetEditorAction() {
    var editor = targetEdit.host;
    var action = editor.querySelector('.hunkyard-live-add-target:not(:disabled), .hunkyard-live-composer-save:not(:disabled)');
    (action || editor.querySelector('.hunkyard-live-composer-cancel')).focus();
  }

  function mountTargetEditor(card) {
    var host = targetEdit.host;
    var body = card.querySelector(':scope > .comment-body');
    var targetList = card.querySelector('[aria-label="Pin targets"]');
    var previousBody = host.querySelector('.comment-body');
    if (previousBody) previousBody.remove();
    targetEdit.targetList = targetList;
    targetList.hidden = true;
    body.before(host);
    host.querySelector('.hunkyard-live-composer-actions').before(body);
  }

  document.addEventListener('click', function (event) {
    var button = event.target.closest && event.target.closest('.hunkyard-live-edit-targets-btn');
    if (!button) return;
    var pin = lookupPin(button.dataset.pinId);
    if (!pin || !pin.dom_anchor) return;
    if (targetEdit || document.querySelector('.hunkyard-live-composer-host[data-active]') || stepRecording ||
        state.reanchorPending || (composerInFlight && composerInFlight.busy())) {
      showToast('Finish or cancel the active editor before editing a target list.');
      return;
    }
    var host = document.createElement('div');
    host.className = 'hunkyard-live-inline-target-editor';
    composerAnchor = pin.dom_anchor;
    draftTargets = (pin.additional_targets || []).map(function (target) {
      return { id: target.id, dom_anchor: target.dom_anchor };
    });
    targetEdit = {
      pinId: pin.id,
      path: commentStoragePath(pin),
      expectedIDs: draftTargets.map(function (target) { return target.id; }),
      expectedAnchors: draftTargets.map(function (target) { return target.dom_anchor; }),
      host: host,
    };
    host.innerHTML = window.hunkyard.live.composer.renderComposerHTML(composerAnchor, true);
    mountTargetEditor(button.closest('.comment-card'));
    updateStepRecordingControl();
    bindDraftTargetPicker(host);
    host.querySelector('.hunkyard-live-composer-cancel').addEventListener('click', function () { closeComposer(true); });
    host.querySelector('.hunkyard-live-composer-save').addEventListener('click', saveTargetEdits);
    host.querySelector('.hunkyard-live-composer').addEventListener('keydown', function (event) {
      if (!targetEdit || event.isComposing || event.key !== 'Escape' || event.defaultPrevented) return;
      event.preventDefault();
      if (!composerInFlight || !composerInFlight.busy()) closeComposer(true);
    });
    refreshDraftTargets();
    focusTargetEditorAction();
  });

  async function saveTargetEdits() {
    if (!hasTargetEdits() || (composerInFlight && composerInFlight.busy())) return;
    var edit = targetEdit;
    var host = ensureComposerHost();
    var error = host.querySelector('.hunkyard-live-composer-error');
    error.hidden = true;
    var saveVariant = host.querySelector('.hunkyard-live-composer-route input').checked;
    var targets = draftTargets.slice();
    if (composerInFlight) composerInFlight.set();
    var cancel = host.querySelector('.hunkyard-live-composer-cancel');
    cancel.disabled = true;
    stopDraftTargetPicking();
    refreshDraftTargets();
    try {
      var entries = await Promise.all(targets.map(async function (target) {
        if (target.id && !target.replaced) return { id: target.id };
        var anchor = Object.assign({}, target.dom_anchor);
        if (!saveVariant) delete anchor.route_variant;
        return Object.assign({ id: target.id, dom_anchor: anchor }, await pinScreenshotFields(target.selectionId));
      }));
      if (targetEdit !== edit) return;
      await shared.fetchJSON('/api/comment/' + encodeURIComponent(edit.pinId) + '/targets?path=' + encodeURIComponent(edit.path), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ expected_ids: edit.expectedIDs, expected_anchors: edit.expectedAnchors, targets: entries }),
      });
      state.userActedThisRound = true;
      if (targetEdit === edit) closeComposer(true);
      await refreshCommentsForRoute(edit.path);
      announce('Saved thread targets');
    } catch (err) {
      if (targetEdit === edit) {
        error.textContent = err.status === 409 ? 'Another edit changed this target list. Cancel and reopen Edit targets to refresh it.' :
          String(err && err.message || err);
        error.hidden = false;
      }
    } finally {
      if (composerInFlight) composerInFlight.clear();
      cancel.disabled = false;
      if (targetEdit === edit) refreshDraftTargets();
    }
  }

  async function saveComposer(replyToThread) {
    var host = document.querySelector('.hunkyard-live-composer-host');
    var domAnchor = composerAnchor;
    if (!host || !domAnchor) return;
    var replyBtn = host.querySelector('.hunkyard-live-composer-reply');
    var replyThread = replyToThread && lookupPin(replyBtn.dataset.threadId);
    if (replyToThread && (!replyThread || replyBtn.hidden || replyBtn.disabled)) return;
    var routeConsent = host.querySelector('.hunkyard-live-composer-route input');
    var saveRouteVariant = !!(routeConsent && routeConsent.checked);
    function anchorForSave(anchor) {
      if (saveRouteVariant) return anchor;
      var copy = Object.assign({}, anchor);
      delete copy.route_variant;
      return copy;
    }
    domAnchor = anchorForSave(domAnchor);
    var selectionId = composerSelectionId;
    var bodyEl = host.querySelector('.hunkyard-live-composer-body');
    var body = bodyEl ? bodyEl.value.trim() : '';
    var errEl = host.querySelector('.hunkyard-live-composer-error');
    if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
    if (!body) {
      if (errEl) { errEl.hidden = false; errEl.textContent = 'Body required'; }
      return;
    }
    if (window.hunkyard.shared.hasPendingUpload(body)) {
      if (errEl) { errEl.hidden = false; errEl.textContent = 'Wait for the image to finish uploading.'; }
      return;
    }
    var additionalAnchors = draftTargets.map(function (target) { return anchorForSave(target.dom_anchor); });
    var anchorsToSave = [domAnchor].concat(additionalAnchors);
    if (additionalAnchors.some(function (anchor, index) {
      return anchorsToSave.slice(0, index + 1).some(function (prior) { return sameTarget(anchor, prior); });
    })) {
      errEl.hidden = false;
      errEl.textContent = 'Remove the duplicate target or save its URL query and fragment to distinguish the views.';
      return;
    }
    if (composerInFlight && composerInFlight.busy()) return;
    if (composerInFlight) composerInFlight.set();
    savingSelectionId = selectionId;
    var targetsToSave = draftTargets.slice();
    var labels = composerLabels.getValue();
    var relatedThreadIDs = draftRelatedThreadIDs.slice();
    var recordings = draftStepRecordings.slice();
    if (pickingDraftTarget || targetsToSave.length) {
      stopDraftTargetPicking();
      refreshDraftTargets();
    }
    var parentBtn = host.querySelector('.hunkyard-live-composer-parent');
    if (parentBtn) parentBtn.disabled = true;
    refreshComposerThreadChoice();
    refreshDraftThreadLinks();
    refreshDraftRecordings();
    try {
      if (replyThread) {
        var replyPath = commentStoragePath(replyThread);
        await shared.fetchJSON('/api/comment/' + encodeURIComponent(replyThread.id) +
          '/replies?open_pin=1&path=' + encodeURIComponent(replyPath), {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ body: body, author: (state.config && state.config.author) || '' }),
        });
        state.userActedThisRound = true;
        announce('Replied to thread #' + replyThread.pin_number);
        if (composerSelectionId === selectionId) closeComposer();
        refreshCommentsForRoute(replyPath);
        return;
      }
      var url = '/api/file/comments?path=' + encodeURIComponent(domAnchor.pathname);
      var shots = await Promise.all([pinScreenshotFields(selectionId)].concat(targetsToSave.map(function (target) {
        return pinScreenshotFields(target.selectionId);
      })));
      var pin = Object.assign({ start_line: 0, end_line: 0, start_new_thread: true, body: body, dom_anchor: domAnchor, author: (state.config && state.config.author) || '' }, labels, shots[0]);
      if (relatedThreadIDs.length) pin.related_thread_ids = relatedThreadIDs;
      if (recordings.length === 1) pin.recorded_steps = recordings[0];
      if (recordings.length > 1) pin.step_recordings = recordings;
      if (targetsToSave.length) {
        pin.additional_targets = additionalAnchors.map(function (anchor, index) {
          return Object.assign({ dom_anchor: anchor }, shots[index + 1]);
        });
      }
      var res = await shared.fetchJSON(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(pin),
      });
      optimisticInsertComment(domAnchor.pathname, res);
      // Another element may have been picked while this saved; leave its composer.
      if (composerSelectionId === selectionId) closeComposer();
      else pinShots.close(selectionId);
      refreshCommentsForRoute(domAnchor.pathname);
    } catch (err) {
      if (errEl) {
        errEl.hidden = false;
        errEl.textContent = replyThread && err.status === 404
          ? 'That thread is no longer open. Your draft is still here.'
          : String(err && err.message || err);
      }
      if (replyThread && err.status === 404) refreshCommentsForRoute(commentStoragePath(replyThread));
    } finally {
      if (parentBtn) parentBtn.disabled = false;
      if (composerInFlight) composerInFlight.clear();
      if (savingSelectionId === selectionId) savingSelectionId = null;
      if (composerSelectionId === selectionId) {
        refreshDraftTargets();
        refreshComposerThreadChoice();
        refreshDraftThreadLinks();
        refreshDraftRecordings();
      }
      if (composerSelectionId !== selectionId) {
        targetsToSave.forEach(function (target) { pinShots.close(target.selectionId); });
      }
    }
  }

  function optimisticInsertComment(pathname, comment) {
    if (!comment || !comment.id) return;
    var c = Object.assign({}, comment, { path: pathname });
    // Stamp the round the pin was created in. Drift PUTs were removed,
    // but the stamp is still consulted by round-resolve bookkeeping so
    // freshly created pins aren't double-counted on route-change scans.
    c._createdInRound = state.currentRound || 1;
    state.comments = state.comments || [];
    state.comments.unshift(c);
    state.userActedThisRound = true;
    refreshPanel();
  }

  async function refreshCommentsForRoute(pathname) {
    try {
      var list = await shared.fetchJSON('/api/file/comments?path=' + encodeURIComponent(pathname));
      var out = (list || []).map(function (c) {
        c.file_path = pathname;
        c.path = (c.dom_anchor && c.dom_anchor.pathname) || pathname;
        // Same _createdInRound stamping as loadAllComments — see comment
        // there. refreshCommentsForRoute fires immediately after a pin POST
        // (saveComposer) and would otherwise wipe the optimistic stamp.
        c._createdInRound = c.review_round || state.currentRound || 1;
        return c;
      });
      window.hunkyard.live.commentsLoader.carryOpenForms(state.comments, out);
      // Replace comments for that route only.
      state.comments = (state.comments || []).filter(function (c) {
        var p = (c.dom_anchor && c.dom_anchor.pathname) || c.path;
        return p !== pathname;
      }).concat(out);
      refreshPanel();
      pushPinsToAgent();
    } catch (_) { /* swallow */ }
  }

  async function handleReanchorSelection(pinId, domAnchor, selectionId) {
    if (!reanchorPutAPI) return;
    var pin = lookupPin(pinId);
    if (!pinMatchesRoute(pin, utils.normaliseRoute(domAnchor.pathname), domAnchor.route_variant)) {
      endReanchor('cancel');
      pinShots.close(selectionId);
      showToast('Open the pin’s saved page before choosing a new target.');
      return;
    }
    if (!pin.dom_anchor.route_variant) {
      delete domAnchor.route_variant;
    }
    var editKey = 'anchor:' + pinId;
    if (editInFlight && editInFlight.has(editKey)) {
      pinShots.close(selectionId);
      return;
    }
    if (editInFlight) editInFlight.add(editKey);
    var button = state.reanchorBtn;
    endReanchor('selected');
    try {
      var shotFields = await pinScreenshotFields(selectionId);
      pinShots.close(selectionId);
      var req = reanchorPutAPI.buildReanchorRequest(pinId, domAnchor, shotFields, commentStoragePath(pin));
      var res = await fetch(req.url, { method: req.method, headers: req.headers, body: req.body });
      if (!res.ok) throw new Error('Server returned ' + res.status);
      state.userActedThisRound = true;
      await loadAllComments();
      refreshPanel();
      pushPinsToAgent();
    } catch (err) {
      showToast('Could not move the pin. Select Re-anchor to retry.');
      if (button && button.isConnected) button.focus();
    } finally {
      if (editInFlight) editInFlight.delete(editKey);
    }
  }

  // The screenshot the frame captured for the pin being composed.
  var pinShots = window.hunkyard.live.pinShot.createShotStore();
  // The selection whose composer is open, and the one being saved.
  var composerSelectionId = null;
  var savingSelectionId = null;
  var PIN_SHOT_WAIT_MS = 3000;

  function handlePinScreenshot(msg) {
    pinShots.receive(msg);
    if (msg.ok || msg.selection_id !== composerSelectionId) return;
    var note = document.querySelector('.hunkyard-live-composer-host .hunkyard-live-composer-shot');
    if (note) note.hidden = false;
  }

  async function pinScreenshotFields(selectionId) {
    var pinShot = window.hunkyard.live.pinShot;
    var shot = await pinShots.waitFor(selectionId, PIN_SHOT_WAIT_MS);
    if (!shot || !shot.ok) return pinShot.pinShotPayload(shot, null);
    try {
      return pinShot.pinShotPayload(shot, await pinShot.uploadShot(shot, fetch));
    } catch (err) {
      try { console.warn('[live-mode] screenshot upload failed:', err && err.message); } catch (_) {}
      return { screenshot_status: 'failed', screenshot_reason: 'upload' };
    }
  }

  function handleSelection(domAnchor, pointer, reanchorFor, selectionId, canSelectParent, parentOf) {
    if (domAnchor.area) {
      if (state.mode !== 'area' || composerAnchor) return;
      setMode(previousAreaMode);
    }
    if (reanchorFor) {
      if (reanchorFor !== state.reanchorPending) return;
      pinShots.open(selectionId);
      handleReanchorSelection(reanchorFor, domAnchor, selectionId);
      return;
    }
    if (parentOf && parentOf !== composerSelectionId) return;
    var sizeMod = window.hunkyard.live.size;
    if (sizeMod && sizeMod.selectionTooLarge(domAnchor)) {
      showToast('selection too large to save');
      return;
    }
    if (!state.commentsPanelOpen && panelCtl && !pickingDraftTarget) {
      panelCtl.applyCommentsPanelOpen(true);
      if (shared && shared.setSetting) {
        try { shared.setSetting('live_commentsPanelOpen', true); } catch (_) {}
      }
    }
    var host = ensureComposerHost();
    if (pickingDraftTarget && !parentOf) {
      host.querySelector('.hunkyard-live-composer-parent').hidden = true;
      if (sameTarget(composerAnchor, domAnchor) || draftTargets.some(function (target) {
        return sameTarget(target.dom_anchor, domAnchor);
      })) {
        showToast('This element is already a target.');
        return;
      }
      pinShots.open(selectionId);
      var replacement = { dom_anchor: domAnchor, selectionId: selectionId };
      if (targetToReplace) {
        pinShots.close(targetToReplace.selectionId);
        replacement.id = targetToReplace.id;
        replacement.replaced = true;
        draftTargets[draftTargets.indexOf(targetToReplace)] = replacement;
        targetToReplace = null;
      } else {
        draftTargets.push(replacement);
      }
      stopDraftTargetPicking();
      saveComposerDraft(true);
      refreshDraftTargets();
      if (targetEdit) focusTargetEditorAction();
      else host.querySelector('.hunkyard-live-composer-body').focus();
      announce('Target added: ' + window.hunkyard.live.composer.chipLabel(domAnchor));
      return;
    }
    if (targetEdit) return;
    var pendingDraft = !composerAnchor && host.dataset.active;
    var draftBody = pendingDraft ? host.querySelector('.hunkyard-live-composer-body').value : '';
    var draftLabels = pendingDraft ? composerLabels.getValue() : null;
    if (composerAnchor && draftStepRecordings.length && !parentOf) {
      showToast('Use Add target or finish this comment first.');
      return;
    }
    var composer = window.hunkyard.live.composer;
    var targetLabel = composer.chipLabel(domAnchor);
    if (parentOf) {
      var leaf = domAnchor.tag_chain[domAnchor.tag_chain.length - 1];
      var tag = leaf ? '<' + leaf.toLowerCase() + '>' : '';
      if (tag && tag !== targetLabel) targetLabel = tag + ' ' + targetLabel;
      host.querySelector('.hunkyard-live-composer-target').textContent = targetLabel;
      host.querySelector('.hunkyard-live-composer-shot').hidden = true;
    } else {
      releaseDraftTargets();
      draftRelatedThreadIDs = [];
      if (!pendingDraft) draftStepRecordings = [];
      host.innerHTML = composer.renderComposerHTML(domAnchor);
    }
    host.dataset.active = '1';
    if (composerSelectionId && composerSelectionId !== savingSelectionId) pinShots.close(composerSelectionId);
    composerSelectionId = selectionId || null;
    composerAnchor = domAnchor;
    pinShots.open(selectionId);
    // Ask the agent to keep the captured element outlined while the
    // composer is open. Cleared by closeComposer (Save / Cancel / Esc).
    if (domAnchor && domAnchor.css_selector) {
      try { postToAgent({ type: 'keep-highlight', selector: domAnchor.css_selector, dom_anchor: domAnchor }); } catch (_) {}
    }
    var ta = host.querySelector('.hunkyard-live-composer-body');
    var parentBtn = host.querySelector('.hunkyard-live-composer-parent');
    parentBtn.hidden = !canSelectParent || !selectionId;
    announce('Selected ' + targetLabel);
    if (parentOf) {
      refreshComposerThreadChoice();
      if (ta) ta.focus();
      return;
    }
    bindNewComposer(host, domAnchor, draftBody, draftLabels);
    updateStepRecordingControl();
    ta.focus();
  }

  function bindNewComposer(host, domAnchor, draftBody, draftLabels) {
    var ta = host.querySelector('.hunkyard-live-composer-body');
    var draftKey = domAnchor ? composerDraftKey(domAnchor) : null;
    var existing = draftKey ? draftMod.loadDraft(draftKey) : null;
    var chose = draftLabels && (draftLabels.label || draftLabels.blocking);
    composerLabels = window.hunkyard.commentForm.buildLabelPicker(chose ? draftLabels : existing && existing.labels);
    composerLabels.el.addEventListener('click', function () {
      saveComposerDraft(true);
      refreshComposerThreadChoice();
    });
    ta.after(composerLabels.el);
    window.hunkyard.commentForm.attachTemplates(ta, host.querySelector('.hunkyard-live-composer-actions'));
    host.querySelector('[data-record-more]').addEventListener('click', startStepRecording);
    refreshDraftRecordings();
    host.querySelector('.hunkyard-live-composer-cancel').addEventListener('click', function () { closeComposer(true); });
    ta.addEventListener('keydown', function (e) {
      if (e.isComposing) return;
      if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && composerAnchor) {
        e.preventDefault();
        var reply = host.querySelector('.hunkyard-live-composer-reply');
        if (reply.hidden) saveComposer(false);
        else {
          var threadSelect = host.querySelector('.hunkyard-live-composer-thread select');
          var destination = threadSelect.hidden ? reply : threadSelect;
          (destination.disabled ? host.querySelector('.hunkyard-live-composer-save') : destination).focus();
        }
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        if ((ta.value.trim() || draftStepRecordings.length) && !window.confirm('Discard pin?')) return;
        closeComposer(true);
      }
    });
    if (!domAnchor) {
      host.querySelectorAll('[data-recording-target]').forEach(function (button) {
        button.addEventListener('click', function () {
          if (!state.agentReady) {
            showToast('Wait for the page to connect before choosing a target.');
            return;
          }
          setMode(button.dataset.recordingTarget);
          if (panelCtl && window.matchMedia('(max-width: 900px)').matches) {
            panelCtl.applyCommentsPanelOpen(false);
          }
          if (els.iframe) els.iframe.focus();
        });
      });
      return;
    }
    host.querySelector('.hunkyard-live-composer-parent').addEventListener('click', function () {
      if (composerSelectionId) postToAgent({ type: 'select-parent', selection_id: composerSelectionId });
    });
    bindDraftTargetPicker(host);
    if (shared.attachImageUploads) shared.attachImageUploads(ta);
    activeComposerKey = draftKey;
    var existingBody = (existing && existing.body) || '';
    ta.value = draftBody && existingBody && existingBody !== draftBody
      ? existingBody + '\n\n' + draftBody : draftBody || existingBody;
    if (existing && Array.isArray(existing.relatedThreadIDs)) {
      draftRelatedThreadIDs = existing.relatedThreadIDs.slice(0, MAX_RELATED_THREADS);
    }
    var linkThread = host.querySelector('.hunkyard-live-link-thread');
    var picker = host.querySelector('.hunkyard-live-draft-links select');
    linkThread.addEventListener('click', function () {
      picker.hidden = !picker.hidden;
      refreshDraftThreadLinks();
      if (!picker.hidden) picker.focus();
    });
    picker.addEventListener('change', function () {
      if (!picker.value || draftRelatedThreadIDs.includes(picker.value)) return;
      draftRelatedThreadIDs.push(picker.value);
      picker.hidden = true;
      saveComposerDraft(true);
      refreshComposerThreadChoice();
      refreshDraftThreadLinks();
      (linkThread.disabled ? ta : linkThread).focus();
    });
    refreshComposerThreadChoice();
    refreshDraftThreadLinks();
    var routeConsent = host.querySelector('.hunkyard-live-composer-route input');
    if (existing && Array.isArray(existing.targets)) {
      draftTargets = existing.targets.slice(0, MAX_PIN_TARGETS - 1).map(function (anchor) {
        return { dom_anchor: anchor };
      });
      routeConsent.checked = !!existing.routeConsent;
    }
    routeConsent.addEventListener('change', function () { saveComposerDraft(true); });
    if (draftTargets.length) refreshDraftTargets();
    ta.addEventListener('input', function () {
      saveComposerDraft(false);
      refreshComposerThreadChoice();
    });
    if (draftBody) saveComposerDraft(true);
    host.querySelector('.hunkyard-live-composer-save').addEventListener('click', function () { saveComposer(false); });
    host.querySelector('.hunkyard-live-composer-reply').addEventListener('click', function () { saveComposer(true); });
    host.querySelector('.hunkyard-live-composer-thread select').addEventListener('change', refreshComposerThreadChoice);
  }

  // ---- ancestor menu ----
  function closeAncestorMenu() {
    var h = document.querySelector('.hunkyard-live-ancestor-menu-host');
    if (h) h.remove();
  }
  function closeAncestorMenuOnce(ev) {
    if (ev.target.closest && ev.target.closest('.hunkyard-live-ancestor-menu-host')) return;
    closeAncestorMenu();
    postToAgent({ type: 'cancel-ancestor-selection' });
  }

  function handleAncestorMenu(options, pointer) {
    var previousFocus = document.activeElement;
    closeAncestorMenu();
    var iframe = els.iframe;
    if (!iframe) return;
    var r = iframe.getBoundingClientRect();
    var x = r.left + ((pointer && pointer.x) || 0);
    var y = r.top + ((pointer && pointer.y) || 0);
    var wrap = document.createElement('div');
    wrap.className = 'hunkyard-live-ancestor-menu-host';
    wrap.style.cssText = 'position:fixed;left:' + x + 'px;top:' + y + 'px;z-index:2147483600;visibility:hidden;';
    wrap.innerHTML = window.hunkyard.live.menu.renderAncestorMenuHTML(options);
    document.body.appendChild(wrap);
    var clamped = window.hunkyard.live.menu.clampMenuPosition({
      x: x, y: y,
      width: wrap.offsetWidth,
      height: wrap.offsetHeight,
      vw: window.innerWidth,
      vh: window.innerHeight,
      pad: 8,
    });
    wrap.style.left = clamped.x + 'px';
    wrap.style.top = clamped.y + 'px';
    wrap.style.visibility = 'visible';
    wrap.addEventListener('click', function (ev) {
      var btn = ev.target.closest && ev.target.closest('.hunkyard-live-ancestor-menu-item');
      if (!btn) return;
      var level = Number(btn.dataset.level);
      postToAgent({ type: 'commit-ancestor-selection', level: level });
      closeAncestorMenu();
    });

    // Keyboard nav controller + fade-in.
    var menuMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.menuController;
    if (menuMod && menuMod.createMenuController) {
      var inner = wrap.querySelector('.hunkyard-live-ancestor-menu') || wrap.firstElementChild;
      var items = wrap.querySelectorAll('.hunkyard-live-ancestor-menu-item');
      var ctl = menuMod.createMenuController({
        options: options,
        onCommit: function (o) {
          if (!o) return;
          postToAgent({ type: 'commit-ancestor-selection', level: o.level });
          state.menuController = null;
          closeAncestorMenu();
        },
        onCancel: function () {
          state.menuController = null;
          closeAncestorMenu();
          postToAgent({ type: 'cancel-ancestor-selection' });
          if (previousFocus) previousFocus.focus();
        },
        onHighlight: function (i) {
          items.forEach(function (el, j) {
            el.classList.toggle('hunkyard-live-ancestor-menu-item--active', i === j);
          });
          if (items[i] && typeof items[i].focus === 'function') {
            try { items[i].focus(); } catch (_) { /* noop */ }
          }
        },
      });
      state.menuController = ctl;
      wrap.addEventListener('keydown', function (ev) { ctl.keydown(ev); });
      if (items[0] && typeof items[0].focus === 'function') {
        try { items[0].focus(); } catch (_) { /* noop */ }
      }
      requestAnimationFrame(function () {
        if (inner && inner.classList) inner.classList.add('hunkyard-live-ancestor-menu--open');
      });
    }

    setTimeout(function () {
      document.addEventListener('click', closeAncestorMenuOnce, { once: true, capture: true });
    }, 0);
  }

  function handleAgentReady() {
    if (state.reanchorPending && state.reanchorPending !== state.pendingPinId) endReanchor('navigation');
    var parentBtn = document.querySelector('.hunkyard-live-composer-parent');
    if (parentBtn) parentBtn.hidden = true;
    state.agentReady = true;
    agentReadyForCurrentLoad = true;
    state.agentConnectionState = 'ready';
    if (connectionCtl) connectionCtl.setReady();
    if (_sender) _sender.markReady();
    if (stepRecording) syncStepRecording();
    updateStepRecordingControl();
    refreshDraftRecordings();
    // Now that the agent is listening, enable the Pin toggle.
    updateConnectionUI();
    // After a round transition the iframe reloads and the new agent starts
    // in navigate mode. If the user was in pin mode, re-sync so the agent
    // honours pin clicks without requiring a manual navigate→pin toggle.
    if (state.mode !== 'navigate') {
      postToAgent({ type: 'set-mode', value: state.mode });
      postToAgent({ type: 'set-marker-tabindex', value: -1 });
    }
    if (composerAnchor) {
      stopDraftTargetPicking();
      refreshDraftTargets();
    }
    pushPinsToAgent();
    focusPendingPinForCurrentRoute();

    // Register as the active ContentRenderer so chrome modules (comment
    // list click-to-scroll, deeplinks) can interact with the live iframe
    // through the unified renderer interface.
    if (window.hunkyard && window.hunkyard.renderer) {
      window.hunkyard.renderer.register({
        scrollToAnchor: function (anchor) {
          if (anchor.type !== 'dom') return Promise.resolve();
          // Use keep-highlight which causes the agent to find and scroll
          // the element into view. Resolve after a timeout since the agent
          // does not ack scroll completion.
          return new Promise(function (resolve) {
            try {
              postToAgent({ type: 'keep-highlight', selector: anchor.selector, scroll: true });
            } catch (_) { /* noop */ }
            setTimeout(resolve, 500);
          });
        },

        highlightAnchor: function (anchor) {
          if (anchor.type !== 'dom') return Promise.resolve();
          try {
            postToAgent({ type: 'keep-highlight', selector: anchor.selector });
          } catch (_) { /* noop */ }
          return Promise.resolve();
        },

        clearHighlight: function () {
          try {
            postToAgent({ type: 'clear-highlight' });
          } catch (_) { /* noop */ }
        },

        onAnnotationIntent: function () {
          // Live mode's pin flow IS the annotation intent. The pin
          // composer UX is already built and triggered by the agent's
          // selection message — no additional wiring needed here.
          return function () {};
        },

        getMode: function () {
          return 'live';
        },

        getAnchorType: function () {
          return 'dom';
        },
      });
    }
  }
  function handleAgentError(e) {
    // Screenshot capture is best-effort. Real-world pages frequently use CSS
    // features html2canvas can't parse (CSS Color Module Level 4 `color()`,
    // wide-gamut variants, etc.), and the capture path already degrades to an
    // empty thumbnail — pins still work without it. Surfacing a scary toast
    // for every such page makes the feature feel broken when it isn't.
    // The agent still emits the AGENT_ERROR for the E2E contract; we just
    // don't toast it.
    if (e && e.kind === 'capture-failed') {
      try { console.warn('[live-mode] screenshot capture skipped:', e.message); } catch (_) {}
      return;
    }
    // Bootstrap errors mean the agent itself could not start. Put the chrome
    // into the unavailable state so the user sees a clear explanation and a
    // troubleshooting guide link, instead of an endless "Loading…" pin button.
    var connMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.connection;
    if (e && e.kind && connMod && connMod.isBootstrapErrorKind(e.kind)) {
      state.agentConnectionState = 'unavailable';
      if (connectionCtl) connectionCtl.setUnavailable(e.kind);
      updateConnectionUI();
      return;
    }
    showToast(e.kind + ': ' + e.message);
  }
  function handleFocusState(b) {
    state.focusInInput = !!b;
  }

  function handleIframeShortcutKey(event) {
    if (event.key === 'Escape' && state.mode === 'area') {
      cancelArea();
      return;
    }
    if (event.key === 'Escape' && pickingDraftTarget) {
      cancelDraftTargetPicking();
      return;
    }
    if (event.key === 'Escape' && state.reanchorPending) {
      endReanchor('cancel');
      return;
    }
    var shortcuts = window.hunkyard && window.hunkyard.shortcuts;
    if (!shortcuts || state.focusInInput || document.querySelector('dialog[open]') ||
        (state.settingsOverlay && state.settingsOverlay.isOpen())) return;
    var action = shortcuts.actionForEvent(event, 'live');
    if (action === 'toggle_pin_mode') setMode(state.mode === 'pin' ? 'navigate' : 'pin');
    else invokeLiveShortcut(action);
  }

  function invokeLiveShortcut(action) {
    if (action === 'toggle_step_recording') {
      if (stepRecording) finishStepRecording(true);
      else if (!state.agentReady || targetEdit || draftStepRecordings.length >= MAX_STEP_RECORDINGS ||
          (composerInFlight && composerInFlight.busy())) return false;
      else startStepRecording();
      return true;
    }
    var selector = {
      toggle_area_mode: '#liveModeToggle [data-mode="area"]',
      toggle_comments: '#commentCount',
      toggle_live_markers: '.hunkyard-live-markers-toggle',
      search_live_threads: '[data-live-shortcut="search_live_threads"]',
      next_unread_live_thread: '[data-live-shortcut="next_unread_live_thread"]',
      previous_unread_live_thread: '[data-live-shortcut="previous_unread_live_thread"]',
    }[action];
    var control = selector && document.querySelector(selector);
    if (!control || control.disabled) return false;
    if (action === 'search_live_threads' || action === 'next_unread_live_thread' || action === 'previous_unread_live_thread') {
      if (!state.commentsPanelOpen) document.getElementById('commentCount').click();
      if (!control.getClientRects().length) return false;
    }
    if (action === 'search_live_threads') control.focus();
    else control.click();
    return true;
  }

  // ============================================================
  // Pins, resolution gate, re-anchor flow.
  // ============================================================
  var pinStateAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.pinState;
  var pinFilterAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.pinFilter;
  var threadScrollAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.threadScroll;
  var reanchorClickAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.reanchorClick;
  var reanchorPutAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.reanchorPut;
  var resolutionGateAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.resolutionGate;

  state.pinState = pinStateAPI && pinStateAPI.PinState ? new pinStateAPI.PinState() : null;
  state.reanchorPending = null;
  state.reanchorBtn = null;
  state.reanchorTimeoutId = null;

  function fireRequestResolution() {
    if (state.agentReady) postToAgent({ type: 'request-resolution' });
  }
  state.resolutionGate = resolutionGateAPI && resolutionGateAPI.ResolutionGate
    ? new resolutionGateAPI.ResolutionGate(fireRequestResolution)
    : null;

  function currentPathname() {
    return state.currentRoute || '/';
  }

  function pushPinsToAgent() {
    if (!state.agentReady || !pinFilterAPI) return;
    var chipLabel = window.hunkyard.live.composer.chipLabel;
    var all = (state.comments || []).filter(function (c) { return c && c.dom_anchor; }).flatMap(function (c) {
      var primary = { id: c.id, pin_number: c.pin_number || 0, dom_anchor: c.dom_anchor, resolved: !!c.resolved };
      if (!c.additional_targets || !c.additional_targets.length) return [primary];
      primary.target_label = chipLabel(c.dom_anchor);
      return [primary].concat(c.additional_targets.map(function (target) {
        return Object.assign({}, primary, {
          id: pinMarkerId(c.id, target.id),
          thread_id: c.id,
          target_id: target.id,
          target_label: chipLabel(target.dom_anchor),
          dom_anchor: target.dom_anchor,
        });
      }));
    });
    var pins = pinFilterAPI.filterPinsForPath(all, currentPathname(), state.currentRouteVariant);
    postToAgent({ type: 'set-pins', pins: pins, markers_hidden: !!state.markersHidden });
    if (state.pinState) state.pinState.setComments(state.comments || []);
  }

  function handlePinResolutionResult(msg) {
    var prev = lookupPin && lookupPin(msg && msg.pin_id);
    if (state.pinState) state.pinState.applyResolution(msg);
    // Every resolution reports; reportPinStatus skips what the server has.
    if (prev) reportPinStatus(prev, msg);
    if (prev) {
      var path2 = (prev.dom_anchor && prev.dom_anchor.pathname) || state.currentRoute || '/';
      var inActiveScan = typeof state.pendingByPath[path2] === 'number' &&
                         state.pendingByPath[path2] > 0;
      if (inActiveScan && !prev._roundResolved) {
        prev._roundResolved = true;
        state.pendingByPath[path2] = Math.max(0, state.pendingByPath[path2] - 1);
        if (state.pendingByPath[path2] === 0) {
          state.resolutionCache[path2] = 'fresh';
          delete state.pendingByPath[path2];
        }
      }
    }
  }

  // Records on the server what the page found for this pin on this round.
  async function reportPinStatus(pin, msg) {
    var roundResolve = window.hunkyard.live.roundResolve;
    var status = roundResolve.pinStatusToReport(pin, msg, state.currentRound);
    // One report per pin at a time; a page that re-resolves on every DOM
    // change reports again once the server has answered.
    if (!status || pin._statusInFlight) return;
    pin._statusInFlight = true;
    var path = (pin.dom_anchor && pin.dom_anchor.pathname) || '/';
    try {
      var res = await fetch('/api/comment/' + encodeURIComponent(pin.id) + '?path=' + encodeURIComponent(path), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ pin_status: status }),
      });
      if (!res.ok) throw new Error(res.status + ' ' + (await res.text()));
      var saved = await res.json();
      // The panel may have reloaded its comments meanwhile; update every copy.
      [pin].concat((state.comments || []).filter(function (c) { return c && c.id === pin.id; })).forEach(function (c) {
        c.pin_status = saved.pin_status;
        c.pin_checked_round = saved.pin_checked_round;
      });
      refreshPanel();
    } catch (err) {
      try { console.warn('[live-mode] pin status not saved:', err && err.message); } catch (_) {}
    } finally {
      pin._statusInFlight = false;
    }
  }

  function handleViewportApplied(_msg) {
    if (state.resolutionGate) state.resolutionGate.onViewportApplied();
    state.viewportInFlight = false;
    if (state.pendingResolutionPaths && state.pendingResolutionPaths.size) {
      var paths = Array.from(state.pendingResolutionPaths);
      state.pendingResolutionPaths.clear();
      paths.forEach(function (p) { scheduleResolutionForPath(p); });
    }
  }

  function pinPath(pin) {
    var anchor = pin && (pin.dom_anchor || pin.domAnchor);
    return utils.normaliseRoute((anchor && anchor.pathname) || (pin && pin.path) || '/');
  }

  function pinMatchesRoute(pin, pathname, routeVariant) {
    var anchor = pin && (pin.dom_anchor || pin.domAnchor);
    return !!anchor && pinPath(pin) === pathname &&
      (!anchor.route_variant || anchor.route_variant === routeVariant);
  }

  function focusPendingPinForCurrentRoute() {
    if (!state.agentReady || !state.pendingFlashOnLoad || !state.pendingPinId) return;
    var pin = lookupPin(state.pendingPinId);
    // Comments may still be loading during initial deep-link boot. Leave the
    // pending id intact so installDeepLinkActivation can retry it.
    var targetId = state.pendingPinTargetId;
    var anchor = deepLink.anchorForTarget(pin, targetId);
    if (!anchor || anchor.pathname !== state.currentRoutePathname ||
        (anchor.route_variant && anchor.route_variant !== state.currentRouteVariant)) return;
    performFlashAndScroll(pin, targetId);
  }

  function handleRouteChange(msg) {
    var prevPath = state.currentRoutePathname;
    var prevVariant = state.currentRouteVariant;
    if (stepRecording && prevPath && prevPath !== msg.pathname) {
      handleRecordedStep({ recording_id: stepRecording.id, action: 'Navigate', target: 'page' });
    }
    state.currentRoutePathname = msg.pathname;
    state.currentRouteVariant = (msg.search || '') + (msg.hash || '');
    recordRoute(msg.pathname);
    if (state.reanchorPending && state.reanchorPending !== state.pendingPinId &&
        !pinMatchesRoute(lookupPin(state.reanchorPending), state.currentRoute, state.currentRouteVariant)) {
      endReanchor('navigation');
    }
    if (!state.pendingFlashOnLoad && deepLink.shouldClearOnRouteChange(state, msg.pathname, state.currentRouteVariant)) {
      try { history.replaceState(null, '', window.location.pathname + window.location.search); } catch (_) { /* noop */ }
      state.openPin = null;
      state.openPinTargetId = null;
    }
    pushPinsToAgent();
    if (prevVariant !== state.currentRouteVariant || state.resolutionCache[state.currentRoute] !== 'fresh') {
      scheduleResolutionForPath(state.currentRoute);
    }
    if ((prevPath !== msg.pathname || prevVariant !== state.currentRouteVariant) && composerAnchor) {
      stopDraftTargetPicking();
      refreshDraftTargets();
      var parentBtn = document.querySelector('.hunkyard-live-composer-parent');
      if (parentBtn) parentBtn.hidden = true;
    }
    focusPendingPinForCurrentRoute();
  }

  function pinMarkerId(pinId, targetId) {
    return targetId ? pinId + ':' + targetId : pinId;
  }

  registerInstaller(function installComponentSource() {
    var dialog = document.createElement('dialog');
    dialog.className = 'hunkyard-live-tool-dialog hunkyard-live-source-dialog';
    dialog.setAttribute('aria-labelledby', 'liveSourceHeading');
    dialog.innerHTML = '<header><h2 id="liveSourceHeading">Component source</h2>' +
      window.hunkyard.icons.CLOSE_BUTTON + '</header>' +
      '<p role="status"></p><ol aria-label="Source lines" tabindex="0" hidden></ol>';
    document.body.appendChild(dialog);
    var status = dialog.querySelector('[role="status"]');
    var lines = dialog.querySelector('ol');
    var request;
    dialog.querySelector('header button').addEventListener('click', function () { dialog.close(); });
    var opener;
    dialog.addEventListener('close', function () {
      request.abort();
      // The card may have been redrawn while the dialog was open.
      var button = opener.isConnected ? opener : Array.from(document.querySelectorAll('.hunkyard-live-view-source')).find(function (other) {
        return other.dataset.pinId === opener.dataset.pinId && other.dataset.targetId === opener.dataset.targetId;
      });
      if (button) button.focus();
    });
    document.addEventListener('click', async function (event) {
      var button = event.target.closest && event.target.closest('.hunkyard-live-view-source');
      if (!button || dialog.open) return;
      opener = button;
      var query = new URLSearchParams({ path: button.dataset.pathname, target: button.dataset.targetId });
      var controller = new AbortController();
      request = controller;
      lines.hidden = true;
      lines.replaceChildren();
      status.textContent = 'Loading source…';
      dialog.showModal();
      try {
        var path = '/api/comment/' + encodeURIComponent(button.dataset.pinId) + '/source?' + query;
        var excerpt = await shared.fetchJSON(path, { signal: controller.signal });
        if (controller.signal.aborted) return;
        status.textContent = excerpt.path + ':' + excerpt.line;
        lines.start = excerpt.start_line;
        excerpt.lines.forEach(function (text, index) {
          var row = document.createElement('li');
          if (excerpt.start_line + index === excerpt.line) row.setAttribute('aria-current', 'location');
          var code = document.createElement('code');
          code.textContent = text;
          row.appendChild(code);
          lines.appendChild(row);
        });
        lines.hidden = false;
        var current = lines.querySelector('[aria-current]');
        if (current) lines.scrollTop = current.offsetTop - lines.clientHeight / 2;
      } catch (_) {
        if (!controller.signal.aborted) status.textContent = 'Source is unavailable.';
      }
    });
  });

  document.addEventListener('click', async function (event) {
    var button = event.target.closest && event.target.closest('.hunkyard-live-copy-thread');
    if (!button) return;
    var url = new URL(deepLink.serializePinFragment(button.dataset.pinId), window.location.href).href;
    try {
      await navigator.clipboard.writeText(url);
      showToast('Thread link copied.');
    } catch (_) {
      window.prompt('Copy thread link', url);
    }
  });

  document.addEventListener('click', function (event) {
    var button = event.target.closest && event.target.closest('.hunkyard-live-compare-btn');
    if (!button) return;
    var pin = lookupPin(button.dataset.pinId);
    if (pin && pin.dom_anchor.area) openPinAndFocus(pin);
    else if (pin) openPinComparison(pin, button);
  });

  function openPinComparison(pin, button, captureId) {
    var path = commentStoragePath(pin);
    window.hunkyard.live.comparison.open(pin, button, {
      urlForRoute: proxyURL,
      origin: state.proxyOrigin,
      round: state.currentRound,
      path: path,
      onSaved: function (retained) {
        var thread = lookupPin(pin.id);
        if (thread && !(thread.pin_captures || []).some(function (entry) { return entry.id === retained.id; })) {
          thread.pin_captures = (thread.pin_captures || []).concat(retained);
        }
        refreshPanel();
        refreshCommentsForRoute(path);
      },
    }, captureId);
  }

  function handlePinClicked(pinId, targetId) {
    var pinObj = lookupPin && lookupPin(pinId);
    if (pinObj && pinObj.additional_targets && pinObj.additional_targets.length) {
      performFlashAndScroll(pinObj, targetId);
      return;
    }
    if (pinObj) {
      if (panelCtl) panelCtl.readThread(pinObj);
      state.openPin = pinObj;
      state.openPinTargetId = null;
      var dlMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.deeplink;
      if (dlMod) {
        try { history.replaceState(null, '', dlMod.serializePinFragment(pinId)); } catch (_) { /* noop */ }
      }
    }
    if (threadScrollAPI && threadScrollAPI.scrollThreadToPin) {
      threadScrollAPI.scrollThreadToPin(document, pinId);
    }
    // Add transient highlight on the row.
    var sel = '[data-comment-id="' + String(pinId).replace(/"/g, '\\"') + '"]';
    var row = document.querySelector(sel);
    if (row && row.classList) {
      row.classList.add('hunkyard-live-thread-highlight');
      setTimeout(function () {
        if (row.classList) row.classList.remove('hunkyard-live-thread-highlight');
      }, 1500);
    }
  }

  function endReanchor(reason) {
    var pinId = state.reanchorPending;
    if (!pinId) return;
    var button = state.reanchorBtn;
    reanchorClickAPI.disarmReanchor({ state: state, toast: showToast }, reason);
    document.getElementById('liveReanchorPicker').hidden = true;
    updateModeHint();
    if (reason === 'selected') return;
    postToAgent({ type: 'cancel-reanchor' });
    if (state.pendingPinId === pinId) {
      state.pendingPinId = null;
      state.pendingPinTargetId = null;
      state.pendingFlashOnLoad = false;
      state.pendingCardHighlightClear = false;
    }
    if ((reason === 'cancel' || reason === 'timeout') && button && button.isConnected) button.focus();
  }

  registerInstaller(function installReanchorCancel() {
    var cancel = document.getElementById('liveReanchorCancel');
    if (cancel) cancel.addEventListener('click', function () {
      endReanchor('cancel');
    });
  });

  document.addEventListener('click', function (ev) {
    if (!reanchorClickAPI) return;
    var t = ev.target;
    if (!t || typeof t.matches !== 'function') return;
    if (!t.matches('.hunkyard-live-reanchor-btn')) return;
    if (targetEdit) {
      showToast('Save or cancel your target edits before re-anchoring.');
      return;
    }
    var pinId = t.getAttribute('data-pin-id');
    var pin = lookupPin(pinId);
    if (!pin || state.reanchorPending || (editInFlight && editInFlight.has('anchor:' + pinId))) return;
    document.getElementById('liveReanchorStatus').textContent = 'Opening the pin’s page…';
    document.getElementById('liveReanchorPicker').hidden = false;
    reanchorClickAPI.armReanchor({
      state: state,
      onTimeout: function () { endReanchor('timeout'); },
    }, pinId, t);
    updateModeHint();
    openPinAndFocus(pin);
    document.getElementById('liveReanchorCancel').focus();
  });

  registerInstaller(function installAgentBridge() {
    if (!state.iframeWindow || !state.proxyOrigin) return;
    var protocol = window.hunkyard && window.hunkyard.agentProtocol;
    if (!protocol) return;
    var dispatchMod = window.hunkyard.live.dispatch;
    var queueMod = window.hunkyard.live.queue;
    var originMod = window.hunkyard.live.origin;
    if (!dispatchMod || !queueMod || !originMod) return;

    _sender = queueMod.makeAgentSender({
      post: function (m) {
        var iw = state.iframeWindow;
        if (!iw) { _sender.requeue(m); return; }
        try { iw.postMessage(m, state.proxyOrigin); } catch (_) { /* noop */ }
      },
    });

    var dispatch = dispatchMod.makeMessageDispatcher({
      // The reviewer mostly works inside the app iframe, whose events never
      // reach this page; the agent forwards them.
      onActivity: function () { if (activityTracker) activityTracker.mark(); },
      onRecordedStep: handleRecordedStep,
      onAgentReady: handleAgentReady,
      onAgentError: handleAgentError,
      onSelection: handleSelection,
      onPinScreenshot: handlePinScreenshot,
      onRequestAncestorMenu: handleAncestorMenu,
      onFocusState: handleFocusState,
      onShortcutKey: handleIframeShortcutKey,
      onRouteChange: handleRouteChange,
      onPinClicked: handlePinClicked,
      onPinResolutionResult: handlePinResolutionResult,
      onViewportApplied: handleViewportApplied,
      onHoveredAncestorLevel: function (level) {
        if (state.menuController && typeof state.menuController.setHoveredLevel === 'function') {
          state.menuController.setHoveredLevel(level);
        }
      },
    });

    var guard = originMod.makeOriginGuard({
      expectSource: state.iframeWindow,
      expectOrigin: state.proxyOrigin,
    });

    // A bounded log of frame messages for tests and debugging. Screenshot
    // buffers are recorded by size only, so a long session cannot keep
    // every capture alive.
    window.__hunkyardLiveMessages = [];
    var LIVE_MESSAGE_LOG_LIMIT = 200;
    function loggedMessage(data) {
      if (!data || typeof data !== 'object') return data;
      var entry = {};
      Object.keys(data).forEach(function (key) {
        var value = data[key];
        entry[key] = (value instanceof ArrayBuffer || ArrayBuffer.isView(value)) ? { byteLength: value.byteLength } : value;
      });
      return entry;
    }
    window.addEventListener('message', function (ev) {
      if (!guard(ev)) return;
      var log = window.__hunkyardLiveMessages;
      if (!Array.isArray(log)) log = window.__hunkyardLiveMessages = [];
      if (ev.data && ev.data.type !== 'recorded-step') log.push(loggedMessage(ev.data));
      if (log.length > LIVE_MESSAGE_LOG_LIMIT) log.splice(0, log.length - LIVE_MESSAGE_LOG_LIMIT);
      try { dispatch(ev.data); } catch (e) { console.error('[live-mode] dispatch error:', e); }
    });
  });

  // ---- keyboard shortcut (p/Esc) gated on focus-state ----
  document.addEventListener('keydown', function (ev) {
    var t = ev.target;
    var localFocus = t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || (t.isContentEditable));
    if (localFocus || document.querySelector('dialog[open]')) return;
    var sc = window.hunkyard && window.hunkyard.live && window.hunkyard.live.shortcut;
    if (!sc) return;
    sc.handleShortcut(ev, {
      focusInInput: !!state.focusInInput,
      settingsOpen: !!(state.settingsOverlay && state.settingsOverlay.isOpen && state.settingsOverlay.isOpen()),
      actionForEvent: function (event) {
        var shortcuts = window.hunkyard && window.hunkyard.shortcuts;
        return shortcuts ? shortcuts.actionForEvent(event, 'live') : '';
      },
      invokeAction: invokeLiveShortcut,
      getMode: function () { return state.mode; },
      setMode: function (m) { setMode(m); },
      toggleShortcuts: function () {
        var settings = state.settingsOverlay;
        if (!settings) return;
        if (settings.isOpen && settings.isOpen() &&
            settings.getActiveTab && settings.getActiveTab() === 'shortcuts') {
          settings.close();
        } else if (settings.open) {
          settings.open('shortcuts');
        }
      },
      // Shift+F → click the finishBtn so the "no changes this round"
      // overlay + dedup guard inside the click handler fire just like a
      // mouse click. Skip when the button isn't installed yet or the UI
      // is already in a non-reviewing state (Waiting for agent, etc).
      finishReview: function () {
        var btn = document.getElementById('finishBtn');
        if (!btn || btn.disabled) return;
        if (state.uiState && state.uiState !== 'reviewing') return;
        btn.click();
      },
    });
  });

  // ============================================================
  // Lazy round resolution, deep-link activation, aria-live announcer,
  // round-counter tooltip, ancestor menu controller wiring, Esc cancel re-anchor.
  // ============================================================
  function announceLive(msg) {
    var el = state.ariaLiveEl || document.getElementById('hunkyard-live-aria-live');
    state.ariaLiveEl = el;
    if (!el) {
      // Fall back to the existing hunkyardLiveAnnouncer announcer.
      var legacy = document.getElementById('hunkyardLiveAnnouncer');
      if (legacy) {
        legacy.textContent = '';
        setTimeout(function () { legacy.textContent = msg; }, 30);
      }
      return;
    }
    el.textContent = '';
    setTimeout(function () { el.textContent = msg; }, 30);
  }
  state.announceLive = announceLive;

  function lookupPin(pinId) {
    var list = state.comments || [];
    for (var i = 0; i < list.length; i++) {
      if (list[i] && list[i].id === pinId) return list[i];
    }
    return null;
  }

  // ---- pinsByRoute view derived from state.comments ----
  function pinsByRoute() {
    var out = {};
    var list = state.comments || [];
    for (var i = 0; i < list.length; i++) {
      var c = list[i];
      if (!c || !c.dom_anchor) continue;
      var p = c.dom_anchor.pathname || '/';
      (out[p] = out[p] || []).push(c);
    }
    return out;
  }

  function scheduleResolutionForPath(path) {
    var rr = window.hunkyard && window.hunkyard.live && window.hunkyard.live.roundResolve;
    if (!rr) return;
    var pinsHere = pinFilterAPI.filterPinsForPath(pinsByRoute()[path] || [], path, state.currentRouteVariant);
    var ids = rr.pinsToResolveAtRoundStart(pinsHere, path);
    if (!ids.length) return;
    if (state.viewportInFlight) {
      if (!state.pendingResolutionPaths) state.pendingResolutionPaths = new Set();
      state.pendingResolutionPaths.add(path);
      state.resolutionCache[path] = 'queued-on-viewport';
      return;
    }
    postToAgent({ type: 'request-resolution' });
    state.resolutionCache[path] = 'in-flight';
    state.pendingByPath[path] = ids.length;
  }

  // SSE subscription + per-round-start state reset. /api/events emits
  // `live-round-start` { round: N }; file-changed and other event kinds
  // are owned by app.js's code-review handlers and ignored here.
  var sseMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.sse;
  var sseCtl = sseMod && sseMod.create({
    state: state,
    pinsByRoute: pinsByRoute,
    scheduleResolutionForPath: scheduleResolutionForPath,
    announceLive: announceLive,
    setUIState: setUIState,
    onReviewUnavailable: clearPageRecordings,
    onServerStopped: function () {
      setMode('navigate');
      state.readOnly = true;
      updatePinButton();
    },
    // comments-changed handler: re-fetch the canonical comment list so
    // CLI-driven mutations (`hunkyard comment --reply-to`, etc.) and other
    // client edits surface live without a manual refresh. refreshPanel
    // already does granular DOM upsert (see commit 93b19fe), so this
    // preserves scroll/focus inside open reply composers.
    reloadComments: function () {
      return loadAllComments().then(function () {
        refreshPanel();
        pushPinsToAgent();
      });
    },
    // Reload the proxied target page on round transition so reviewers see
    // the agent's freshly-rendered UI. Same-origin between agent and
    // proxied page is guaranteed by proxy.go, so contentWindow.location
    // .reload() is the cleanest path; fall back to re-setting iframe.src
    // (with a cache-buster) if contentWindow access throws — defensive
    // against detached frames during teardown.
    reloadIframe: function () {
      if (!els || !els.iframe) return;
      endReanchor('navigation');
      var agentReady = state.agentReady;
      agentReadyForCurrentLoad = false;
      state.agentReady = false;
      if (agentReady) postToAgent({ type: 'reload-page' });
      else loadIframe(proxyURL(state.currentRoute, state.currentRouteVariant));
    },
  });
  registerInstaller(function installLiveSSE() {
    if (sseCtl) sseCtl.install();
  });

  // Note: prior reconcileCurrentRound polled GET /api/review-cycle (405,
  // POST-only) and could never succeed. Initial round is read from
  // /api/session at install time; SSE live-round-start handles bumps.

  // ---- deep-link activation ----
  var cardHighlightTimer = null;
  function performFlashAndScroll(pin, targetId) {
    if (!pin || !pin.id) return;
    if (panelCtl) panelCtl.readThread(pin);
    var clearCardHighlight = state.pendingCardHighlightClear;
    state.pendingCardHighlightClear = false;
    if (cardHighlightTimer) {
      clearTimeout(cardHighlightTimer);
      cardHighlightTimer = null;
      try { postToAgent({ type: 'clear-highlight' }); } catch (_) { /* noop */ }
    }
    var threadScrollAPI = window.hunkyard && window.hunkyard.live && window.hunkyard.live.threadScroll;
    if (threadScrollAPI && threadScrollAPI.scrollThreadToPin) {
      try { threadScrollAPI.scrollThreadToPin(document, pin.id); } catch (_) { /* noop */ }
    }
    var anchor = deepLink.anchorForTarget(pin, targetId);
    if (state.reanchorPending === pin.id) {
      document.getElementById('liveReanchorStatus').textContent = 'Select a new target for this pin.';
      postToAgent({ type: 'enter-reanchor-mode', pin_id: pin.id });
    } else if (anchor && anchor.css_selector) {
      try { postToAgent({ type: 'keep-highlight', selector: anchor.css_selector, dom_anchor: anchor, scroll: true }); } catch (_) { /* noop */ }
      if (clearCardHighlight) {
        cardHighlightTimer = setTimeout(function () {
          try { postToAgent({ type: 'clear-highlight' }); } catch (_) { /* noop */ }
          cardHighlightTimer = null;
        }, 1000);
      }
    }
    try { postToAgent({ type: 'flash-marker', pin_id: pinMarkerId(pin.id, targetId) }); } catch (_) { /* noop */ }
    state.openPin = pin;
    state.openPinTargetId = targetId || null;
    try { history.replaceState(null, '', deepLink.serializePinFragment(pin.id, targetId)); } catch (_) { /* noop */ }
    state.pendingFlashOnLoad = false;
    state.pendingPinId = null;
    state.pendingPinTargetId = null;
    announceLive('Opened pin ' + pin.id + '.');
  }

  function activatePendingPinId() {
    var pinId = state.pendingPinId;
    if (!pinId) return;
    var captureId = state.pendingPinCaptureId;
    state.pendingPinCaptureId = null;
    var pin = lookupPin(pinId);
    if (!pin) {
      announceLive('Pin ' + pinId + ' not found.');
      state.pendingPinId = null;
      state.pendingPinTargetId = null;
      state.pendingFlashOnLoad = false;
      state.pendingCardHighlightClear = false;
      return;
    }
    if (captureId) {
      if ((pin.pin_captures || []).some(function (entry) { return entry.id === captureId; })) {
        state.pendingPinId = null;
        state.pendingPinTargetId = null;
        state.pendingFlashOnLoad = false;
        openPinComparison(pin, null, captureId);
        return;
      }
      showToast('This saved capture is unavailable.');
    }
    if (pin.dom_anchor && pin.dom_anchor.area) {
      if (panelCtl) panelCtl.readThread(pin);
      state.pendingPinId = state.pendingPinTargetId = null;
      state.pendingFlashOnLoad = false;
      history.replaceState(null, '', deepLink.serializePinFragment(pin.id));
      window.hunkyard.live.comparison.openAreaEvidence(pin, document.activeElement);
      return;
    }
    var targetId = state.pendingPinTargetId;
    var anchor = deepLink.anchorForTarget(pin, targetId);
    if (targetId && !anchor) {
      showToast('This target is no longer available. Opening the first target.');
      state.pendingPinTargetId = targetId = null;
      anchor = deepLink.anchorForTarget(pin, null);
    }
    try { history.replaceState(null, '', deepLink.serializePinFragment(pinId, targetId)); } catch (_) { /* noop */ }
    var targetPath = anchor ? anchor.pathname : pinPath(pin);
    var targetVariant = (anchor && anchor.route_variant) || '';
    var currentPath = state.currentRoutePathname || state.currentRoute;
    if (currentPath !== targetPath ||
        (targetVariant && state.currentRouteVariant !== targetVariant)) {
      // Establish pending state before navigation so even a very fast agent
      // route-change message cannot beat the flash/scroll latch.
      state.pendingFlashOnLoad = true;
      var url = proxyURL(targetPath, targetVariant);
      if (els.iframe && state.agentReady && currentPath === targetPath &&
          targetVariant.split('#')[0] === state.currentRouteVariant.split('#')[0]) {
        els.iframe.src = url;
        return;
      }
      if (els.iframe) loadIframe(url);
      state.currentRoutePathname = targetPath;
      state.currentRoute = utils.normaliseRoute(targetPath);
      state.currentRouteVariant = targetVariant;
      renderBreadcrumb();
      return;
    }
    // currentRoute is updated as soon as navigation starts, before the new
    // document is ready. A repeated click during that window must keep the
    // activation pending instead of posting to the outgoing document.
    if (!state.agentReady) {
      state.pendingFlashOnLoad = true;
      return;
    }
    performFlashAndScroll(pin, targetId);
  }
  state.activatePendingPinId = activatePendingPinId;

  // Shared activation path for comment cards. Same-route pins focus
  // immediately; cross-route pins reuse the deep-link pending latch and are
  // focused when the new document's agent is ready (or an SPA route changes).
  function openPinAndFocus(pin, targetId) {
    if (!pin || !pin.id) return;
    if (state.reanchorPending && state.reanchorPending !== pin.id) endReanchor('navigation');
    state.pendingPinId = pin.id;
    state.pendingPinTargetId = targetId || null;
    state.pendingPinCaptureId = null;
    state.pendingFlashOnLoad = false;
    state.pendingCardHighlightClear = true;
    activatePendingPinId();
  }
  state.openPinAndFocus = openPinAndFocus;

  registerInstaller(function installDeepLinkActivation() {
    // Defer until comments are loaded.
    var tries = 0;
    function attempt() {
      if (!state.pendingPinId) return;
      if (state.comments && state.comments.length) {
        activatePendingPinId();
        return;
      }
      if (++tries > 80) return; // ~20s cap
      setTimeout(attempt, 250);
    }
    attempt();
  });

  window.addEventListener('hashchange', function () {
    var link = deepLink.parseDeepLink(window.location.hash);
    if (!link) return;
    state.pendingPinId = link.pinId;
    state.pendingPinTargetId = link.targetId;
    state.pendingPinCaptureId = link.captureId;
    state.pendingCardHighlightClear = false;
    activatePendingPinId();
  });

  // Public helper for any code path that opens a pin (marker click, thread
  // row click, programmatic). Updates fragment via replaceState.
  function openPin(pin) {
    if (!pin) return;
    state.openPin = pin;
    state.openPinTargetId = null;
    var dl = window.hunkyard.live.deeplink;
    if (dl) {
      try { history.replaceState(null, '', dl.serializePinFragment(pin.id)); } catch (_) { /* noop */ }
    }
  }
  state.openPin_ = state.openPin_ || openPin;

  // ============================================================
  // Esc cancels re-anchor (chrome side).
  // ============================================================
  document.addEventListener('keydown', function (ev) {
    if (ev.key !== 'Escape' || document.querySelector('.hunkyard-live-comparison[open], .hunkyard-live-tool-dialog[open]')) return;
    if (state.mode === 'area') {
      ev.preventDefault();
      cancelArea();
      return;
    }
    if (pickingDraftTarget) {
      ev.preventDefault();
      ev.stopPropagation();
      cancelDraftTargetPicking();
      return;
    }
    if (!state.reanchorPending) return;
    var t = ev.target;
    var localFocus = t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || (t.isContentEditable));
    if (localFocus) return;
    ev.preventDefault();
    endReanchor('cancel');
  }, true);

  // ============================================================
  // Round-counter tooltip
  // ============================================================
  registerInstaller(function bindRoundTooltip() {
    var btn = document.getElementById('liveRoundCounter');
    if (!btn) return;
    var tooltipMod = window.hunkyard && window.hunkyard.live && window.hunkyard.live.roundTooltip;
    if (!tooltipMod) return;
    // Make focusable for keyboard users.
    if (!btn.hasAttribute('tabindex')) btn.setAttribute('tabindex', '0');
    var tip = document.createElement('div');
    tip.className = 'hunkyard-live-round-tooltip';
    tip.setAttribute('role', 'tooltip');
    tip.id = 'hunkyard-live-round-tooltip';
    btn.setAttribute('aria-describedby', tip.id);
    document.body.appendChild(tip);
    state.roundTooltipEl = tip;

    function show() {
      var allPins = (state.comments || []).filter(function (c) { return c && c.dom_anchor; });
      var t = tooltipMod.composeRoundTooltip({ round: state.currentRound, pins: allPins });
      tip.textContent = 'Round ' + t.round + '. ' + t.carried + ' carried, ' + t.resolved + ' resolved' +
        (t.outdated ? ', ' + t.outdated + ' outdated' : '') +
        (t.unchecked ? ', ' + t.unchecked + ' not checked yet' : '') + '.';
      var r = btn.getBoundingClientRect();
      tip.style.left = r.left + 'px';
      tip.style.top  = (r.bottom + 6) + 'px';
      tip.classList.add('hunkyard-live-round-tooltip--open');
    }
    function hide() { tip.classList.remove('hunkyard-live-round-tooltip--open'); }
    btn.addEventListener('mouseenter', show);
    btn.addEventListener('mouseleave', hide);
    btn.addEventListener('focus', show);
    btn.addEventListener('blur', hide);
  });

  // ============================================================
  // Lock window.hunkyard.live contract — submodules must use the documented
  // namespace (registered before this file loaded) instead of mutating it
  // here.
  // ============================================================
  try {
    Object.defineProperty(window.hunkyard, 'live', {
      value: state,
      writable: false,
      configurable: false,
      enumerable: true,
    });
  } catch (_) { /* already locked */ }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
