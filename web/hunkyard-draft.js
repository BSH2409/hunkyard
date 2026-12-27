(function () {
  'use strict';

  var DEBOUNCE_MS = 500;
  var MAX_AGE_MS = 24 * 60 * 60 * 1000;
  var NEIGHBOURS = 3;
  var timers = {};
  // localStorage is per host and port, and reviews reuse ports: drafts are
  // kept under the review's session key so one review never restores or
  // deletes another's.
  var scope = '';

  function setScope(reviewKey) {
    scope = reviewKey || '';
  }

  function keyPrefix() {
    return 'hunkyard-draft-' + (scope ? scope + ':' : '');
  }

  function storageKey(formKey) {
    return keyPrefix() + formKey;
  }

  function saveDraft(formKey, data) {
    if (timers[formKey]) clearTimeout(timers[formKey]);
    timers[formKey] = setTimeout(function () {
      try {
        localStorage.setItem(storageKey(formKey), JSON.stringify(data));
      } catch (e) {}
      delete timers[formKey];
    }, DEBOUNCE_MS);
  }

  function saveDraftImmediate(formKey, data) {
    if (timers[formKey]) {
      clearTimeout(timers[formKey]);
      delete timers[formKey];
    }
    try {
      localStorage.setItem(storageKey(formKey), JSON.stringify(data));
    } catch (e) {}
  }

  function loadDraft(formKey) {
    try {
      var raw = localStorage.getItem(storageKey(formKey));
      return raw ? JSON.parse(raw) : null;
    } catch (e) {
      return null;
    }
  }

  function clearDraft(formKey) {
    if (timers[formKey]) {
      clearTimeout(timers[formKey]);
      delete timers[formKey];
    }
    try {
      localStorage.removeItem(storageKey(formKey));
    } catch (e) {}
  }

  // storedDrafts lists this review's drafts and removes the expired and
  // unreadable ones.
  function storedDrafts() {
    var prefix = keyPrefix();
    var keys = [];
    for (var i = 0; i < localStorage.length; i++) {
      var key = localStorage.key(i);
      if (key && key.startsWith(prefix)) keys.push(key);
    }
    return keys.map(function (key) {
      var formKey = key.slice(prefix.length);
      return { formKey: formKey, data: loadDraft(formKey) };
    }).filter(function (draft) {
      if (draft.data && Date.now() - draft.data.savedAt <= MAX_AGE_MS) return true;
      clearDraft(draft.formKey);
      return false;
    });
  }

  // linesAround is the text of a line range with its neighbours, kept with a
  // draft so followLines can find the range in a later version of the file.
  function linesAround(content, startLine, endLine) {
    var first = Math.max(0, startLine - 1 - NEIGHBOURS);
    return { offset: startLine - 1 - first, lines: content.split('\n').slice(first, endLine + NEIGHBOURS) };
  }

  // followLines is where the range sits in content: where most of its lines
  // and neighbours match, the nearest such place on a tie. Blank lines match
  // anywhere, so they do not count.
  function followLines(around, startLine, endLine, content) {
    var lines = content.split('\n');
    var best = { matches: 0, start: startLine };
    for (var start = 1; around && start <= lines.length; start++) {
      var matches = around.lines.filter(function (text, i) {
        return text.trim() && text === lines[start - 1 - around.offset + i];
      }).length;
      var nearer = Math.abs(start - startLine) < Math.abs(best.start - startLine);
      if (matches > best.matches || (matches && matches === best.matches && nearer)) best = { matches: matches, start: start };
    }
    var first = Math.min(best.start, lines.length);
    return { startLine: first, endLine: Math.min(first + endLine - startLine, lines.length) };
  }

  function flushAll() {
    var keys = Object.keys(timers);
    for (var i = 0; i < keys.length; i++) {
      var formKey = keys[i];
      clearTimeout(timers[formKey]);
      delete timers[formKey];
    }
  }

  var api = {
    saveDraft: saveDraft,
    saveDraftImmediate: saveDraftImmediate,
    loadDraft: loadDraft,
    clearDraft: clearDraft,
    flushAll: flushAll,
    setScope: setScope,
    keyPrefix: keyPrefix,
    storedDrafts: storedDrafts,
    linesAround: linesAround,
    followLines: followLines,
  };

  window.hunkyard = window.hunkyard || {};
  window.hunkyard.draft = api;

  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
