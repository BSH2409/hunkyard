(function () {
  'use strict';
  var dialog = document.getElementById('publishReviewDialog');
  if (!dialog) return;
  var form = dialog.querySelector('form');
  var summary = document.getElementById('publishSummary');
  var submit = document.getElementById('publishReviewSubmit');
  var checklistSection = document.getElementById('publishChecklist');
  var checklistHeading = document.getElementById('publishChecklistHeading');
  var checklistItems = document.getElementById('publishChecklistItems');
  var checklistStale = document.getElementById('publishChecklistStale');
  var pending = null;
  var request = null;
  var fingerprint = '';
  // crypto.randomUUID exists only on secure origins (localhost, HTTPS); a
  // review opened on a LAN or container address builds a v4 UUID itself.
  function newRequestID() {
    if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
    var b = crypto.getRandomValues(new Uint8Array(16));
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    var hex = Array.prototype.map.call(b, function (x) { return (x + 0x100).toString(16).slice(1); }).join('');
    return hex.slice(0, 8) + '-' + hex.slice(8, 12) + '-' + hex.slice(12, 16) + '-' + hex.slice(16, 20) + '-' + hex.slice(20);
  }
  function checklistProgress(context) {
    var value = context && context.review_checklist;
    if (!value || typeof value !== 'object') return null;
    return {
      round: value.round,
      revision: value.revision,
      reviewed_ids: Array.isArray(value.reviewed_ids) ? value.reviewed_ids.slice() : [],
    };
  }
  function sameChecklistProgress(left, right) {
    return JSON.stringify(left) === JSON.stringify(right);
  }
  // Lists what is left to review. Opening an item leaves the dialog for its
  // page; the summary and the decision stay for the next time it opens.
  function showOpenChecklist(progress, leave) {
    if (!checklistSection || !checklistItems) return;
    while (checklistItems.firstChild) checklistItems.removeChild(checklistItems.firstChild);
    var items = progress && Array.isArray(progress.open_items) ? progress.open_items : [];
    checklistSection.hidden = items.length === 0;
    if (!items.length) return;
    checklistHeading.textContent = 'Checklist: ' + items.length + ' of ' + (items.length + progress.reviewed_ids.length) + ' not reviewed';
    items.forEach(function (item) {
      var row = document.createElement('li');
      row.value = item.number;
      var title = document.createElement(item.href ? 'a' : 'span');
      title.textContent = item.title;
      if (item.href) {
        title.href = item.href;
        title.addEventListener('click', function (event) {
          event.preventDefault();
          leave();
          item.open();
        });
      }
      row.appendChild(title);
      checklistItems.appendChild(row);
    });
  }
  window.hunkyardReview = {
    newRequestID: newRequestID,
    prepare: function (publicationKey) {
      if (pending) return pending;
      pending = (async function () {
      if (window.hunkyardSkills) await window.hunkyardSkills.render(document.getElementById('publishSkills'), window.fetch.bind(window));
      var contextAtOpen = typeof publicationKey === 'function' ? publicationKey() : null;
      var checklistAtOpen = checklistProgress(contextAtOpen);
      return new Promise(function (resolve) {
        function close(value) {
          form.removeEventListener('submit', publish);
          document.getElementById('publishReviewCancel').removeEventListener('click', cancel);
          window.hunkyard.shared.closeModal(dialog);
          pending = null;
          resolve(value);
        }
        function cancel() { close(false); }
        showOpenChecklist(contextAtOpen && contextAtOpen.review_checklist, cancel);
        function publish(event) {
          event.preventDefault();
          var value = { disposition: new FormData(form).get('disposition'), summary: summary.value, skill_ids: window.hunkyardSkills ? window.hunkyardSkills.selection(document.getElementById('publishSkills')) : [] };
          var context = typeof publicationKey === 'function' ? publicationKey() : null;
          var currentChecklist = checklistProgress(context);
          if (!sameChecklistProgress(checklistAtOpen, currentChecklist)) {
            if (checklistStale) {
              checklistStale.textContent = 'Checklist changed. Review the updated list and submit again.';
              checklistStale.hidden = false;
            }
            submit.disabled = true;
            return;
          }
          if (currentChecklist) value.review_checklist = currentChecklist;
          if (context && context.displayed_files) value.displayed_files = context.displayed_files;
          var nextFingerprint = JSON.stringify([value, context]);
          if (!request || fingerprint !== nextFingerprint) {
            request = newRequestID();
            fingerprint = nextFingerprint;
          }
          value.request_id = request;
          close(value);
        }
        form.addEventListener('submit', publish);
        document.getElementById('publishReviewCancel').addEventListener('click', cancel);
        submit.disabled = false;
        if (checklistStale) {
          checklistStale.hidden = true;
          checklistStale.textContent = '';
        }
        var blockingComments = typeof window.hunkyardOpenBlockingComments === 'function' ? window.hunkyardOpenBlockingComments() : 0;
        var blockingDecisions = typeof window.hunkyardOpenBlockingDecisions === 'function' ? window.hunkyardOpenBlockingDecisions() : 0;
        var blocking = blockingComments + blockingDecisions;
        var approve = form.querySelector('input[name="disposition"][value="approve"]');
        var approveHint = document.getElementById('publishApproveBlocked');
        if (approve) {
          approve.disabled = blocking > 0;
          if (approve.disabled && approve.checked) form.querySelector('input[name="disposition"][value="comment"]').checked = true;
        }
        if (approveHint) {
          approveHint.hidden = blocking === 0;
          var reasons = [];
          if (blockingComments) reasons.push(blockingComments === 1 ? '1 blocking comment is unresolved.' : blockingComments + ' blocking comments are unresolved.');
          if (blockingDecisions) reasons.push(blockingDecisions === 1 ? '1 blocking decision is unanswered.' : blockingDecisions + ' blocking decisions are unanswered.');
          approveHint.textContent = reasons.join(' ');
        }
        window.hunkyard.shared.openModal(dialog, { focus: summary, onCancel: cancel });
      });
      }()).catch(function (error) { pending = null; throw error; });
      return pending;
    },
    published: function () { request = null; fingerprint = ''; summary.value = ''; },
  };
}());
