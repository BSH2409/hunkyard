// Same pattern types as hunkyard's Go `ignore_patterns`.
// No dependencies on other hunkyard modules.

(function () {
  'use strict';

  function escapeRegExp(s) {
    return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }

  function segmentToRegExp(segment) {
    var out = '';
    for (var i = 0; i < segment.length; i++) {
      var ch = segment[i];
      if (ch === '*') {
        out += '[^/]*';
      } else {
        out += escapeRegExp(ch);
      }
    }
    return out;
  }

  function basename(path) {
    var idx = path.lastIndexOf('/');
    return idx === -1 ? path : path.slice(idx + 1);
  }

  function matchOne(filePath, pattern) {
    if (!pattern || !filePath) return false;

    if (pattern.charAt(pattern.length - 1) === '/') {
      var prefix = pattern;
      // Anchor to start OR a "/" boundary to be gitignore-ish.
      if (filePath.indexOf(prefix) === 0) return true;
      return filePath.indexOf('/' + prefix) !== -1;
    }

    if (pattern.indexOf('/') !== -1) {
      var parts = pattern.split('/').map(segmentToRegExp);
      var re = new RegExp('^' + parts.join('/') + '$');
      return re.test(filePath);
    }

    if (pattern.indexOf('*') !== -1) {
      var bre = new RegExp('^' + segmentToRegExp(pattern) + '$');
      return bre.test(basename(filePath));
    }

    return filePath === pattern || basename(filePath) === pattern;
  }

  function matchAny(filePath, patterns) {
    if (!patterns || !patterns.length) return false;
    for (var i = 0; i < patterns.length; i++) {
      if (matchOne(filePath, patterns[i])) return true;
    }
    return false;
  }

  var api = {
    matchOne: matchOne,
    matchAny: matchAny,
  };

  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.globMatch = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
