'use strict';
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.composer = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {
  // escapeHTML — delegates to the canonical window.hunkyard.shared.escapeHTML.
  var escapeHTML = (typeof window !== 'undefined' && window.hunkyard && window.hunkyard.shared)
    ? window.hunkyard.shared.escapeHTML
    : function (s) { return String(s == null ? '' : s)
        .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;').replace(/'/g, '&#39;'); };

  // chipLabel is the canonical version from hunkyard-comment-card-helpers.js.
  var chipLabel = (typeof window !== 'undefined' && window.hunkyard && window.hunkyard.commentCardHelpers)
    ? window.hunkyard.commentCardHelpers.chipLabel
    : function () { return 'pin'; };

  function matchingOpenThreads(comments, selection) {
    function matches(anchor) {
      return anchor && anchor.pathname === selection.pathname &&
        (!anchor.route_variant || anchor.route_variant === selection.route_variant) &&
        anchor.css_selector === selection.css_selector &&
        (!(anchor.tag_chain && anchor.tag_chain.length) || anchor.tag_chain.join('>') === selection.tag_chain.join('>'));
    }
    return comments.filter(function (comment) {
      return comment && !comment.resolved && (matches(comment.dom_anchor) ||
        (comment.additional_targets || []).some(function (target) { return matches(target.dom_anchor); }));
    }).sort(function (a, b) { return a.pin_number - b.pin_number; });
  }

  function renderComposerHTML(a, editTargets) {
    var unanchored = !a;
    a = a || {};
    var label = escapeHTML(unanchored ? 'Choose a pin location' : chipLabel(a));
    var title = unanchored ? label : 'Comment on <span class="hunkyard-live-composer-target">' + label + '</span>';
    var addTarget = '<button type="button" class="btn btn-sm hunkyard-live-add-target" aria-describedby="liveTargetHint"' +
      (a.area || unanchored ? ' hidden' : '') + '>Add target</button>';
    return [
      '<div class="hunkyard-live-composer' + (editTargets ? '' : ' comment-form') + '" role="dialog" aria-label="' + (editTargets ? 'Edit thread targets' : 'New live pin') + '">',
        '<div class="hunkyard-live-composer-content">',
        (editTargets ? '' : '<div class="comment-form-header">' + title + '</div>'),
        '<div class="hunkyard-live-composer-meta">',
          (editTargets ? '<span class="hunkyard-live-composer-chip">' + label + '</span>' : ''),
          '<div class="hunkyard-live-draft-targets" role="group" aria-label="Additional targets" hidden></div>',
          addTarget,
          '<button type="button" class="btn btn-sm hunkyard-live-composer-parent" hidden>Select parent</button>',
          (editTargets ? '' : '<button type="button" class="btn btn-sm hunkyard-live-link-thread" aria-expanded="false"' +
            (unanchored ? ' hidden' : '') + '>Link thread</button>'),
        '</div>',
        '<div id="liveTargetHint" class="hunkyard-live-target-hint"></div>',
        (editTargets ? '' : '<textarea class="hunkyard-live-composer-body" aria-label="Live comment" placeholder="Leave a review comment... (Ctrl+Enter to submit, Escape to cancel)" rows="4"></textarea>'),
        (editTargets ? '' : '<div class="hunkyard-live-composer-label-note" role="status" hidden>Labels apply to new threads. Clear yours to reply.</div>'),
        '<label class="hunkyard-live-composer-route"' + (a.route_variant ? '' : ' hidden') + '><input type="checkbox"> Save URL query and fragment ' + (editTargets ? 'for new targets' : 'with feedback') + '</label>',
        '<div class="hunkyard-live-composer-shot" role="status" hidden>Screenshot unavailable</div>',
        '<div class="hunkyard-live-composer-thread" hidden>',
          '<div class="hunkyard-live-composer-thread-summary"></div>',
          '<select aria-label="Open thread" hidden></select>',
        '</div>',
        (editTargets ? '' : '<div class="hunkyard-live-composer-thread hunkyard-live-draft-links" hidden>' +
          '<div class="hunkyard-live-draft-targets" role="group" aria-label="Linked threads" hidden></div>' +
          '<select aria-label="Related thread" hidden></select></div>'),
        (editTargets ? '' : '<div class="hunkyard-live-draft-steps"><div data-step-recordings></div>' +
          '<button type="button" class="btn btn-sm" data-record-more>Record steps</button></div>'),
        '<div class="hunkyard-live-composer-error" role="alert" hidden></div>',
        '</div>',
        '<div class="comment-form-actions hunkyard-live-composer-actions">',
          '<button type="button" class="btn btn-sm hunkyard-live-composer-cancel">Cancel</button>',
          '<button type="button" class="btn btn-sm hunkyard-live-composer-reply" hidden>Reply to thread</button>',
          (unanchored ? '<button type="button" class="btn btn-sm" data-recording-target="pin">Choose element</button>' +
            '<button type="button" class="btn btn-sm" data-recording-target="area">Draw area</button>' :
            '<button type="button" class="btn btn-sm btn-primary hunkyard-live-composer-save">' + (editTargets ? 'Save targets' : 'Comment') + '</button>'),
        '</div>',
      '</div>',
    ].join('');
  }
  function renderStepRecording(steps, number) {
    var details = document.createElement('details');
    var summary = document.createElement('summary');
    summary.textContent = number ? 'Recording ' + number + ' · ' + steps.length + (steps.length === 1 ? ' step' : ' steps') : 'Recorded steps';
    var list = document.createElement('ol');
    steps.forEach(function (step) {
      var item = document.createElement('li');
      item.textContent = step.action + ' · ' + (step.label || step.target);
      list.appendChild(item);
    });
    details.append(summary, list);
    return details;
  }

  return { renderComposerHTML, renderStepRecording, escapeHTML, chipLabel, matchingOpenThreads };
});
