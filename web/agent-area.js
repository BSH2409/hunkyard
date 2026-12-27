(function () {
  'use strict';

  function start(win, onSelect) {
    var doc = win.document;
    var previousFocus = doc.activeElement;
    var surface = doc.createElement('div');
    surface.className = 'hunkyard-area-picker';
    surface.tabIndex = 0;
    surface.setAttribute('role', 'group');
    surface.setAttribute('aria-label', 'Draw a review area. Use arrow keys to move and Enter to set each corner.');
    var outline = doc.createElement('div');
    outline.className = 'hunkyard-area-outline';
    surface.appendChild(outline);
    doc.documentElement.appendChild(surface);
    var corner = null;
    var down = null;
    var pointer = null;
    var cursor = point(win.innerWidth / 2, win.innerHeight / 2);

    function point(x, y) {
      return { x: Math.max(0, Math.min(win.innerWidth, Math.round(x))),
        y: Math.max(0, Math.min(win.innerHeight, Math.round(y))) };
    }

    function bounds(from, to) {
      return { x: Math.min(from.x, to.x), y: Math.min(from.y, to.y),
        width: Math.abs(from.x - to.x), height: Math.abs(from.y - to.y) };
    }

    function paint() {
      var from = corner || down || cursor;
      var rect = bounds(from, cursor);
      Object.assign(outline.style, {
        left: rect.x + 'px', top: rect.y + 'px',
        width: Math.max(4, rect.width) + 'px', height: Math.max(4, rect.height) + 'px',
      });
    }

    function stop() {
      if (!surface.isConnected) return;
      var ownsFocus = doc.hasFocus();
      surface.remove();
      if (ownsFocus && previousFocus && previousFocus.isConnected) previousFocus.focus({ preventScroll: true });
    }

    function select(from, to) {
      var rect = bounds(from, to);
      if (rect.width < 4 || rect.height < 4) return;
      stop();
      onSelect(rect, to);
    }

    surface.addEventListener('pointerdown', function (event) {
      if (pointer !== null || event.button !== 0) return;
      event.preventDefault();
      pointer = event.pointerId;
      surface.setPointerCapture(pointer);
      cursor = down = point(event.clientX, event.clientY);
      paint();
    });
    surface.addEventListener('pointermove', function (event) {
      if (pointer !== null && pointer !== event.pointerId) return;
      cursor = point(event.clientX, event.clientY);
      paint();
    });
    surface.addEventListener('pointerup', function (event) {
      if (pointer !== event.pointerId) return;
      cursor = point(event.clientX, event.clientY);
      var start = down;
      down = pointer = null;
      if (corner) select(corner, cursor);
      else if (bounds(start, cursor).width >= 4 && bounds(start, cursor).height >= 4) select(start, cursor);
      else corner = start;
      paint();
    });
    surface.addEventListener('lostpointercapture', function () { down = pointer = null; paint(); });
    surface.addEventListener('wheel', function (event) { event.preventDefault(); }, { passive: false });
    surface.addEventListener('keydown', function (event) {
      var direction = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[event.key];
      if (direction) {
        event.preventDefault();
        var step = event.shiftKey ? 32 : 8;
        cursor = point(cursor.x + direction[0] * step, cursor.y + direction[1] * step);
      } else if ((event.key === 'Enter' || event.key === ' ') && !event.repeat) {
        event.preventDefault();
        if (corner) select(corner, cursor);
        else corner = cursor;
      }
      paint();
    });
    paint();
    // The review page hands over the focus when it enters Area mode. By now the reviewer may have moved it back.
    if (doc.hasFocus()) surface.focus({ preventScroll: true });
    return stop;
  }

  window.hunkyard.agent.area = { start: start };
})();
