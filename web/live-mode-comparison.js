(function () {
  'use strict';

  var captureSequence = 0;

  function closeButton() {
    return '<button type="button" class="icon-btn icon-btn--md" aria-label="Close" autofocus>' +
      window.hunkyard.icons.ICON_CLOSE + '</button>';
  }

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

  function open(pin, opener, routes, captureId) {
    var captures = (pin.pin_captures || []).filter(function (entry) { return entry.original && entry.current; });
    var linkedCapture = captures.find(function (entry) { return entry.id === captureId; });
    var targets = [{ id: '', dom_anchor: pin.dom_anchor, pin_screenshot: pin.pin_screenshot }]
      .concat(pin.additional_targets || []).filter(function (target) {
      return target.dom_anchor && target.pin_screenshot && target.pin_screenshot.file;
    });
    captures.forEach(function (entry) {
      var id = entry.target_id || '';
      if (!targets.some(function (target) { return target.id === id; })) {
        targets.push({ id: id, dom_anchor: entry.dom_anchor, pin_screenshot: entry.original, historical: true });
      }
    });
    if (!targets.length) return;
    var opened = document.querySelector('.hunkyard-live-comparison');
    if (opened) {
      if (captureId && opened.dataset.captureId !== captureId) {
        opened.addEventListener('close', function () { open(pin, opener, routes, captureId); }, { once: true });
        opened.close();
      }
      return;
    }

    var dialog = document.createElement('dialog');
    dialog.className = 'hunkyard-live-comparison';
    dialog.dataset.view = 'original';
    dialog.setAttribute('aria-labelledby', 'liveComparisonTitle');
    dialog.innerHTML =
      '<header><h2 id="liveComparisonTitle">Visual comparison</h2>' +
        closeButton() + '</header>' +
      '<label class="hunkyard-live-comparison-target" hidden>Target <select></select></label>' +
      '<label class="hunkyard-live-comparison-target" hidden>Capture <select></select></label>' +
      '<div class="hunkyard-live-comparison-retain">' +
        '<button type="button" class="btn btn-sm" hidden>Save round capture</button>' +
        '<a hidden></a><span role="status"></span></div>' +
      '<div class="comments-filter-toggle hunkyard-live-comparison-toggle" role="group" aria-label="Comparison view">' +
        '<button type="button" class="toggle-btn active" data-view="original" aria-pressed="true">Original</button>' +
        '<button type="button" class="toggle-btn" data-view="current" aria-pressed="false">Current</button></div>' +
      '<div class="hunkyard-live-comparison-images">' +
        '<figure data-side="original"><figcaption><strong>Original</strong> <span></span></figcaption>' +
          '<img alt="Original capture"><p role="status" hidden>The original capture could not be loaded.</p></figure>' +
        '<figure data-side="current"><figcaption><strong>Current</strong> <span></span></figcaption>' +
          '<img alt="Current capture" hidden><p role="status"></p></figure>' +
      '</div>';

    var pickers = dialog.querySelectorAll('select');
    var targetPicker = pickers[0];
    var capturePicker = pickers[1];
    targetPicker.parentElement.hidden = targets.length < 2;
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
    var currentToggle = dialog.querySelector('button[data-view="current"]');
    var saveButton = dialog.querySelector('.hunkyard-live-comparison-retain button');
    var roundLink = dialog.querySelector('.hunkyard-live-comparison-retain a');
    var saveStatus = dialog.querySelector('.hunkyard-live-comparison-retain span');
    var capture;
    var currentURL;
    var currentShot;

    function clearCapture() {
      if (capture) capture.abort();
      if (currentURL) URL.revokeObjectURL(currentURL);
      currentURL = null;
      currentShot = null;
      currentImage.removeAttribute('src');
      currentImage.hidden = true;
    }

    function updateCapturePicker(selectedId) {
      var target = targets[Number(targetPicker.value)];
      var history = captures.filter(function (entry) { return (entry.target_id || '') === target.id; });
      capturePicker.replaceChildren();
      if (!target.historical) capturePicker.add(new Option('Current page', ''));
      history.slice().reverse().forEach(function (entry) {
        capturePicker.add(new Option('Round ' + entry.round, entry.id));
      });
      capturePicker.parentElement.hidden = history.length === 0;
      if (selectedId) capturePicker.value = selectedId;
      showTarget();
    }

    async function showTarget() {
      clearCapture();
      var target = targets[Number(targetPicker.value)];
      var retained = captures.find(function (entry) { return entry.id === capturePicker.value; });
      dialog.dataset.captureId = retained ? retained.id : '';
      current.querySelector('strong').textContent = currentToggle.textContent = retained ? 'Captured' : 'Current';
      currentImage.alt = retained ? 'Retained capture' : 'Current capture';
      var shot = retained ? retained.original : target.pin_screenshot;
      var viewport = shot.viewport || {};
      var hasViewport = Number.isInteger(viewport.width) && Number.isInteger(viewport.height) &&
        viewport.width > 0 && viewport.height > 0 && viewport.width <= 8192 && viewport.height <= 8192;
      var dimensions = hasViewport ? viewport.width + ' × ' + viewport.height : 'Viewport unknown';
      original.querySelector('figcaption span').textContent = dimensions;
      original.querySelector('p').hidden = true;
      originalImage.hidden = false;
      originalImage.src = '/api/attachments/' + encodeURIComponent(shot.file);
      current.querySelector('figcaption span').textContent = 'Round ' + (retained ? retained.round : routes.round) + ' · ' + dimensions;
      saveButton.hidden = true;
      roundLink.hidden = !retained;
      saveStatus.textContent = '';
      if (retained) {
        roundLink.href = window.hunkyard.live.deeplink.serializePinFragment(pin.id, null, retained.id);
        roundLink.textContent = 'Round ' + retained.round + ' link';
        saveStatus.textContent = chipLabel(retained.dom_anchor) + ' · ' + retained.dom_anchor.pathname +
          (retained.dom_anchor.route_variant || '');
        currentImage.src = '/api/attachments/' + encodeURIComponent(retained.current.file);
        currentImage.hidden = false;
        currentStatus.hidden = true;
        return;
      }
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
      currentShot = result;
      saveButton.hidden = captures.some(function (entry) {
        return (entry.target_id || '') === target.id && entry.round === routes.round;
      });
    }

    saveButton.addEventListener('click', async function () {
      if (!currentShot || saveButton.disabled) return;
      var target = targets[Number(targetPicker.value)];
      var shot = currentShot;
      var form = new FormData();
      form.append('file', new Blob([shot.bytes], { type: 'image/png' }), 'capture.png');
      form.append('capture', JSON.stringify({
        target_id: target.id, original_file: target.pin_screenshot.file, round: routes.round, dom_anchor: target.dom_anchor,
        current: { width: shot.width, height: shot.height, scale: shot.scale, band_offset_y: shot.band_offset_y,
          marker_rect: shot.marker_rect, viewport: shot.viewport },
      }));
      saveButton.disabled = targetPicker.disabled = capturePicker.disabled = true;
      saveStatus.textContent = 'Saving capture…';
      try {
        var retained = await window.hunkyard.shared.fetchJSON('/api/comment/' + encodeURIComponent(pin.id) +
          '/captures?path=' + encodeURIComponent(routes.path), { method: 'POST', body: form });
        captures.push(retained);
        routes.onSaved(retained);
        if (dialog.isConnected) updateCapturePicker(retained.id);
      } catch (error) {
        saveStatus.textContent = error.status === 409 ? 'The target or review round changed. Reopen the comparison.' :
          'The capture could not be saved. Try again.';
      } finally {
        saveButton.disabled = targetPicker.disabled = capturePicker.disabled = false;
      }
    });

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
          option.classList.toggle('active', option === button);
        });
      });
    });
    targetPicker.addEventListener('change', function () { updateCapturePicker(); });
    capturePicker.addEventListener('change', showTarget);
    dialog.addEventListener('close', function () {
      clearCapture();
      dialog.remove();
      if (opener) {
        var button = opener.isConnected ? opener :
          document.querySelector('.hunkyard-live-compare-btn[data-pin-id="' + CSS.escape(pin.id) + '"]');
        if (button) button.focus();
      }
    }, { once: true });
    document.body.appendChild(dialog);
    dialog.showModal();
    if (linkedCapture) targetPicker.value = String(targets.findIndex(function (target) {
      return target.id === (linkedCapture.target_id || '');
    }));
    updateCapturePicker(linkedCapture && linkedCapture.id);
  }

  function openAreaEvidence(pin, opener) {
    if (document.querySelector('.hunkyard-live-comparison')) return;
    var anchor = pin.dom_anchor;
    var bounds = anchor.area.bounds;
    var dialog = document.createElement('dialog');
    dialog.className = 'hunkyard-live-comparison';
    dialog.setAttribute('aria-labelledby', 'liveAreaEvidenceTitle');
    dialog.innerHTML = '<header><h2 id="liveAreaEvidenceTitle">Area evidence</h2>' +
      closeButton() + '</header>' +
      '<figure class="hunkyard-live-area-evidence"><figcaption></figcaption>' +
      '<img alt="Captured review area" hidden><p role="status" hidden>Screenshot unavailable. The selected bounds are shown above.</p></figure>';
    dialog.querySelector('figcaption').textContent =
      bounds.width + ' × ' + bounds.height + ' at (' + bounds.x + ', ' + bounds.y + ') CSS px · ' +
      anchor.viewport_width + ' × ' + anchor.viewport_height + ' viewport';
    var image = dialog.querySelector('img');
    var status = dialog.querySelector('p');
    image.addEventListener('error', function () { image.hidden = true; status.hidden = false; });
    if (pin.pin_screenshot && pin.pin_screenshot.file) {
      image.src = '/api/attachments/' + encodeURIComponent(pin.pin_screenshot.file);
      image.hidden = false;
    } else {
      status.hidden = false;
    }
    dialog.querySelector('button').addEventListener('click', function () { dialog.close(); });
    dialog.addEventListener('click', function (event) {
      if (event.target === dialog) {
        var rect = dialog.getBoundingClientRect();
        if (event.clientX < rect.left || event.clientX >= rect.right ||
            event.clientY < rect.top || event.clientY >= rect.bottom) dialog.close();
      }
    });
    dialog.addEventListener('close', function () {
      dialog.remove();
      if (opener && opener.isConnected) opener.focus();
    }, { once: true });
    document.body.appendChild(dialog);
    dialog.showModal();
  }

  window.hunkyard.live.comparison = { open: open, openAreaEvidence: openAreaEvidence };
})();
