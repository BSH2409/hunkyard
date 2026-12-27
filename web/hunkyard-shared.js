// hunkyard-shared.js — helpers consumed by both app.js (code review) and
// live-mode.js (live review). Vanilla JS, no module loader.
//
// Exports onto window.hunkyard.shared. Order of <script> tags in index.html
// guarantees this file loads before app.js or live-mode.js.

(function () {
  'use strict';

  // Bind Ctrl/Cmd+Enter (submit) and Escape (cancel) to a text input/textarea.
  // opts.stopPropagation defaults to true (matches comment-form keydown behavior).
  function bindSubmitCancelKeys(el, onSubmit, onCancel, opts) {
    const stop = !opts || opts.stopPropagation !== false;
    el.addEventListener('keydown', function(e) {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        if (stop) e.stopPropagation();
        onSubmit(e);
      } else if (e.key === 'Escape') {
        e.preventDefault();
        if (stop) e.stopPropagation();
        onCancel(e);
      }
    });
  }

  // escapeHTML — canonical HTML escaper for the entire frontend. Escapes
  // &, <, >, ", and ' (single quote). Safe in both content and attribute
  // contexts.
  function escapeHTML(s) {
    if (s === null || s === undefined) return '';
    return String(s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  async function fetchJSON(url, opts) {
    const o = Object.assign({}, opts || {});
    o.headers = Object.assign({ 'Accept': 'application/json' }, (opts && opts.headers) || {});
    const r = await fetch(url, o);
    if (!r.ok) {
      const text = await r.text().catch(() => '');
      const err = new Error('fetchJSON ' + url + ' ' + r.status + ' ' + text);
      err.status = r.status;
      throw err;
    }
    const ct = (r.headers.get && r.headers.get('content-type')) || '';
    if (ct.indexOf('application/json') === -1) return null;
    return r.json();
  }

  // URL-decodes the value, matching setCookie's URL-encode on write. Keeping
  // get/set symmetric means callers don't sprinkle encode/decode at use sites.
  function getCookie(name) {
    const parts = (document.cookie || '').split(';');
    for (let i = 0; i < parts.length; i++) {
      const kv = parts[i].trim();
      const eq = kv.indexOf('=');
      if (eq < 0) continue;
      if (kv.slice(0, eq) === name) {
        const raw = kv.slice(eq + 1);
        try { return decodeURIComponent(raw); }
        catch (_) { return raw; }
      }
    }
    return null;
  }

  // Persist preferences across browser restarts.
  function setCookie(name, value) {
    document.cookie = name + '=' + encodeURIComponent(value)
      + '; path=/; max-age=31536000; SameSite=Strict';
  }

  function readThemeFromSettings() {
    return getSetting('theme') || 'system';
  }

  function applyThemeFromCookie() {
    const t = readThemeFromSettings();
    const html = document.documentElement;
    if (t === 'light' || t === 'dark') html.setAttribute('data-theme', t);
    else html.removeAttribute('data-theme');
    // UI palette for the chosen light/dark theme (hunkyard-theme-palette.js).
    if (window.hunkyard && window.hunkyard.themePalette) window.hunkyard.themePalette.applySaved(html);
  }

  // Rendered markdown follows the code display settings (Pierre applies them
  // to diffs and code files) through CSS keyed on <html data-line-numbers /
  // data-code-overflow>: gutter numbers hide, code blocks wrap. Call on load
  // and after either setting changes.
  function applyDisplayAttributes(root) {
    const html = root || document.documentElement;
    html.setAttribute('data-line-numbers', getSetting('lineNumbers', 'on') === 'off' ? 'off' : 'on');
    html.setAttribute('data-code-overflow', getSetting('codeOverflow', 'scroll') === 'wrap' ? 'wrap' : 'scroll');
  }

  const SETTINGS_COOKIE = 'hunkyard-settings';

  function readSettings() {
    const raw = getCookie(SETTINGS_COOKIE);
    if (!raw) return {};
    try {
      const settings = JSON.parse(raw);
      return settings && typeof settings === 'object' && !Array.isArray(settings) ? settings : {};
    } catch (_) {
      return {};
    }
  }
  function getSetting(key, fallback) {
    const settings = readSettings();
    return Object.prototype.hasOwnProperty.call(settings, key) ? settings[key] : fallback;
  }
  function setSetting(key, value) {
    const settings = readSettings();
    settings[key] = value;
    setCookie(SETTINGS_COOKIE, JSON.stringify(settings));
  }

  // ---- Code font ----
  // The `codeFont` setting overrides --hunkyard-font-code, which code lines,
  // diff rows, and inline <code> resolve through. An empty value means "use
  // theme.css's stack", so the override is removed rather than set to a
  // hardcoded copy of the default — the default can then change in one place.
  //
  // The two built-ins are always available. Installed font families are
  // discovered by the Go server and added by hunkyard-settings-panes.js.
  const CODE_FONT_PRESETS = [
    { id: 'default', label: 'Default (GitHub monospace)', stack: '' },
    { id: 'system', label: 'System monospace', stack: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace' },
  ];
  const MAX_CODE_FONT_LENGTH = 256;

  // Returns the sanitized stack, or '' when the value can't be trusted as a
  // font-family list. setProperty already drops values containing a `;`, but
  // rejecting the whole class of declaration-escaping characters up front lets
  // the settings UI tell the user their input was ignored instead of silently
  // falling back.
  function sanitizeCodeFont(value) {
    const v = String(value === null || value === undefined ? '' : value).trim();
    if (!v) return '';
    if (v.length > MAX_CODE_FONT_LENGTH) return '';
    if (/[;{}<>@]/.test(v)) return '';
    if (/url\s*\(/i.test(v) || /expression\s*\(/i.test(v)) return '';
    if (typeof CSS !== 'undefined' && CSS && CSS.supports && !CSS.supports('font-family', v)) return '';
    return v;
  }

  function applyCodeFont(stack) {
    const root = document.documentElement;
    if (!root || !root.style) return '';
    const clean = sanitizeCodeFont(stack);
    if (clean) root.style.setProperty('--hunkyard-font-code', clean);
    else root.style.removeProperty('--hunkyard-font-code');
    return clean;
  }

  function applyCodeFontFromCookie() {
    return applyCodeFont(getSetting('codeFont', ''));
  }

  // Persists then applies. Returns the stack that was actually stored, so a
  // caller can detect that an invalid custom value was rejected.
  function setCodeFont(stack) {
    const clean = sanitizeCodeFont(stack);
    setSetting('codeFont', clean);
    applyCodeFont(clean);
    return clean;
  }

  // Updates the navbar comment-count indicator. Both code-review (app.js)
  // and live-mode (live-mode.js) call this so the pill, classes, and
  // tooltip stay in lockstep — drift here is the navbar inconsistency the
  // user keeps noticing. Each mode still owns its own filter-pill counts,
  // since the filter pill itself isn't shared.
  //
  // opts: { totalCount, openCount }
  //   - totalCount: total comments (open + resolved)
  //   - openCount:  unresolved comments
  // Touches: #commentCountNumber (text), #commentCount (.comment-count-resolved
  // + title), #commentNavGroup (.has-comments + display).
  function updateCommentCountIndicator(opts) {
    var o = opts || {};
    var totalCount = o.totalCount | 0;
    var openCount = o.openCount | 0;
    var navGroup = document.getElementById('commentNavGroup');
    var navBtn = document.getElementById('commentCount');
    var numEl = document.getElementById('commentCountNumber');
    if (navGroup) navGroup.style.display = '';
    if (totalCount === 0) {
      if (navGroup) navGroup.classList.remove('has-comments');
      if (navBtn) {
        navBtn.classList.add('comment-count-resolved');
        navBtn.title = 'Toggle comments panel';
      }
      if (numEl) numEl.textContent = '';
    } else if (openCount > 0) {
      if (navGroup) navGroup.classList.add('has-comments');
      if (navBtn) {
        navBtn.classList.remove('comment-count-resolved');
        navBtn.title = openCount + ' unresolved comment' + (openCount === 1 ? '' : 's') + ' — toggle panel';
      }
      if (numEl) numEl.textContent = String(openCount);
    } else {
      if (navGroup) navGroup.classList.add('has-comments');
      if (navBtn) {
        navBtn.classList.add('comment-count-resolved');
        navBtn.title = totalCount + ' resolved comment' + (totalCount === 1 ? '' : 's') + ' — toggle panel';
      }
      if (numEl) numEl.textContent = String(totalCount);
    }
  }

  // ===== Modals =====
  // Every modal except settings is a <dialog class="modal">. Escape runs the
  // dialog's onCancel; a dialog without one (a paused review) cannot be
  // dismissed. The capture listener keeps Escape from reaching the page, and
  // preventing the keydown also stops the browser's own close request, which
  // ignores a prevented `cancel` event the second time.
  var openModals = [];

  function onModalKeydown(event) {
    var dialog = openModals[openModals.length - 1];
    if (!dialog || event.key !== 'Escape' || event.isComposing) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    if (dialog.modalOnCancel) dialog.modalOnCancel();
  }

  // The system can also close a dialog on its own, as Android's Back does.
  function onModalClosed(event) {
    var dialog = event.currentTarget;
    if (dialog.open || openModals.indexOf(dialog) < 0) return;
    if (dialog.modalOnCancel) dialog.modalOnCancel();
    if (openModals.indexOf(dialog) >= 0) dialog.showModal();
  }

  function openModal(dialog, opts) {
    var o = opts || {};
    dialog.modalOnCancel = o.onCancel || null;
    if (openModals.indexOf(dialog) < 0) {
      dialog.modalOpener = o.opener || document.activeElement;
      if (!openModals.length) document.addEventListener('keydown', onModalKeydown, true);
      openModals.push(dialog);
      dialog.addEventListener('close', onModalClosed);
      dialog.showModal();
      dialog.classList.add('active');
    }
    if (o.focus) o.focus.focus();
  }

  function closeModal(dialog) {
    var index = openModals.indexOf(dialog);
    if (index < 0) return;
    openModals.splice(index, 1);
    if (!openModals.length) document.removeEventListener('keydown', onModalKeydown, true);
    var toasts = dialog.querySelector('.mini-toast-host');
    if (toasts) document.body.appendChild(toasts);
    dialog.close();
    dialog.classList.remove('active');
    var opener = dialog.modalOpener;
    dialog.modalOpener = null;
    if (opener && opener.isConnected && !opener.disabled) opener.focus();
  }

  // ===== Toast =====
  // Unified mini-toast helper used by both code-review (app.js) and
  // live-mode (live-mode.js). Replaces the prior `showMiniToast`
  // (app.js, transition-based, rule-compliant) and `showToast`
  // (live-mode.js, called .remove() directly — violated frontend-js.md
  // "Never call .remove() on elements with CSS exit animations").
  //
  // API: showToast(message, opts?) -> dismiss()
  //   opts.timeout: ms before auto-dismiss (default 3000, 8000 with an
  //                 action; pass 0 to keep open)
  //   opts.kind:    'info' (default) | 'error' | 'success' (sets modifier class)
  //   opts.action:  { label, onClick(fromKeyboard) } adds a button. Such a
  //                 toast does not time out while hovered or focused.
  //   opts.focusAction: move focus to that button
  //   opts.returnFocus: where Escape on the toast sends focus
  //
  // The returned function dismisses the toast early (idempotent).
  // Cleanup is driven by `transitionend` on the visibility class toggle —
  // never by an unconditional setTimeout(remove).
  function ensureToastHost() {
    if (typeof document === 'undefined' || !document.body) return null;
    var host = document.querySelector('.mini-toast-host');
    if (!host) {
      host = document.createElement('div');
      host.className = 'mini-toast-host';
      document.body.appendChild(host);
    }
    // A modal is in the top layer, so a toast outside it would sit behind it.
    var modal = openModals[openModals.length - 1];
    if (modal && host.parentNode !== modal) modal.appendChild(host);
    return host;
  }

  function showToast(message, opts) {
    var host = ensureToastHost();
    if (!host) return function () {};
    var o = opts || {};
    var action = o.action;
    var timeout = (typeof o.timeout === 'number') ? o.timeout : action ? 8000 : 3000;
    var kind = (o.kind === 'error' || o.kind === 'success') ? o.kind : 'info';

    var t = document.createElement('div');
    t.className = 'mini-toast mini-toast--' + kind;
    t.setAttribute('role', kind === 'error' ? 'alert' : 'status');
    t.setAttribute('aria-live', kind === 'error' ? 'assertive' : 'polite');
    t.setAttribute('aria-atomic', 'true');
    t.textContent = (message == null) ? '' : String(message);
    host.appendChild(t);

    var raf = (typeof requestAnimationFrame === 'function')
      ? requestAnimationFrame
      : function (f) { return setTimeout(f, 16); };
    raf(function () { t.classList.add('mini-toast-visible'); });

    var dismissed = false;
    var settled = false;
    var timer = null;

    function finish() {
      if (settled) return;
      settled = true;
      if (t.parentNode) t.parentNode.removeChild(t);
    }

    function dismiss() {
      if (dismissed) return;
      dismissed = true;
      if (timer) { clearTimeout(timer); timer = null; }
      t.addEventListener('transitionend', finish, { once: true });
      t.classList.remove('mini-toast-visible');
      // Fallback: transitionend may not fire (reduced-motion, hidden tab,
      // tests). 400ms > the 300ms CSS transition.
      setTimeout(finish, 400);
    }

    var hovered = false;
    var focused = false;
    function arm() {
      if (timer) { clearTimeout(timer); timer = null; }
      if (timeout > 0 && !dismissed && !hovered && !focused) timer = setTimeout(dismiss, timeout);
    }

    if (action) addToastAction();
    arm();
    return dismiss;

    function addToastAction() {
      t.classList.add('mini-toast--action');
      var button = document.createElement('button');
      button.type = 'button';
      button.className = 'btn btn-sm';
      button.textContent = action.label;
      button.addEventListener('click', function (event) {
        dismiss();
        action.onClick(event.detail === 0);
      });
      t.appendChild(button);
      t.addEventListener('mouseenter', function () { hovered = true; arm(); });
      t.addEventListener('mouseleave', function () { hovered = false; arm(); });
      t.addEventListener('focusin', function () { focused = true; arm(); });
      t.addEventListener('focusout', function () { focused = false; arm(); });
      t.addEventListener('keydown', function (event) {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        event.stopPropagation();
        dismiss();
        if (o.returnFocus) o.returnFocus();
      });
      if (o.focusAction) button.focus();
    }
  }

  // Deletes at once and offers the server's restore of the same record. A
  // delete button pressed from the keyboard hands its focus to Undo.
  //   opts.url:         the record's DELETE endpoint
  //   opts.noun:        'Comment', 'Reply' or 'Message'
  //   opts.onDeleted(), opts.onRestored(fromKeyboard): refresh the page
  //   opts.returnFocus(): where Escape on the toast sends focus
  async function deleteWithUndo(opts) {
    var noun = opts.noun.toLowerCase();
    var pressed = document.activeElement;
    var fromKeyboard = !!pressed && pressed.matches('button:focus-visible');
    async function send(url, method, failure) {
      try {
        var res = await fetch(url, { method: method });
        if (!res.ok) throw new Error('Server returned ' + res.status);
        return true;
      } catch (err) {
        console.error(failure + ':', err);
        showToast(failure, { kind: 'error' });
        return false;
      }
    }
    if (!await send(opts.url, 'DELETE', 'Could not delete the ' + noun)) return false;
    await opts.onDeleted();
    showToast(opts.noun + ' deleted', {
      focusAction: fromKeyboard,
      returnFocus: opts.returnFocus,
      action: {
        label: 'Undo',
        onClick: async function (undoFromKeyboard) {
          var restoreUrl = opts.url.replace(/(?=\?|$)/, '/restore');
          if (await send(restoreUrl, 'POST', 'Could not restore the ' + noun)) await opts.onRestored(undoFromKeyboard);
        },
      },
    });
    return true;
  }

  // Keeps submit buttons disabled while the field has nothing to send. A
  // button marked aria-busy stays disabled until its send ends. Returns the
  // sync to run after setting the value without an input event.
  function disableWhileEmpty(field, buttons) {
    function sync() {
      var empty = field.disabled || !field.value.trim();
      buttons.forEach(function (button) {
        button.disabled = empty || button.getAttribute('aria-busy') === 'true';
      });
    }
    field.addEventListener('input', sync);
    sync();
    return sync;
  }

  // ===== formatStatsDuration =====
  // Human-readable duration: "42s", "3m", "1h", "1h 15m".
  function formatStatsDuration(seconds) {
    if (seconds < 60) return seconds + 's';
    var hours = Math.floor(seconds / 3600);
    var minutes = Math.floor((seconds % 3600) / 60);
    if (hours === 0) return minutes + 'm';
    if (minutes === 0) return hours + 'h';
    return hours + 'h ' + minutes + 'm';
  }

  // Wire up the summary receipt copy button (once).
  var _summaryBtnWired = false;
  function wireSummaryCopyBtn() {
    if (_summaryBtnWired) return;
    var btn = document.getElementById('summaryCopyBtn');
    if (!btn) return;
    _summaryBtnWired = true;
    btn.addEventListener('click', function () {
      var receipt = btn.closest('.summary-receipt');
      var text = receipt ? receipt.getAttribute('data-copy-text') : '';
      if (!text) return;
      navigator.clipboard.writeText(text).then(function () {
        btn.classList.add('copied');
        var iconCopy = btn.querySelector('.icon-copy');
        var iconCheck = btn.querySelector('.icon-check');
        if (iconCopy) iconCopy.style.display = 'none';
        if (iconCheck) iconCheck.style.display = '';
        setTimeout(function () {
          btn.classList.remove('copied');
          if (iconCopy) iconCopy.style.display = '';
          if (iconCheck) iconCheck.style.display = 'none';
        }, 1800);
      });
    });
  }

  var CONFETTI_COLORS = ['#56d364', '#85aaf8', '#ff8c6b', '#e8c555', '#d285f8'];
  function spawnConfetti(container) {
    if (!container) return;
    container.style.position = 'relative';
    container.style.overflow = 'hidden';
    for (var i = 0; i < 14; i++) {
      var dot = document.createElement('span');
      dot.className = 'confetti-dot';
      var size = 4 + Math.random() * 5;
      dot.style.width = size + 'px';
      dot.style.height = size + 'px';
      dot.style.left = (8 + Math.random() * 84) + '%';
      dot.style.top = (10 + Math.random() * 30) + '%';
      dot.style.background = CONFETTI_COLORS[i % CONFETTI_COLORS.length];
      dot.style.animationDelay = (Math.random() * 0.5) + 's';
      container.appendChild(dot);
    }
  }

  // ===== Auto-close after approve =====
  // When `close_on_approve_after_ms` is configured (global-only, see
  // internal/config/config.go), runFinishReview counts down on the waiting
  // dialog's message line and calls window.close() once the delay elapses.
  // A Cancel button (created lazily, reused across approvals) stops the
  // countdown and leaves the Approved dialog as-is. Ticks once per second
  // via chained setTimeout so tests can drive it with a fake clock (only
  // setTimeout/clearTimeout are needed, matching the showToast sandbox).
  var CLOSE_COUNTDOWN_TICK_MS = 1000;
  // In-flight countdown: { cancelled, timers, messageEl, cancelBtn }, or null
  // when idle. Held at module scope so clearAutoCloseTimers can abort a
  // countdown started by an earlier call.
  var _autoCloseRun = null;

  // Announce on the shared polite live region. The per-second countdown text
  // deliberately does NOT live here — repeating it every tick would flood a
  // screen reader; callers announce once when state changes.
  function announceAutoClose(text) {
    var el = document.getElementById('copyStatus');
    if (!el) return;
    el.textContent = '';
    el.textContent = text;
  }

  // Aborts any in-flight auto-close countdown and undoes its UI: clears the
  // pending ticks, marks the run cancelled so already-scheduled callbacks bail
  // out, hides the Cancel button and drops the timer role from the message
  // line. Callers must invoke this whenever the reviewer leaves the waiting
  // dialog ("Back to editing", overlay backdrop) — otherwise the countdown
  // keeps running behind the dismissed overlay and closes the tab.
  function clearAutoCloseTimers() {
    var run = _autoCloseRun;
    _autoCloseRun = null;
    if (!run) return;
    run.cancelled = true;
    run.timers.forEach(function (id) { clearTimeout(id); });
    if (run.cancelBtn) run.cancelBtn.style.display = 'none';
    if (run.messageEl && typeof run.messageEl.removeAttribute === 'function') {
      run.messageEl.removeAttribute('role');
    }
  }

  // Creates (once) or reuses the Cancel button, inserted right after
  // messageEl so it shows up under the "Closing in Ns…" text. Dynamic
  // creation avoids template churn across index.html / live-mode markup.
  function ensureCloseCancelBtn(messageEl) {
    var existing = document.getElementById('waitingCloseCancel');
    if (existing) return existing;
    if (!messageEl || !messageEl.parentNode || typeof messageEl.parentNode.insertBefore !== 'function') return null;
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.id = 'waitingCloseCancel';
    btn.className = 'btn btn-sm waiting-close-cancel';
    btn.textContent = 'Cancel';
    messageEl.parentNode.insertBefore(btn, messageEl.nextSibling);
    return btn;
  }

  // Starts (or no-ops) the auto-close countdown for this approval. `ms` is
  // the resolved `close_on_approve_after_ms` value — undefined/negative
  // means disabled (matches CloseOnApproveAfterMsEnabled on the Go side).
  function scheduleAutoClose(ms, messageEl) {
    clearAutoCloseTimers();
    if (typeof ms !== 'number' || !isFinite(ms) || ms < 0) return;

    var remaining = ms;
    var cancelBtn = ensureCloseCancelBtn(messageEl);
    var run = { cancelled: false, timers: [], messageEl: messageEl, cancelBtn: cancelBtn };
    _autoCloseRun = run;

    function showCountdown() {
      if (!messageEl) return;
      messageEl.style.display = '';
      messageEl.textContent = 'Closing in ' + Math.ceil(remaining / 1000) + 's…';
    }

    function onCancel() {
      if (run.cancelled) return;
      clearAutoCloseTimers();
      if (messageEl) { messageEl.style.display = 'none'; messageEl.textContent = ''; }
      // The Cancel button was focused and is now hidden — hand focus to the
      // Copy-prompt button so keyboard/AT users don't get dropped on <body>.
      var clip = document.getElementById('waitingClipboard');
      if (clip && typeof clip.focus === 'function') clip.focus();
      announceAutoClose('Auto-close cancelled. This tab will stay open.');
    }

    if (cancelBtn) {
      cancelBtn.style.display = '';
      cancelBtn.onclick = onCancel;
    }
    // role="timer" has an implicit aria-live of "off", so the per-second text
    // updates stay silent while still being exposed as a timer to AT.
    if (messageEl && typeof messageEl.setAttribute === 'function') {
      messageEl.setAttribute('role', 'timer');
    }
    // Move focus to Cancel so the escape hatch is reachable without hunting,
    // and announce the countdown once (never per tick).
    if (cancelBtn && typeof cancelBtn.focus === 'function') cancelBtn.focus();
    var totalSecs = Math.ceil(ms / 1000);
    announceAutoClose(
      'Approved. This tab closes in ' + totalSecs +
      (totalSecs === 1 ? ' second' : ' seconds') + '. Press Cancel to stay.',
    );

    function tick() {
      if (run.cancelled) return;
      if (remaining <= 0) {
        try { window.close(); } catch (_) {}
        // If the tab is still open (window.close() is a no-op on tabs the
        // browser didn't open via script), tell the user how to proceed.
        var closedCheckId = setTimeout(function () {
          if (run.cancelled || window.closed) return;
          // The countdown is spent, so tear it down: drop role="timer" (an
          // idle timer AT can still read) and hide Cancel, which no longer
          // cancels anything.
          clearAutoCloseTimers();
          if (messageEl) {
            messageEl.style.display = '';
            messageEl.textContent = 'You can close this tab.';
          }
          // role="timer" is aria-live "off", so the new text is silent on its
          // own; announce the terminal state on the polite region instead.
          announceAutoClose('Approved — you can close this tab.');
        }, 50);
        run.timers.push(closedCheckId);
        return;
      }
      showCountdown();
      var nextId = setTimeout(function () {
        remaining -= CLOSE_COUNTDOWN_TICK_MS;
        tick();
      }, Math.min(CLOSE_COUNTDOWN_TICK_MS, remaining));
      run.timers.push(nextId);
    }

    tick();
  }

  // ===== runFinishReview =====
  // Shared finish-review flow used by both code-review (app.js) and
  // live-mode (live-mode.js). POSTs /api/finish, parses
  // {approved, prompt}, drives the #waitingDialog modal (heading,
  // message, prompt body, "Copy prompt" affordance), replays the
  // approved-checkmark CSS animation via the offsetWidth reflow trick,
  // and copies the prompt to the clipboard. The caller owns its own
  // uiState transition via the onWaiting/onApproved callbacks.
  //
  // opts:
  //   canSubmit()       — optional final check before sending the review.
  //   onWaiting()        — called after a non-approved finish (caller flips uiState).
  //   onApproved(prompt) — called after an approved finish. Receives the prompt string.
  //   onError(err)       — error surfacer (caller decides toast vs. console). Default: console.error.
  //   dedup              — optional inflight flag (window.hunkyard.live.inflight.makeInFlightFlag()).
  //                        If provided and busy, the call is a no-op (returns null).
  //
  // Returns: Promise<{approved, prompt} | null>. Rejects only when onError is not
  // supplied; if onError is supplied, the error is delivered there and the promise
  // resolves to null (matches existing call-site ergonomics).
  var finishInFlight = false;
  async function runFinishReview(opts) {
    var o = opts || {};
    var dedup = o.dedup;
    if (serverStopped || finishInFlight) return null;
    if (dedup && typeof dedup.busy === 'function' && dedup.busy()) return null;
    if (dedup && typeof dedup.set === 'function') dedup.set();
    finishInFlight = true;
    try {
      if (typeof o.checkConsent === 'function') {
        var consentOk = await o.checkConsent();
        if (!consentOk) return null;
      }
      if (serverStopped) return null;
      var publication = window.hunkyardReview ? await window.hunkyardReview.prepare(o.publicationKey) : null;
      if (publication === false || serverStopped) return null;
      if (typeof o.canSubmit === 'function' && !o.canSubmit()) return null;
      var resp = await fetch('/api/finish', publication ? {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(publication),
      } : { method: 'POST' });
      if (!resp.ok) {
        var errorMessage = (await resp.text()).trim();
        throw new Error(errorMessage || 'Finish review failed: HTTP ' + resp.status);
      }
      var data = await resp.json();
      if (publication) {
        window.hunkyardReview.published();
        var preferenceStatus = document.getElementById('preferenceStatus');
        if (preferenceStatus) preferenceStatus.textContent = 'Preference classification pending in the launching CLI.';
      }
      var approved = !!data.approved;
      var prompt = data.prompt || 'I reviewed the changes, no feedback, good to go!';

      var dialog = document.getElementById('waitingDialog');
      var headingEl = document.getElementById('waitingHeading');
      var messageEl = document.getElementById('waitingMessage');
      var clipEl = document.getElementById('waitingClipboard');
      var promptEl = document.getElementById('waitingPrompt');
      var previewEl = document.getElementById('promptPreview');

      if (promptEl) promptEl.textContent = prompt;
      if (previewEl) previewEl.textContent = prompt;
      if (clipEl) {
        var copyLabel = clipEl.querySelector('.copy-label');
        if (copyLabel) copyLabel.textContent = 'Copy';
        clipEl.classList.remove('copied');
        clipEl.setAttribute('aria-label', 'Copy prompt to clipboard');
      }

      if (dialog) {
        dialog.classList.remove('approved');
        dialog.querySelectorAll('.confetti-dot').forEach(function (d) { d.remove(); });
        if (approved) {
          // Force reflow so the CSS animation restarts when the class is re-added.
          void dialog.offsetWidth;
          dialog.classList.add('approved');
          spawnConfetti(dialog.querySelector('.waiting-header'));
        }
      }
      if (headingEl) headingEl.textContent = approved ? 'Approved' : 'Review submitted';
      // A countdown from a previous approval must not survive into this
      // finish: on the non-approved path nothing else would stop it, and the
      // message line we're about to rewrite is the countdown's own output.
      clearAutoCloseTimers();
      if (messageEl) {
        if (approved) {
          messageEl.style.display = 'none';
        } else {
          messageEl.style.display = '';
          messageEl.textContent =
            "Your feedback is saved. The next review round will appear here.";
        }
      }

      var receiptEl = document.getElementById('summaryReceipt');
      var lineEl = document.getElementById('summaryLine');
      if (receiptEl && lineEl) {
        if (approved && data.stats) {
          var statParts = [];
          if (data.stats.files_reviewed) statParts.push(data.stats.files_reviewed + (data.stats.files_reviewed === 1 ? ' file' : ' files'));
          if (data.stats.comments_submitted) statParts.push(data.stats.comments_submitted + (data.stats.comments_submitted === 1 ? ' comment' : ' comments'));
          var dur = data.stats.duration_seconds;
          if (dur != null) statParts.push(formatStatsDuration(dur));
          if (statParts.length) {
            var plainText = 'Done reviewing — ' + statParts.join(' · ');
            receiptEl.setAttribute('data-copy-text', plainText);
            var html = 'Done reviewing <span class="sep">—</span> ';
            html += statParts.join(' <span class="sep">·</span> ');
            lineEl.innerHTML = html;
            receiptEl.style.display = '';
            wireSummaryCopyBtn();
          } else {
            receiptEl.style.display = 'none';
          }
        } else {
          receiptEl.style.display = 'none';
        }
      }

      try { await navigator.clipboard.writeText(prompt); } catch (_) {}

      var closeMs;
      if (approved) {
        // close_on_approve_after_ms is global-only and off by default. Prefer
        // the value baked into the /api/finish response: the daemon may stop
        // immediately after an approved finish (stopDaemonOnApproval), so a
        // separate /api/config round-trip can race and fail. Fall back to the
        // config endpoint only when the finish payload omits the field (older
        // daemon). Best-effort — a missing/failed config fetch just means no
        // auto-close, never blocks the approval itself.
        if (typeof data.close_on_approve_after_ms === 'number') {
          closeMs = data.close_on_approve_after_ms;
        } else {
          try {
            var cfgResp = await fetch('/api/config');
            if (cfgResp && cfgResp.ok) {
              var cfgData = await cfgResp.json();
              closeMs = cfgData && cfgData.close_on_approve_after_ms;
            }
          } catch (_) { /* best effort */ }
        }
      }

      if (approved && typeof o.onApproved === 'function') o.onApproved(prompt);
      else if (!approved && typeof o.onWaiting === 'function') o.onWaiting();

      // Must run after onApproved: the waiting overlay is display:none until
      // the caller flips uiState to 'waiting', and focus() on a hidden Cancel
      // button is a silent no-op.
      if (approved) scheduleAutoClose(closeMs, messageEl);

      return { approved: approved, prompt: prompt };
    } catch (err) {
      if (typeof o.onError === 'function') {
        o.onError(err);
        return null;
      }
      throw err;
    } finally {
      finishInFlight = false;
      if (dedup && typeof dedup.clear === 'function') dedup.clear();
    }
  }

  // ===== waitForSession =====
  // Shared base poll for the deferred-init readiness gate. The server
  // returns 503 until SetSession() completes — every endpoint other
  // than /api/health is gated. Callers (code-review init,
  // live-mode init) wrap this with their own UI hook via
  // onProgress(elapsedMs).
  //
  // opts:
  //   url        — defaults to '/api/session'.
  //   intervalMs — poll interval, default 200.
  //   maxWaitMs  — optional cap; rejects after with a timeout error.
  //   onProgress — optional (elapsedMs) => void, called before each retry sleep.
  //   signal     — optional AbortSignal; rejects with AbortError when aborted.
  //
  // Resolves with the parsed JSON payload on the first non-503 response.
  // Throws on network error, 5xx (other than 503), or non-JSON-shaped failures.
  async function waitForSession(opts) {
    var o = opts || {};
    var url = o.url || '/api/session';
    var intervalMs = (typeof o.intervalMs === 'number') ? o.intervalMs : 200;
    var maxWaitMs = (typeof o.maxWaitMs === 'number') ? o.maxWaitMs : 0;
    var onProgress = (typeof o.onProgress === 'function') ? o.onProgress : null;
    var signal = o.signal;
    var start = Date.now();

    function aborted() {
      return signal && signal.aborted;
    }
    function abortError() {
      var e = new Error('Aborted');
      e.name = 'AbortError';
      return e;
    }

    while (true) {
      if (aborted()) throw abortError();
      var elapsed = Date.now() - start;
      if (maxWaitMs > 0 && elapsed > maxWaitMs) {
        throw new Error('waitForSession: timed out after ' + maxWaitMs + 'ms');
      }

      var fetchOpts = signal ? { signal: signal } : undefined;
      var r = await fetch(url, fetchOpts);
      if (r.status !== 503) {
        if (!r.ok) {
          var err = new Error('waitForSession: HTTP ' + r.status);
          err.status = r.status;
          err.response = r;
          throw err;
        }
        return await r.json();
      }
      if (onProgress) onProgress(elapsed);
      await new Promise(function (resolve, reject) {
        var t = setTimeout(function () {
          if (signal) signal.removeEventListener('abort', onAbort);
          resolve();
        }, intervalMs);
        function onAbort() {
          clearTimeout(t);
          reject(abortError());
        }
        if (signal) signal.addEventListener('abort', onAbort, { once: true });
      });
    }
  }

  // ===== installSidebarResize =====
  // Shared sidebar/panel pointer-drag resize helper. Used by code-review
  // (app.js: file-tree handle, comments-panel handle) and live-mode
  // (panel-render: comments-panel handle).
  //
  // Owns all the bits the bare-bones live-mode implementation was missing:
  //   - Pointer capture (drag survives leaving the handle / window).
  //   - body.sidebar-resizing class — locks the cursor and disables text
  //     selection page-wide so the cursor doesn't flicker when the pointer
  //     leaves the strip mid-drag (style.css owns the rules).
  //   - Persistence on pointerup via setSetting(settingKey, width).
  //   - Min clamp, and a max that leaves the neighbouring column usable.
  //   - Keyboard a11y: ArrowLeft / ArrowRight nudges by 16px.
  //   - Double-click or Enter returns to the stylesheet's default width.
  //
  // The width is written to --panel-width on the panel. The stylesheet uses it
  // for both the width and the distance a hidden panel slides.
  //
  // Args:
  //   handle — the resize handle element (gets pointer events).
  //   panel  — the panel whose width is being changed.
  //   opts:
  //     settingKey — string. hunkyard-settings key for persistence (required for save).
  //     min        — number. Minimum width in px (default 200).
  //     edge       — 'left' | 'right'. Which edge of the panel the handle sits on.
  //                  'right' (default): handle on panel's right edge, drag-right grows.
  //                  'left':  handle on panel's left edge,  drag-left  grows.
  //     column     — element sharing the row with the panel. The panel may not
  //                  widen past what leaves it columnMin px, though its default
  //                  width and a quarter of the window are always allowed. A
  //                  saved width that no longer fits is shown narrower and kept
  //                  for a larger window.
  //     columnMin  — number. Required with column.
  //
  // Returns a teardown function that removes the listeners and clears state.
  //
  // Pure helper exposed alongside (resizedWidth) so tests can exercise
  // the math without a DOM.
  function resizedWidth(startWidth, startX, currentX, edge, min, max) {
    if (typeof min !== 'number' || min < 0) min = 200;
    var dir = edge === 'left' ? -1 : 1;
    var delta = (currentX - startX) * dir;
    var w = startWidth + delta;
    if (w > max) w = max;
    if (w < min) w = min;
    return w;
  }

  function installSidebarResize(handle, panel, opts) {
    if (!handle || !panel) return function () {};
    var o = opts || {};
    var settingKey = o.settingKey || null;
    var min = (typeof o.min === 'number') ? o.min : 200;
    var edge = (o.edge === 'left') ? 'left' : 'right';

    var column = o.column || null;
    // The width the user asked for; null follows the stylesheet.
    var preferred = settingKey ? getSetting(settingKey, null) : null;
    if (typeof preferred !== 'number' || preferred < min) preferred = null;

    var activePointerId = null;
    var startX = 0;
    var startW = 0;
    var dragMax = Infinity;
    var dragged = false;

    function maxWidth() {
      if (!column) return Infinity;
      var spare = panel.getBoundingClientRect().width + column.getBoundingClientRect().width - o.columnMin;
      var set = panel.style.getPropertyValue('--panel-width');
      panel.style.removeProperty('--panel-width');
      var byDefault = panel.getBoundingClientRect().width;
      if (set) panel.style.setProperty('--panel-width', set);
      return Math.floor(Math.max(byDefault, spare, (window.innerWidth || 0) / 4));
    }

    function save() {
      if (!settingKey) return;
      try { setSetting(settingKey, preferred); } catch (_) {}
    }

    // The separator's value is the panel width in pixels; a hidden panel
    // measures 0 and keeps the last value.
    function reportWidth() {
      var width = Math.round(panel.getBoundingClientRect().width);
      if (!width) return;
      handle.setAttribute('aria-valuemin', String(min));
      var max = column ? maxWidth() : window.innerWidth || 0;
      handle.setAttribute('aria-valuemax', String(Math.max(width, max)));
      handle.setAttribute('aria-valuenow', String(width));
    }

    function fit() {
      if (preferred !== null && activePointerId === null) {
        panel.style.setProperty('--panel-width', Math.min(preferred, maxWidth()) + 'px');
      }
      reportWidth();
    }
    fit();
    var observer = null;
    if (column && typeof ResizeObserver !== 'undefined') {
      // Deferred a frame: resizing the panel resizes the observed column.
      observer = new ResizeObserver(function () { requestAnimationFrame(fit); });
      observer.observe(column);
    }
    handle.addEventListener('focus', reportWidth);

    function onMove(ev) {
      if (ev.pointerId !== activePointerId) return;
      preferred = Math.round(resizedWidth(startW, startX, ev.clientX, edge, min, dragMax));
      dragged = true;
      panel.style.setProperty('--panel-width', preferred + 'px');
      reportWidth();
    }
    function onEnd(ev) {
      if (ev.pointerId !== activePointerId) return;
      handle.removeEventListener('pointermove', onMove);
      handle.removeEventListener('pointerup', onEnd);
      handle.removeEventListener('pointercancel', onEnd);
      try { handle.releasePointerCapture(activePointerId); } catch (_) {}
      activePointerId = null;
      handle.classList.remove('dragging');
      document.body.classList.remove('sidebar-resizing');
      // A plain click must not replace a saved width with a narrowed one.
      if (dragged) save();
    }
    function onDown(e) {
      if (e.button !== 0) return;
      e.preventDefault();
      activePointerId = e.pointerId;
      startX = e.clientX;
      startW = panel.getBoundingClientRect().width;
      dragMax = maxWidth();
      dragged = false;
      try { handle.setPointerCapture(e.pointerId); } catch (_) {}
      handle.classList.add('dragging');
      document.body.classList.add('sidebar-resizing');
      handle.addEventListener('pointermove', onMove);
      handle.addEventListener('pointerup', onEnd);
      handle.addEventListener('pointercancel', onEnd);
    }
    function reset() {
      preferred = null;
      panel.style.removeProperty('--panel-width');
      reportWidth();
      save();
    }
    function onKey(e) {
      if (e.key === 'Enter') {
        e.preventDefault();
        reset();
        return;
      }
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
      e.preventDefault();
      var dir = edge === 'left' ? -1 : 1;
      var sign = e.key === 'ArrowRight' ? 1 : -1;
      var current = panel.getBoundingClientRect().width;
      preferred = Math.round(Math.max(min, Math.min(maxWidth(), current + sign * dir * 16)));
      panel.style.setProperty('--panel-width', preferred + 'px');
      reportWidth();
      save();
    }

    handle.addEventListener('pointerdown', onDown);
    handle.addEventListener('keydown', onKey);
    handle.addEventListener('dblclick', reset);

    return function teardown() {
      if (observer) observer.disconnect();
      handle.removeEventListener('dblclick', reset);
      handle.removeEventListener('pointerdown', onDown);
      handle.removeEventListener('keydown', onKey);
      handle.removeEventListener('focus', reportWidth);
      handle.removeEventListener('pointermove', onMove);
      handle.removeEventListener('pointerup', onEnd);
      handle.removeEventListener('pointercancel', onEnd);
      if (activePointerId !== null) {
        try { handle.releasePointerCapture(activePointerId); } catch (_) {}
      }
      handle.classList.remove('dragging');
      document.body.classList.remove('sidebar-resizing');
    };
  }

  // ===== Image upload (paste + drag-drop) for comment textareas =====
  var pendingImageSeq = 0;

  function insertAtCursor(textarea, text) {
    var start = textarea.selectionStart;
    var end = textarea.selectionEnd;
    var before = textarea.value.substring(0, start);
    var after = textarea.value.substring(end);
    textarea.value = before + text + after;
    var cursor = start + text.length;
    textarea.selectionStart = textarea.selectionEnd = cursor;
    textarea.focus();
    textarea.dispatchEvent(new Event('input', { bubbles: true }));
  }

  function replaceInTextarea(textarea, needle, replacement) {
    var idx = textarea.value.indexOf(needle);
    if (idx === -1) return;
    var selStart = textarea.selectionStart;
    var selEnd = textarea.selectionEnd;
    textarea.value = textarea.value.substring(0, idx) + replacement + textarea.value.substring(idx + needle.length);
    var delta = replacement.length - needle.length;
    if (selStart > idx + needle.length) {
      textarea.selectionStart = selStart + delta;
      textarea.selectionEnd = selEnd + delta;
    } else if (selStart >= idx) {
      textarea.selectionStart = textarea.selectionEnd = idx + replacement.length;
    }
    textarea.dispatchEvent(new Event('input', { bubbles: true }));
  }

  // hasPendingUpload reports whether body still holds the placeholder of an
  // image paste that has not finished uploading: saving it then would keep
  // the placeholder instead of the image.
  function hasPendingUpload(body) {
    return /\]\(hunkyard-pending-\d+\)/.test(body || '');
  }

  function uploadAndInsertImage(textarea, file) {
    var seq = ++pendingImageSeq;
    var placeholder = '![uploading…](hunkyard-pending-' + seq + ')';
    insertAtCursor(textarea, placeholder);
    var formData = new FormData();
    formData.append('file', file, file.name || '');
    fetch('/api/attachments', { method: 'POST', body: formData })
      .then(function (res) {
        if (!res.ok) return res.text().then(function (msg) { throw new Error(msg || 'Upload failed: ' + res.status); });
        return res.json();
      })
      .then(function (data) {
        if (!data || !data.url) throw new Error('Malformed upload response');
        var alt = (data.original_filename || '').trim();
        replaceInTextarea(textarea, placeholder, '![' + alt + '](' + data.url + ')');
      })
      .catch(function (err) {
        console.error('Image paste upload failed:', err);
        replaceInTextarea(textarea, placeholder, '_[image upload failed]_');
      });
  }

  function attachImagePaste(textarea) {
    textarea.addEventListener('paste', function (event) {
      var clipboard = event.clipboardData;
      if (!clipboard) return;
      var items = clipboard.items;
      if (!items || items.length === 0) return;
      var images = [];
      for (var i = 0; i < items.length; i++) {
        if (items[i].kind === 'file' && items[i].type && items[i].type.indexOf('image/') === 0) {
          var f = items[i].getAsFile();
          if (f) images.push(f);
        }
      }
      if (images.length === 0) return;
      event.preventDefault();
      images.forEach(function (file) { uploadAndInsertImage(textarea, file); });
    });
  }

  function attachImageDragDrop(textarea) {
    function hasFiles(event) {
      var dt = event.dataTransfer;
      return !!(dt && dt.types && Array.prototype.indexOf.call(dt.types, 'Files') !== -1);
    }
    textarea.addEventListener('dragenter', function (event) {
      if (!hasFiles(event)) return;
      event.preventDefault();
      textarea.classList.add('drag-active');
    });
    textarea.addEventListener('dragover', function (event) {
      if (!hasFiles(event)) return;
      event.preventDefault();
      if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
      textarea.classList.add('drag-active');
    });
    textarea.addEventListener('dragleave', function (event) {
      if (event.target === textarea) textarea.classList.remove('drag-active');
    });
    textarea.addEventListener('drop', function (event) {
      var dt = event.dataTransfer;
      if (!dt || !dt.files || dt.files.length === 0) { textarea.classList.remove('drag-active'); return; }
      var images = [];
      for (var i = 0; i < dt.files.length; i++) {
        var file = dt.files[i];
        if (file && file.type && file.type.indexOf('image/') === 0) images.push(file);
      }
      if (images.length === 0) { textarea.classList.remove('drag-active'); return; }
      event.preventDefault();
      textarea.classList.remove('drag-active');
      textarea.focus();
      images.forEach(function (file) { uploadAndInsertImage(textarea, file); });
    });
  }

  function attachImageUploads(textarea) {
    attachImagePaste(textarea);
    attachImageDragDrop(textarea);
  }

  // Set once the daemon announced server-shutdown; the page is read only from
  // then on, so nothing may re-enable finishing.
  var serverStopped = false;

  // Shows the finish button as a disabled "Session complete" once the server
  // has stopped. Returns true when it did, so callers skip their own label.
  function lockFinishBtnIfStopped(btn) {
    if (!serverStopped || !btn) return false;
    btn.textContent = 'Session complete';
    btn.disabled = true;
    btn.classList.remove('btn-primary');
    return true;
  }

  // A paused review: the daemon freed its port after idle_pause_minutes and
  // comes back through the agent (`hunkyard --session <id>`). The tab says so
  // instead of "Session complete", and reconnects when the review resumes.
  var paused = false;

  function pausedOverlayHTML(info) {
    var id = escapeHTML((info && info.review_id) || '');
    var command = escapeHTML((info && info.command) || ('hunkyard --session ' + ((info && info.review_id) || '')));
    return '<div class="modal-body paused-dialog">' +
      '<h3 class="modal-title" id="pausedHeading">Review paused</h3>' +
      '<p class="modal-text">Ask your agent to resume this review.</p>' +
      '<p class="paused-id">Review <code>' + id + '</code></p>' +
      '<div class="paused-command"><code>' + command + '</code>' +
      '<button type="button" class="btn btn-sm paused-copy" data-copy="' + command + '" aria-label="Copy resume command">Copy</button></div>' +
      '</div>';
  }

  function showPaused(info) {
    paused = true;
    if (typeof document === 'undefined' || !document.body || !document.createElement) return;
    var overlay = document.getElementById('pausedOverlay');
    if (!overlay) {
      overlay = document.createElement('dialog');
      overlay.id = 'pausedOverlay';
      overlay.className = 'modal';
      overlay.setAttribute('aria-labelledby', 'pausedHeading');
      document.body.appendChild(overlay);
    }
    overlay.innerHTML = pausedOverlayHTML(info);
    watchForResume(info && info.review_id);
    var copy = overlay.querySelector('.paused-copy');
    openModal(overlay, { focus: copy });
    if (copy && navigator.clipboard) {
      copy.addEventListener('click', function () {
        navigator.clipboard.writeText(copy.getAttribute('data-copy')).then(function () {
          copy.textContent = 'Copied';
          setTimeout(function () { copy.textContent = 'Copy'; }, 2000);
        }).catch(function () {});
      });
    }
  }

  // isOwnReviewServing reports whether this port is serving the paused
  // review again. Another review can take a freed port (the default 5000),
  // and the tab must not quietly turn into it. /api/session answers 503
  // until the resumed daemon is ready.
  function isOwnReviewServing(reviewId, fetchFn) {
    return Promise.resolve()
      .then(function () { return fetchFn('/api/session', { cache: 'no-store' }); })
      .then(function (res) {
        if (!res.ok) return false;
        if (!reviewId) return true;
        return res.json().then(function (body) { return !!body && body.session_key === reviewId; });
      })
      .catch(function () { return false; });
  }

  // While paused, check every few seconds whether the review came back on
  // this port (`hunkyard --session <id>` reuses it when free) and reload.
  var resumeTimer = null;
  function watchForResume(reviewId) {
    if (resumeTimer || typeof fetch !== 'function' || typeof setInterval !== 'function') return;
    resumeTimer = setInterval(function () {
      isOwnReviewServing(reviewId, fetch).then(function (back) {
        if (!back || !resumeTimer) return;
        clearInterval(resumeTimer);
        resumeTimer = null;
        if (typeof location !== 'undefined') location.reload();
      });
    }, 3000);
  }

  function isPaused() { return paused; }

  function isServerStopped() { return serverStopped; }

  function showDisconnected() {
    // A pause stops the server too; the Paused screen already explains it.
    if (paused) return;
    serverStopped = true;
    lockFinishBtnIfStopped(document.getElementById('finishBtn'));
    if (document.querySelector('.disconnected-banner')) return;
    var header = document.querySelector('.header');
    if (!header) return;
    var banner = document.createElement('div');
    banner.className = 'disconnected-banner';
    banner.setAttribute('role', 'status');
    banner.setAttribute('aria-live', 'polite');
    var pill = document.createElement('div');
    pill.className = 'disconnected-pill';
    pill.innerHTML = '<svg width="14" height="14" viewBox="0 0 14 14" fill="none" aria-hidden="true"><circle cx="7" cy="7" r="6" fill="currentColor" opacity="0.18"/><circle cx="7" cy="7" r="6" stroke="currentColor" stroke-width="1.25"/><path d="M4.5 7.1 L6.3 8.9 L9.5 5.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>Server stopped';
    var text = document.createElement('span');
    text.className = 'disconnected-text';
    text.textContent = 'Your review is now read only. Safe to close this tab.';
    banner.appendChild(pill);
    banner.appendChild(text);
    header.insertAdjacentElement('afterend', banner);
    var setHeaderVar = function () {
      document.documentElement.style.setProperty('--hunkyard-header-height', header.offsetHeight + 'px');
    };
    setHeaderVar();
    if (typeof ResizeObserver !== 'undefined') {
      new ResizeObserver(setHeaderVar).observe(header);
    } else {
      window.addEventListener('resize', setHeaderVar);
    }
  }

  // pathCompare — byte-order string compare matching Go sort.Strings and GitHub
  // PR file order. localeCompare puts '_' before '.' (foo_test.go before foo.go).
  function pathCompare(a, b) {
    const min = Math.min(a.length, b.length);
    for (let i = 0; i < min; i++) {
      const diff = a.charCodeAt(i) - b.charCodeAt(i);
      if (diff !== 0) return diff;
    }
    return a.length - b.length;
  }

  // ===== project prompt trust =====

  var AGENT_PROMPTS_GUIDE_URL = 'https://github.com/BSH2409/hunkyard/blob/main/docs/agent-prompts.md';
  var COMMAND_HOOKS_GUIDE_URL = 'https://github.com/BSH2409/hunkyard/blob/main/docs/agent-hooks.md';

  var activeProjectPromptTrustResolve = null;

  function showProjectPromptTrustDialog(cfg) {
    return new Promise(function (resolve) {
      var existing = document.getElementById('projectPromptTrustOverlay');
      if (existing) {
        if (activeProjectPromptTrustResolve) {
          activeProjectPromptTrustResolve(false);
          activeProjectPromptTrustResolve = null;
        }
        closeModal(existing);
        existing.remove();
      }
      activeProjectPromptTrustResolve = resolve;

      var overlay = document.createElement('dialog');
      overlay.id = 'projectPromptTrustOverlay';
      overlay.className = 'modal modal--md';
      overlay.setAttribute('aria-labelledby', 'projectPromptTrustTitle');
      overlay.innerHTML =
        '<div class="modal-body">' +
          '<h3 id="projectPromptTrustTitle" class="modal-title">Trust this project\'s instructions and commands?</h3>' +
          '<p class="modal-text ppt-sub">This repository defines agent instructions, or commands that run on your machine when you submit a review. ' +
            'Read them before you trust the project. ' +
            '<a href="' + escapeHTML(AGENT_PROMPTS_GUIDE_URL) + '" target="_blank" rel="noopener">Agent prompts guide</a>, ' +
            '<a href="' + escapeHTML(COMMAND_HOOKS_GUIDE_URL) + '" target="_blank" rel="noopener">command hooks guide</a>.</p>' +
          '<ul class="ppt-sources"></ul>' +
          '<pre class="ppt-preview" id="projectPromptPreview" aria-label="Instructions and commands"></pre>' +
          '<div class="modal-footer">' +
            '<button type="button" class="btn-link" id="pptUseDefaultsBtn">Use Hunkyard defaults</button>' +
            '<button type="button" class="btn" id="pptTrustAlwaysBtn">Always trust this project</button>' +
            '<button type="button" class="btn btn-primary" id="pptTrustUntilChangeBtn">Trust until they change</button>' +
          '</div>' +
        '</div>';

      document.body.appendChild(overlay);

      function showWhatWouldBeTrusted() {
        overlay.querySelector('.ppt-sources').innerHTML = (cfg.project_prompt_sources || []).map(function (s) {
          return '<li><code>' + escapeHTML(s) + '</code></li>';
        }).join('');
        overlay.querySelector('#projectPromptPreview').textContent = cfg.project_prompt_preview || '';
      }
      showWhatWouldBeTrusted();

      function close(result) {
        closeModal(overlay);
        overlay.remove();
        if (activeProjectPromptTrustResolve === resolve) {
          activeProjectPromptTrustResolve = null;
        }
        resolve(result);
      }

      function trustButtons() {
        return [
          overlay.querySelector('#pptUseDefaultsBtn'),
          overlay.querySelector('#pptTrustUntilChangeBtn'),
          overlay.querySelector('#pptTrustAlwaysBtn'),
        ].filter(Boolean);
      }

      function setTrustButtonsDisabled(disabled) {
        trustButtons().forEach(function (btn) { btn.disabled = disabled; });
      }

      async function postTrust(mode) {
        try {
          var r = await fetch('/api/project-prompts/trust', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ mode: mode, content_hash: cfg.project_prompt_content_hash }),
          });
          if (r.status === 409) {
            await refreshProjectTrust(cfg);
            if (!cfg.project_prompts_untrusted) return true;
            showWhatWouldBeTrusted();
            window.hunkyard.shared.showToast('The project\'s instructions or commands changed. Read them again.');
            return false;
          }
          if (!r.ok) throw new Error('HTTP ' + r.status);
          cfg.project_prompts_untrusted = false;
          return true;
        } catch (e) {
          console.error('Failed to record prompt trust:', e);
          if (window.hunkyard && window.hunkyard.shared && window.hunkyard.shared.showToast) {
            window.hunkyard.shared.showToast('Failed to save trust choice', { kind: 'error' });
          }
          return false;
        }
      }

      async function onTrustClick(mode) {
        setTrustButtonsDisabled(true);
        if (await postTrust(mode)) close(true);
        else setTrustButtonsDisabled(false);
      }

      openModal(overlay, {
        focus: overlay.querySelector('#pptUseDefaultsBtn'),
        onCancel: function () { close(false); },
      });

      overlay.querySelector('#pptUseDefaultsBtn').addEventListener('click', function () {
        onTrustClick('defaults');
      });
      overlay.querySelector('#pptTrustUntilChangeBtn').addEventListener('click', function () {
        onTrustClick('until_change');
      });
      overlay.querySelector('#pptTrustAlwaysBtn').addEventListener('click', function () {
        onTrustClick('always');
      });
    });
  }

  async function refreshProjectTrust(cfg) {
    var response = await fetch('/api/config');
    if (!response.ok) throw new Error('GET /api/config: HTTP ' + response.status);
    var fresh = await response.json();
    ['project_prompts_untrusted', 'project_prompt_sources', 'project_prompt_preview', 'project_prompt_content_hash'].forEach(function (key) {
      cfg[key] = fresh[key];
    });
  }

  // ensureProjectPromptTrust asks about the project's instructions and commands
  // as they are now, which the agent may have edited since the page loaded.
  async function ensureProjectPromptTrust(cfg) {
    try {
      await refreshProjectTrust(cfg);
    } catch (e) {
      console.error('Failed to read the project trust state:', e);
      window.hunkyard.shared.showToast('Could not check the project\'s instructions and commands. Try again.', { kind: 'error' });
      return false;
    }
    if (!cfg.project_prompts_untrusted) return true;
    return showProjectPromptTrustDialog(cfg);
  }

  function isFinishSubmitted(finishBtn) {
    return finishBtn.textContent === 'Waiting…' || finishBtn.textContent === 'Approved';
  }

  function applyProjectPromptTrustUI(cfg, finishBtn) {
    if (!finishBtn || !cfg) return;
    if (lockFinishBtnIfStopped(finishBtn)) return;
    if (cfg.project_prompts_untrusted) {
      // The trust dialog is opened by the finish button's click handler.
      // Keep the button actionable so the user can make that trust choice;
      // /api/finish remains guarded server-side until they do.
      finishBtn.title = 'Review the project\'s instructions and commands before finishing';
      if (!isFinishSubmitted(finishBtn)) {
        finishBtn.disabled = false;
      }
      return;
    }
    finishBtn.title = '';
    // Re-enable after trust; skip if finish flow already moved to waiting state.
    if (!isFinishSubmitted(finishBtn)) {
      finishBtn.disabled = false;
    }
  }

  window.hunkyard = window.hunkyard || {};
  window.hunkyard.shared = {
    bindSubmitCancelKeys,
    pathCompare,
    escapeHTML,
    fetchJSON,
    getCookie,
    setCookie,
    readThemeFromSettings,
    applyThemeFromCookie,
    applyDisplayAttributes,
    readSettings,
    getSetting,
    setSetting,
    CODE_FONT_PRESETS,
    sanitizeCodeFont,
    applyCodeFont,
    applyCodeFontFromCookie,
    setCodeFont,
    updateCommentCountIndicator,
    showToast,
    deleteWithUndo,
    disableWhileEmpty,
    runFinishReview,
    scheduleAutoClose,
    clearAutoCloseTimers,
    waitForSession,
    installSidebarResize,
    resizedWidth,
    attachImageUploads,
    hasPendingUpload,
    showDisconnected,
    showPaused,
    openModal,
    closeModal,
    isServerStopped,
    pausedOverlayHTML,
    isPaused,
    isOwnReviewServing,
    lockFinishBtnIfStopped,
    ensureProjectPromptTrust,
    applyProjectPromptTrustUI,
  };
})();
