// Depends on no other window.hunkyard namespace.
(function () {
  'use strict';

  function createReloader(run) {
    var current = null;
    var currentKey = null;
    var controller = null;

    function waitLatest() {
      var p = current;
      return p.then(function () {
        return p === current ? undefined : waitLatest();
      }, function (err) {
        if (p !== current) return waitLatest();
        throw err;
      });
    }

    function start(key) {
      if (current && key === currentKey) return waitLatest();
      if (controller) controller.abort();
      var mine = new AbortController();
      controller = mine;
      currentKey = key;
      var run$ = Promise.resolve().then(function () { return run(mine.signal, key); }).catch(function (err) {
        if (!mine.signal.aborted) throw err;
      });
      current = run$.then(function () {
        if (controller === mine) { controller = null; currentKey = null; }
      }, function (err) {
        if (controller === mine) { controller = null; currentKey = null; }
        throw err;
      });
      return waitLatest();
    }

    function busy() { return !!controller; }

    function whenIdle() {
      if (!controller || !current) return Promise.resolve();
      return waitLatest().catch(function () {});
    }

    return { start: start, busy: busy, whenIdle: whenIdle };
  }

  var api = { createReloader: createReloader };
  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.reload = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
