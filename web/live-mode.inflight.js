(function (root, factory) {
  'use strict';
  var api = factory();
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = api;
  }
  if (typeof window !== 'undefined') {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.live = root.hunkyard.live || {};
    root.hunkyard.live.inflight = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {
  'use strict';

  function makeInFlightSet() {
    var s = new Set();
    return {
      has: function (id) { return s.has(id); },
      add: function (id) { s.add(id); },
      delete: function (id) { s.delete(id); },
      size: function () { return s.size; },
      run: async function (id, fn) {
        if (s.has(id)) return undefined;
        s.add(id);
        try { return await fn(); }
        finally { s.delete(id); }
      },
    };
  }

  function makeInFlightFlag() {
    var busy = false;
    return {
      busy: function () { return busy; },
      set: function () { busy = true; },
      clear: function () { busy = false; },
      run: async function (fn) {
        if (busy) return undefined;
        busy = true;
        try { return await fn(); }
        finally { busy = false; }
      },
    };
  }

  return {
    makeInFlightSet: makeInFlightSet,
    makeInFlightFlag: makeInFlightFlag,
  };
});
