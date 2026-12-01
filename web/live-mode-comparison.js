(function () {
  'use strict';

  var captureSequence = 0;

  function captureAtViewport(target, viewport, routes, signal) {
    return new Promise(function (resolve) {
      var protocol = window.hunkyard.agentProtocol;
      var selectionId = 'compare-' + (++captureSequence);
      var frame = document.createElement('iframe');
      frame.className = 'hunkyard-live-comparison-frame';
      frame.title = 'Screenshot capture';
      frame.tabIndex = -1;
      frame.inert = true;
      frame.setAttribute('aria-hidden', 'true');
      frame.referrerPolicy = 'no-referrer';
      frame.style.width = viewport.width + 'px';
      frame.style.height = viewport.height + 'px';
      frame.src = routes.urlForRoute(target.dom_anchor.pathname, target.dom_anchor.route_variant);
      var requested = false;
      var timeout = setTimeout(function () { finish({ reason: 'timeout' }); }, 10000);

      function finish(result) {
        clearTimeout(timeout);
        window.removeEventListener('message', receive);
        signal.removeEventListener('abort', abort);
        frame.remove();
        resolve(result);
      }

      function abort() {
        finish({ reason: 'cancelled' });
      }

      function receive(event) {
        if (event.source !== frame.contentWindow || event.origin !== routes.origin) return;
        var msg = event.data;
        if (!protocol.validateMessage(msg).ok) return;
        if (msg.type === protocol.A2C.AGENT_READY && !requested) {
          requested = true;
          frame.contentWindow.postMessage({
            type: protocol.C2A.CAPTURE_PIN,
            selection_id: selectionId,
            dom_anchor: target.dom_anchor,
          }, routes.origin);
        } else if (msg.type === protocol.A2C.PIN_SCREENSHOT && msg.selection_id === selectionId) {
          finish(msg.ok && msg.bytes.byteLength > 5 * 1024 * 1024 ? { reason: 'too-large' } : msg);
        }
      }

      signal.addEventListener('abort', abort, { once: true });
      window.addEventListener('message', receive);
      document.body.appendChild(frame);
    });
  }

  function describeFailure(reason) {
    if (reason === 'target-unavailable') return 'The target is missing or hidden on the current page.';
    if (reason === 'route-changed') return 'The saved page opened a different route.';
    if (reason === 'viewport') return 'The saved viewport could not be reproduced.';
    return 'The current page could not be captured.';
  }

  function open(pin, opener, routes) {
    var targets = [pin].concat(pin.additional_targets || []).filter(function (target) {
      return target.dom_anchor && target.pin_screenshot && target.pin_screenshot.file;
    });
    if (!targets.length || document.querySelector('.hunkyard-live-comparison')) return;

    var dialog = document.createElement('dialog');
    dialog.className = 'hunkyard-live-comparison';
    dialog.dataset.view = 'original';
    dialog.setAttribute('aria-labelledby', 'liveComparisonTitle');
    dialog.innerHTML =
      '<header><h2 id="liveComparisonTitle">Visual comparison</h2>' +
        '<button type="button" class="btn btn-sm" autofocus>Close</button></header>' +
      '<label class="hunkyard-live-comparison-target" hidden>Target <select></select></label>' +
      '<div class="hunkyard-live-comparison-toggle" role="group" aria-label="Comparison view">' +
        '<button type="button" class="btn btn-sm" data-view="original" aria-pressed="true">Original</button>' +
        '<button type="button" class="btn btn-sm" data-view="current" aria-pressed="false">Current</button></div>' +
      '<div class="hunkyard-live-comparison-images">' +
        '<figure data-side="original"><figcaption><strong>Original</strong> <span></span></figcaption>' +
          '<img alt="Original capture"><p role="status" hidden>The original capture could not be loaded.</p></figure>' +
        '<figure data-side="current"><figcaption><strong>Current</strong> <span></span></figcaption>' +
          '<img alt="Current capture" hidden><p role="status"></p></figure>' +
      '</div>';

    var targetPicker = dialog.querySelector('select');
    dialog.querySelector('.hunkyard-live-comparison-target').hidden = targets.length < 2;
    var chipLabel = window.hunkyard.commentCardHelpers.chipLabel;
    targets.forEach(function (target, index) {
      var anchor = target.dom_anchor;
      targetPicker.add(new Option(chipLabel(anchor) + ' · ' + anchor.pathname + (anchor.route_variant || ''), index));
    });
    var original = dialog.querySelector('[data-side="original"]');
    var current = dialog.querySelector('[data-side="current"]');
    var originalImage = original.querySelector('img');
    var currentImage = current.querySelector('img');
    var currentStatus = current.querySelector('p');
    var capture;
    var currentURL;

    function clearCapture() {
      if (capture) capture.abort();
      if (currentURL) URL.revokeObjectURL(currentURL);
      currentURL = null;
      currentImage.removeAttribute('src');
      currentImage.hidden = true;
    }

    async function showTarget() {
      clearCapture();
      var target = targets[Number(targetPicker.value)];
      var shot = target.pin_screenshot;
      var viewport = shot.viewport || {};
      var hasViewport = Number.isInteger(viewport.width) && Number.isInteger(viewport.height) &&
        viewport.width > 0 && viewport.height > 0 && viewport.width <= 8192 && viewport.height <= 8192;
      var dimensions = hasViewport ? viewport.width + ' × ' + viewport.height : 'Viewport unknown';
      original.querySelector('figcaption span').textContent = dimensions;
      original.querySelector('p').hidden = true;
      originalImage.hidden = false;
      originalImage.src = '/api/attachments/' + encodeURIComponent(shot.file);
      current.querySelector('figcaption span').textContent = 'Round ' + routes.round + ' · ' + dimensions;
      currentStatus.hidden = false;
      if (!hasViewport) {
        currentStatus.textContent = describeFailure('viewport');
        return;
      }
      currentStatus.textContent = 'Capturing the current page…';
      capture = new AbortController();
      var signal = capture.signal;
      var result = await captureAtViewport(target, viewport, routes, signal);
      if (signal.aborted) return;
      if (result.ok && (result.viewport.width !== viewport.width || result.viewport.height !== viewport.height)) {
        result = { reason: 'viewport' };
      }
      if (!result.ok) {
        currentStatus.textContent = describeFailure(result.reason);
        return;
      }
      currentURL = URL.createObjectURL(new Blob([result.bytes], { type: 'image/png' }));
      currentImage.src = currentURL;
      currentImage.hidden = false;
      currentStatus.hidden = true;
    }

    originalImage.addEventListener('error', function () {
      originalImage.hidden = true;
      original.querySelector('p').hidden = false;
    });
    dialog.querySelector('header button').addEventListener('click', function () { dialog.close(); });
    dialog.querySelectorAll('button[data-view]').forEach(function (button) {
      button.addEventListener('click', function () {
        dialog.dataset.view = button.dataset.view;
        dialog.querySelectorAll('button[data-view]').forEach(function (option) {
          option.setAttribute('aria-pressed', String(option === button));
        });
      });
    });
    targetPicker.addEventListener('change', showTarget);
    dialog.addEventListener('close', function () {
      clearCapture();
      dialog.remove();
      if (opener.isConnected) opener.focus();
    }, { once: true });
    document.body.appendChild(dialog);
    dialog.showModal();
    showTarget();
  }

  window.hunkyard.live.comparison = { open: open };
})();
