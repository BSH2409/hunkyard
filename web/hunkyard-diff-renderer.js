(function () {
  'use strict';

  var DiffMatchPatch = (typeof window !== 'undefined') ? window.DiffMatchPatch : null;

  // Only counts word tokens: single punctuation characters are structural noise
  // that inflates similarity between unrelated JSON/code lines.
  function lineSimilarity(a, b) {
    if (a === b) return 1;
    if (!a || !b) return 0;
    var tokA = a.match(/\w+/g) || [];
    var tokB = b.match(/\w+/g) || [];
    if (tokA.length === 0 && tokB.length === 0) return 1;
    if (tokA.length === 0 || tokB.length === 0) return 0;
    var counts = {};
    for (var i = 0; i < tokA.length; i++) {
      counts[tokA[i]] = (counts[tokA[i]] || 0) + 1;
    }
    var common = 0;
    for (var i = 0; i < tokB.length; i++) {
      if (counts[tokB[i]] > 0) {
        common++;
        counts[tokB[i]]--;
      }
    }
    return (2 * common) / (tokA.length + tokB.length);
  }

  function bestWordDiffPairing(delTexts, addTexts) {
    var delCount = delTexts.length;
    var addCount = addTexts.length;
    var pairCount = Math.min(delCount, addCount);
    if (pairCount === 0) return [];
    // Large blocks are code rewrites, not line edits — skip word-diff entirely.
    // This matches GitHub's behavior of not highlighting large del/add blocks.
    if (delCount + addCount > 8) return [];
    if (delCount === 1 && addCount === 1) {
      return lineSimilarity(delTexts[0], addTexts[0]) >= 0.4 ? [[0, 0]] : [];
    }
    var candidates = [];
    for (var d = 0; d < delCount; d++) {
      for (var a = 0; a < addCount; a++) {
        candidates.push({ d: d, a: a, score: lineSimilarity(delTexts[d], addTexts[a]) });
      }
    }
    candidates.sort(function(x, y) { return y.score - x.score; });
    var usedDels = {};
    var usedAdds = {};
    var pairs = [];
    for (var i = 0; i < candidates.length; i++) {
      var c = candidates[i];
      if (usedDels[c.d] || usedAdds[c.a]) continue;
      if (c.score < 0.4) break;
      pairs.push([c.d, c.a]);
      usedDels[c.d] = true;
      usedAdds[c.a] = true;
      if (pairs.length === pairCount) break;
    }
    return pairs;
  }

  function wordDiff(oldLine, newLine) {
    if (oldLine.length > 500 || newLine.length > 500) return null;
    if (oldLine.length > 200 && !oldLine.includes(' ')) return null;
    if (newLine.length > 200 && !newLine.includes(' ')) return null;
    if (oldLine === newLine) return null;

    var dmp = DiffMatchPatch;
    if (!dmp) return null;
    var diffs = dmp.cleanupSemantic(dmp.makeDiff(oldLine, newLine));

    var oldRanges = [];
    var newRanges = [];
    var oldIdx = 0;
    var newIdx = 0;

    for (var i = 0; i < diffs.length; i++) {
      var op = diffs[i][0];
      var text = diffs[i][1];
      var len = text.length;

      if (op === dmp.DIFF_EQUAL) {
        oldIdx += len;
        newIdx += len;
      } else if (op === dmp.DIFF_DELETE) {
        oldRanges.push([oldIdx, oldIdx + len]);
        oldIdx += len;
      } else if (op === dmp.DIFF_INSERT) {
        newRanges.push([newIdx, newIdx + len]);
        newIdx += len;
      }
    }

    if (oldRanges.length === 0 && newRanges.length === 0) return null;

    // If most of the line changed, the lines probably don't correspond —
    // skip word-diff to avoid noisy highlights on unrelated lines.
    var oldChanged = oldRanges.reduce(function(s, r) { return s + r[1] - r[0]; }, 0);
    var newChanged = newRanges.reduce(function(s, r) { return s + r[1] - r[0]; }, 0);
    if (oldLine.length > 0 && oldChanged / oldLine.length > 0.5) return null;
    if (newLine.length > 0 && newChanged / newLine.length > 0.5) return null;

    return { oldRanges: oldRanges, newRanges: newRanges };
  }

  function applyWordDiffToHtml(html, ranges, cssClass) {
    if (!ranges || ranges.length === 0) return html;

    var result = '';
    var charIdx = 0;
    var rangeIdx = 0;
    var inRange = false;
    var i = 0;

    while (i < html.length) {
      // Keep any open word-diff span across tags — closing/reopening at each tag
      // boundary creates empty highlight spans inside nested syntax markup.
      if (html[i] === '<') {
        var tagEnd = html.indexOf('>', i);
        if (tagEnd === -1) { result += html.slice(i); break; }
        result += html.slice(i, tagEnd + 1);
        i = tagEnd + 1;
        continue;
      }

      var visibleChar;
      if (html[i] === '&') {
        var semiIdx = html.indexOf(';', i);
        if (semiIdx !== -1 && semiIdx - i < 10) {
          visibleChar = html.slice(i, semiIdx + 1);
          i = semiIdx + 1;
        } else {
          visibleChar = html[i];
          i++;
        }
      } else {
        visibleChar = html[i];
        i++;
      }

      if (!inRange && rangeIdx < ranges.length && charIdx >= ranges[rangeIdx][0]) {
        result += '<span class="' + cssClass + '">';
        inRange = true;
      }

      result += visibleChar;
      charIdx++;

      if (inRange && rangeIdx < ranges.length && charIdx >= ranges[rangeIdx][1]) {
        result += '</span>';
        inRange = false;
        rangeIdx++;
        if (rangeIdx < ranges.length && charIdx >= ranges[rangeIdx][0]) {
          result += '<span class="' + cssClass + '">';
          inRange = true;
        }
      }
    }

    if (inRange) result += '</span>';
    return result;
  }

  function htmlToText(html) {
    return html.replace(/<[^>]*>/g, '').replace(/&amp;/g, '&').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'");
  }

  function applyWordDiffPair(oldBlock, newBlock) {
    // Normalize newlines to spaces so paragraph re-wrapping doesn't create false diffs.
    // Both \n and ' ' are single chars, so word-diff ranges remain valid.
    var oldText = htmlToText(oldBlock.html).replace(/\n/g, ' ');
    var newText = htmlToText(newBlock.html).replace(/\n/g, ' ');
    var wd = wordDiff(oldText, newText);
    if (!wd) return;
    var oldChangedChars = wd.oldRanges.reduce(function(s, r) { return s + r[1] - r[0]; }, 0);
    var newChangedChars = wd.newRanges.reduce(function(s, r) { return s + r[1] - r[0]; }, 0);
    if (oldText.length > 0 && oldChangedChars / oldText.length > 0.7) return;
    if (newText.length > 0 && newChangedChars / newText.length > 0.7) return;
    oldBlock.wordDiffHtml = applyWordDiffToHtml(oldBlock.html, wd.oldRanges, 'diff-word-del');
    newBlock.wordDiffHtml = applyWordDiffToHtml(newBlock.html, wd.newRanges, 'diff-word-add');
  }

  function resolveTextSelectionLineRange(candidates) {
    if (!candidates || candidates.length === 0) return null;

    var filePath = candidates[0].filePath;
    var startLine = Infinity;
    var endLine = -Infinity;
    var afterBlockIndex = null;
    for (var i = 0; i < candidates.length; i++) {
      var c = candidates[i];
      if (c.filePath !== filePath) return null;
      if (c.startLine < startLine) startLine = c.startLine;
      if (c.endLine > endLine) endLine = c.endLine;
      if (c.blockIndex !== null && c.blockIndex !== undefined &&
          (afterBlockIndex === null || c.blockIndex > afterBlockIndex)) {
        afterBlockIndex = c.blockIndex;
      }
    }

    return {
      filePath: filePath,
      startLine: startLine,
      endLine: endLine,
      afterBlockIndex: afterBlockIndex,
    };
  }

  // Avoids quote pollution when the Range also spans the opposite diff side
  // (unified del+add).
  function selectedTextWithinElements(selection, contentEls) {
    if (!selection || !selection.rangeCount || !contentEls || !contentEls.length) {
      return '';
    }
    var selRange = selection.getRangeAt(0);
    var parts = [];
    for (var i = 0; i < contentEls.length; i++) {
      var el = contentEls[i];
      if (!selRange.intersectsNode(el)) continue;
      var elParts = [];
      var showText = (typeof NodeFilter !== 'undefined' && NodeFilter.SHOW_TEXT) ? NodeFilter.SHOW_TEXT : 4;
      var walker = document.createTreeWalker(el, showText, null);
      var tn;
      while ((tn = walker.nextNode())) {
        if (typeof selection.containsNode === 'function' && !selection.containsNode(tn, true)) {
          continue;
        }
        var text = tn.textContent || '';
        if (tn === selRange.startContainer && tn === selRange.endContainer) {
          text = text.slice(selRange.startOffset, selRange.endOffset);
        } else if (tn === selRange.startContainer) {
          text = text.slice(selRange.startOffset);
        } else if (tn === selRange.endContainer) {
          text = text.slice(0, selRange.endOffset);
        }
        if (text) elParts.push(text);
      }
      if (elParts.length) parts.push(elParts.join(''));
    }
    return parts.join('\n').trim();
  }

  var api = {
    lineSimilarity: lineSimilarity,
    bestWordDiffPairing: bestWordDiffPairing,
    wordDiff: wordDiff,
    applyWordDiffToHtml: applyWordDiffToHtml,
    htmlToText: htmlToText,
    applyWordDiffPair: applyWordDiffPair,
    resolveTextSelectionLineRange: resolveTextSelectionLineRange,
    selectedTextWithinElements: selectedTextWithinElements,
  };
  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.diffRenderer = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
