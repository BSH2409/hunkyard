(function () {
  'use strict';

  function linePrefix(type) {
    if (type === 'add') return '+';
    if (type === 'del') return '-';
    return ' ';
  }

  function hunkRange(start, count) {
    // git omits ",count" when it is 1; start is 0 for an empty side.
    return count === 1 ? String(start) : start + ',' + count;
  }

  function isNewFileStatus(status) {
    return status === 'added' || status === 'untracked';
  }

  function pierreSide(side) {
    return side === 'old' ? 'deletions' : 'additions';
  }

  // Pierre drops annotations on a side it does not render.
  function fileLevelSide(status) {
    return isNewFileStatus(status) ? 'additions' : 'deletions';
  }

  function hunksToPatch(file) {
    var path = file.path;
    var oldPath = file.old_path || file.oldPath || path;
    var status = file.status;
    var isNew = isNewFileStatus(status);
    var isDeleted = status === 'deleted' || status === 'removed';
    var out = ['diff --git a/' + oldPath + ' b/' + path];
    if (isNew) out.push('new file mode 100644');
    if (isDeleted) out.push('deleted file mode 100644');
    if (oldPath !== path) {
      out.push('rename from ' + oldPath);
      out.push('rename to ' + path);
    }
    out.push('--- ' + (isNew ? '/dev/null' : 'a/' + oldPath));
    out.push('+++ ' + (isDeleted ? '/dev/null' : 'b/' + path));
    var hunks = file.diffHunks || [];
    for (var i = 0; i < hunks.length; i++) {
      var h = hunks[i];
      var header = '@@ -' + hunkRange(h.OldStart, h.OldCount) + ' +' + hunkRange(h.NewStart, h.NewCount) + ' @@';
      var context = (h.Header || '').replace(/^@@[^@]*@@\s?/, '');
      out.push(context ? header + ' ' + context : header);
      var lines = h.Lines || [];
      for (var j = 0; j < lines.length; j++) {
        out.push(linePrefix(lines[j].Type) + lines[j].Content);
        if (lines[j].NoFinalNewline) out.push('\\ No newline at end of file');
      }
    }
    return out.join('\n') + '\n';
  }

  function reconstructOldContent(newContent, hunks) {
    if (typeof newContent !== 'string') return null;
    var trailingNewline = newContent.length === 0 || newContent.endsWith('\n');
    var markedEnding = false, oldMissingNewline = false;
    (hunks || []).forEach(function(h) { (h.Lines || []).forEach(function(line) {
      if (!line.NoFinalNewline) return;
      markedEnding = true;
      if (line.Type === 'del' || line.Type === 'context') oldMissingNewline = true;
    }); });
    if (markedEnding) trailingNewline = !oldMissingNewline;
    var newLines = newContent.length === 0 ? [] : newContent.replace(/\n$/, '').split('\n');
    var oldLines = [];
    var cursor = 1;
    for (var i = 0; i < (hunks || []).length; i++) {
      var h = hunks[i];
      var hunkNewStart = h.NewCount === 0 ? h.NewStart + 1 : h.NewStart;
      if (hunkNewStart < cursor || hunkNewStart - 1 > newLines.length) return null;
      for (; cursor < hunkNewStart; cursor++) oldLines.push(newLines[cursor - 1]);
      var lines = h.Lines || [];
      for (var j = 0; j < lines.length; j++) {
        var line = lines[j];
        if (line.Type === 'add' || line.Type === 'context') {
          if (newLines[cursor - 1] !== line.Content) return null;
          cursor++;
        }
        if (line.Type === 'del' || line.Type === 'context') oldLines.push(line.Content);
      }
    }
    for (; cursor <= newLines.length; cursor++) oldLines.push(newLines[cursor - 1]);
    if (oldLines.length === 0) return '';
    return oldLines.join('\n') + (trailingNewline ? '\n' : '');
  }

  // Extensions Pierre's filename detection leaves as plain text that Hunkyard
  // highlighted before (see docs/frontend-js.md, "Language coverage").
  var LANGUAGE_OVERRIDES = {
    heex: 'html',
    leex: 'html',
    svg: 'xml',
    gradle: 'groovy',
  };

  function languageOverride(path) {
    var base = String(path || '').split('/').pop().toLowerCase();
    var dot = base.lastIndexOf('.');
    return dot > 0 ? LANGUAGE_OVERRIDES[base.slice(dot + 1)] || null : null;
  }

  function buildFileContents(P, file, cacheKey) {
    var contents = { name: file.path, contents: file.content || '', cacheKey: cacheKey };
    var lang = languageOverride(file.path);
    return lang ? P.setLanguageOverride(contents, lang) : contents;
  }

  // If the content and hunks disagree (file changed after the diff was computed) it
  // falls back to the patch alone, where context expansion is unavailable.
  function buildFileDiff(P, file, hunks, cacheKey) {
    var model = { path: file.path, old_path: file.oldPath || file.old_path, status: file.status, diffHunks: hunks };
    var patch = hunksToPatch(model);
    var newContent = file.content || '';
    var oldContent = reconstructOldContent(newContent, hunks);
    var diff = oldContent === null
      ? P.processFile(patch, { cacheKey: cacheKey })
      : P.processFile(patch, {
        cacheKey: cacheKey,
        oldFile: { name: model.old_path || file.path, contents: oldContent },
        newFile: { name: file.path, contents: newContent },
      });
    var lang = languageOverride(file.path);
    return lang ? P.setLanguageOverride(diff, lang) : diff;
  }

  // shortcut: large stubs underestimate height until hydration, use an explicit height when Pierre supports it.
  function placeholderLineCount(file) {
    var changed = (file.additions || 0) + (file.deletions || 0);
    return Math.min(512, Math.max(1, changed) + 1);
  }

  // File-level comments use lineNumber 0 (Pierre renders those above the first hunk)
  // on fileSide: 'deletions' puts them on the left of a split diff, but a view with
  // no old side (new file, source, document) drops them there, so it defaults to
  // 'additions'.
  function annotationForComment(comment, fileSide) {
    if (comment.scope === 'file') {
      return { side: fileSide || 'additions', lineNumber: 0, metadata: { kind: 'thread', id: comment.id } };
    }
    return {
      side: pierreSide(comment.side),
      lineNumber: comment.end_line,
      metadata: { kind: 'thread', id: comment.id },
    };
  }

  function annotationForForm(form, fileSide) {
    if (form.scope === 'file') {
      return { side: fileSide || 'additions', lineNumber: 0, metadata: { kind: 'form', id: form.formKey } };
    }
    return {
      side: pierreSide(form.side),
      lineNumber: form.endLine,
      metadata: { kind: 'form', id: form.formKey },
    };
  }

  // Old and new line numbers are separate numbering schemes, so a range that starts
  // on one side and ends on the other keeps only the line it ends on.
  function formRangeFromSelection(range) {
    if (!range) return null;
    var endSide = range.endSide || range.side;
    var side = endSide === 'deletions' ? 'old' : '';
    if (range.side && range.side !== endSide) return { startLine: range.end, endLine: range.end, side: side };
    var start = Math.min(range.start, range.end);
    var end = Math.max(range.start, range.end);
    return { startLine: start, endLine: end, side: side };
  }

  function navRowsForHunks(hunks, style) {
    var rows = [];
    for (var i = 0; i < (hunks || []).length; i++) {
      var lines = hunks[i].Lines || [];
      var dels = [];
      var adds = [];
      var flush = function() {
        if (style === 'split') {
          var n = Math.max(dels.length, adds.length);
          for (var k = 0; k < n; k++) {
            if (adds[k]) rows.push({ line: adds[k].NewNum, side: '' });
            else rows.push({ line: dels[k].OldNum, side: 'old' });
          }
        } else {
          dels.forEach(function(d) { rows.push({ line: d.OldNum, side: 'old' }); });
          adds.forEach(function(a) { rows.push({ line: a.NewNum, side: '' }); });
        }
        dels = [];
        adds = [];
      };
      for (var j = 0; j < lines.length; j++) {
        var line = lines[j];
        if (line.Type === 'del') { if (adds.length) flush(); dels.push(line); continue; }
        if (line.Type === 'add') { adds.push(line); continue; }
        flush();
        rows.push({ line: line.NewNum, side: '' });
      }
      flush();
    }
    return rows;
  }

  var THEME = { dark: 'github-dark-default', light: 'github-light-default' };

  function baseOptions(themeType, diffStyle) {
    return {
      theme: THEME,
      themeType: themeType,
      diffStyle: diffStyle,
      lineDiffType: 'word-alt',
      expansionLineCount: 20,
      enableGutterUtility: true,
      lineHoverHighlight: 'number',
    };
  }

  function displayOptions(getSetting) {
    var granularity = getSetting('inlineDiff', 'word-alt');
    var indicators = getSetting('changeIndicators', 'classic');
    return {
      overflow: getSetting('codeOverflow', 'scroll') === 'wrap' ? 'wrap' : 'scroll',
      hunkSeparators: 'line-info',
      lineDiffType: ['word-alt', 'word', 'char', 'none'].indexOf(granularity) >= 0 ? granularity : 'word-alt',
      diffIndicators: ['classic', 'bars', 'none'].indexOf(indicators) >= 0 ? indicators : 'classic',
      expandUnchanged: getSetting('unchangedContext', 'collapsed') === 'expanded',
      disableLineNumbers: getSetting('lineNumbers', 'on') === 'off',
    };
  }

  function themeTypeFor(setting) {
    return setting === 'light' || setting === 'dark' ? setting : 'system';
  }

  var api = {
    THEME: THEME,
    baseOptions: baseOptions,
    displayOptions: displayOptions,
    hunksToPatch: hunksToPatch,
    reconstructOldContent: reconstructOldContent,
    placeholderLineCount: placeholderLineCount,
    annotationForComment: annotationForComment,
    annotationForForm: annotationForForm,
    pierreSide: pierreSide,
    fileLevelSide: fileLevelSide,
    formRangeFromSelection: formRangeFromSelection,
    themeTypeFor: themeTypeFor,
    navRowsForHunks: navRowsForHunks,
    buildFileDiff: buildFileDiff,
    buildFileContents: buildFileContents,
  };

  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.pierreAdapter = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
