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
    var label = chipLabel(a);
    var addTarget = '<button type="button" class="btn btn-sm hunkyard-live-add-target" aria-describedby="liveTargetHint"' +
      (a.area ? ' hidden' : '') + '>Add target</button>';
    return [
      '<div class="hunkyard-live-composer" role="dialog" aria-label="' + (editTargets ? 'Edit thread targets' : 'New live pin') + '">',
        '<div class="hunkyard-live-composer-meta">',
          '<span class="hunkyard-live-composer-chip">' + escapeHTML(label) + '</span>',
          (editTargets ? addTarget : ''),
          '<div class="hunkyard-live-draft-targets" role="group" aria-label="Additional targets" hidden></div>',
          (editTargets ? '' : addTarget),
          '<button type="button" class="btn btn-sm hunkyard-live-composer-parent" hidden>Select parent</button>',
          (editTargets ? '' : '<button type="button" class="btn btn-sm hunkyard-live-link-thread" aria-expanded="false">Link thread</button>'),
        '</div>',
        '<div id="liveTargetHint" class="hunkyard-live-target-hint"></div>',
        (editTargets ? '' : '<textarea class="hunkyard-live-composer-body" aria-label="Live comment" placeholder="Leave a live comment… (Ctrl+Enter to submit, Escape to cancel)" rows="4"></textarea>'),
        '<label class="hunkyard-live-composer-route"' + (a.route_variant ? '' : ' hidden') + '><input type="checkbox"> Save URL query and fragment ' + (editTargets ? 'for new targets' : 'with feedback') + '</label>',
        '<div class="hunkyard-live-composer-shot" role="status" hidden>Screenshot unavailable</div>',
        '<div class="hunkyard-live-composer-thread" hidden>',
          '<div class="hunkyard-live-composer-thread-summary"></div>',
          '<select aria-label="Open thread" hidden></select>',
        '</div>',
        (editTargets ? '' : '<div class="hunkyard-live-composer-thread hunkyard-live-draft-links" hidden>' +
          '<div class="hunkyard-live-draft-targets" role="group" aria-label="Linked threads" hidden></div>' +
          '<select aria-label="Related thread" hidden></select></div>'),
        (editTargets ? '' : '<div class="hunkyard-live-draft-steps" hidden><span></span>' +
          '<button type="button" class="btn btn-sm" data-review-steps>Review recorded steps</button>' +
          '<button type="button" class="btn btn-sm" data-remove-steps aria-label="Remove recorded steps">Remove</button></div>'),
        '<div class="hunkyard-live-composer-error" role="alert" hidden></div>',
        '<div class="hunkyard-live-composer-actions">',
          '<button type="button" class="btn btn-sm hunkyard-live-composer-cancel">Cancel</button>',
          '<button type="button" class="btn btn-sm hunkyard-live-composer-reply" hidden>Reply to thread</button>',
          '<button type="button" class="btn btn-sm btn-primary hunkyard-live-composer-save">' + (editTargets ? 'Save targets' : 'Comment') + '</button>',
        '</div>',
      '</div>',
    ].join('');
  }
  return { renderComposerHTML, escapeHTML, chipLabel, matchingOpenThreads };
});
