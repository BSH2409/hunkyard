// Deliberately no browser Notification API: hunkyard serves on an ephemeral
// localhost port, so a permission grant never carries over to the next run and
// Notification.permission is effectively always 'default'. Desktop notifications
// are the server's job instead (`notify_on_round_ready`).
'use strict';

function createTabReady(deps) {
  deps = deps || {};
  var documentRef = deps.document || (typeof document !== 'undefined' ? document : null);
  var BADGE_PREFIX = '\u25CF ';
  var baseTitle = deps.baseTitle || (documentRef && documentRef.title) || '';
  var badgeActive = false;

  function setDocumentTitle(nextBase) {
    baseTitle = nextBase;
    if (documentRef) {
      documentRef.title = badgeActive ? BADGE_PREFIX + baseTitle : baseTitle;
    }
  }

  function setTabBadge() {
    if (badgeActive) return;
    badgeActive = true;
    if (documentRef && !documentRef.title.startsWith(BADGE_PREFIX)) {
      documentRef.title = BADGE_PREFIX + baseTitle;
    }
  }

  function clearTabBadge() {
    if (!badgeActive) return;
    badgeActive = false;
    if (documentRef) documentRef.title = baseTitle;
  }

  function visibilityState() {
    return documentRef ? documentRef.visibilityState : 'visible';
  }

  function notifyRoundReady(opts) {
    opts = opts || {};
    if (visibilityState() !== 'hidden' && !opts.force) return { badged: false };
    setTabBadge();
    return { badged: true };
  }

  return {
    setDocumentTitle: setDocumentTitle,
    setTabBadge: setTabBadge,
    clearTabBadge: clearTabBadge,
    notifyRoundReady: notifyRoundReady,
    isBadgeActive: function () { return badgeActive; },
    BADGE_PREFIX: BADGE_PREFIX,
  };
}

var api = { create: createTabReady };

if (typeof window !== 'undefined') {
  window.hunkyard = window.hunkyard || {};
  window.hunkyard.createTabReady = createTabReady;
}
if (typeof module === 'object' && module.exports) module.exports = api;
