'use strict';
(function (root, factory) {
  const api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.reanchorClick = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {
  function armReanchor(ctx, pinId, btnEl) {
    if (ctx.state.reanchorPending) return;
    ctx.state.reanchorPending = pinId;
    if (btnEl) btnEl.disabled = true;
    ctx.state.reanchorBtn = btnEl;
    const setT = ctx.setTimeout || setTimeout;
    ctx.state.reanchorTimeoutId = setT(() => {
      if (ctx.onTimeout) ctx.onTimeout();
      else disarmReanchor(ctx, 'timeout');
    }, 30000);
  }
  function disarmReanchor(ctx, reason) {
    if (ctx.state.reanchorBtn) ctx.state.reanchorBtn.disabled = false;
    if (ctx.state.reanchorTimeoutId) {
      const clearT = ctx.clearTimeout || clearTimeout;
      clearT(ctx.state.reanchorTimeoutId);
    }
    ctx.state.reanchorPending = null;
    ctx.state.reanchorBtn = null;
    ctx.state.reanchorTimeoutId = null;
    if (reason === 'timeout' && typeof ctx.toast === 'function') {
      ctx.toast('Re-anchor cancelled — click the button again to retry.');
    }
  }

  return { armReanchor, disarmReanchor };
});
