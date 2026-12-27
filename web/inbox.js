// Review inbox page (/inbox): every running and paused review on this
// machine, refreshed every few seconds. Reads /api/inbox; resumes a paused
// review with POST /api/inbox/resume.
(function () {
  'use strict';

  var STATES = {
    waiting_for_reviewer: 'Waiting for you',
    agent_working: 'Agent working',
    paused: 'Paused',
    unreachable: 'Not answering',
  };

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  var RESUMING = '<span class="spinner" aria-hidden="true"></span>Resuming…';

  function rowHTML(e, resuming) {
    var action = e.state === 'paused'
      ? '<button type="button" class="btn btn-sm" data-inbox-resume="' + esc(e.key) + '"' +
        (resuming && resuming.has(e.key) ? ' disabled>' + RESUMING : '>Resume') + '</button>'
      : (e.url ? '<a class="btn btn-sm" href="' + esc(e.url) + '" target="_blank" rel="noopener">Open</a>' : '');
    return '<li class="inbox-row inbox-row--' + esc(e.state) + '">' +
      '<span class="inbox-state">' + esc(STATES[e.state] || e.state) + '</span>' +
      '<span class="inbox-main"><span class="inbox-label" title="' + esc(e.label) + '">' + esc(e.label) + '</span>' +
      '<span class="inbox-meta">' + esc(e.repository || e.cwd || '') + ' · round ' + (e.round || 0) + ' · ' + (e.unresolved || 0) + ' open</span></span>' +
      action + '</li>';
  }

  function listHTML(entries, resuming) {
    if (!entries || !entries.length) return '<p class="inbox-empty">No reviews are running or paused.</p>';
    return '<ul class="inbox-list">' + entries.map(function (e) { return rowHTML(e, resuming); }).join('') + '</ul>';
  }

  function summary(entries) {
    var counts = {};
    (entries || []).forEach(function (e) { counts[e.state] = (counts[e.state] || 0) + 1; });
    var parts = [];
    if (counts.waiting_for_reviewer) parts.push(counts.waiting_for_reviewer + ' waiting for you');
    if (counts.agent_working) parts.push(counts.agent_working + ' with agent working');
    if (counts.paused) parts.push(counts.paused + ' paused');
    if (counts.unreachable) parts.push(counts.unreachable + ' not answering');
    return parts.join(' · ');
  }

  // start renders into root and polls; it returns a stop function.
  function start(root, intervalMs) {
    var list = root.querySelector('#inboxList');
    var status = root.querySelector('#inboxSummary');
    var alert = root.querySelector('#inboxError');
    var inFlight = null;
    var entries = null;
    var rendered = '';
    var resuming = new Set();
    var loadError = '';
    var resumeError = '';

    function showError() {
      var message = resumeError || loadError;
      if (alert.textContent !== message) alert.textContent = message;
      alert.hidden = !message;
    }

    // Writes the list only when it changed, so focus stays put between polls.
    function render() {
      var html = listHTML(entries, resuming);
      if (html === rendered) return;
      var active = list.contains(document.activeElement) ? document.activeElement : null;
      var focused = active && (active.getAttribute('data-inbox-resume') || active.getAttribute('href'));
      list.innerHTML = rendered = html;
      if (focused) {
        var next = Array.prototype.find.call(list.querySelectorAll('[data-inbox-resume], a[href]'), function (node) {
          return (node.getAttribute('data-inbox-resume') || node.getAttribute('href')) === focused;
        });
        if (next) next.focus();
      }
    }

    function refresh() {
      if (inFlight) return inFlight;
      inFlight = fetch('/api/inbox').then(function (res) {
        if (!res.ok) throw new Error('Server returned ' + res.status);
        return res.json();
      }).then(function (body) {
        entries = body;
        loadError = '';
        render();
        status.textContent = summary(entries);
        showError();
      }).catch(function () {
        loadError = 'Could not load the inbox.';
        if (!entries) list.innerHTML = '';
        showError();
      }).finally(function () { inFlight = null; });
      return inFlight;
    }
    list.addEventListener('click', function (event) {
      var button = event.target.closest('[data-inbox-resume]');
      if (!button) return;
      var key = button.getAttribute('data-inbox-resume');
      resuming.add(key);
      resumeError = '';
      showError();
      if (entries) render();
      fetch('/api/inbox/resume', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ key: key }) })
        .then(function (res) {
          if (!res.ok) return res.text().then(function (text) { throw new Error(text || res.statusText); });
          return refresh();
        })
        .catch(function (err) {
          resumeError = 'Could not resume: ' + err.message;
          showError();
        })
        .finally(function () {
          resuming.delete(key);
          if (entries) render();
        });
    });
    refresh();
    var timer = setInterval(function () { if (!document.hidden) refresh(); }, intervalMs || 5000);
    return function () { clearInterval(timer); };
  }

  var api = { listHTML: listHTML, summary: summary, start: start };
  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.inbox = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
