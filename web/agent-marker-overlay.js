'use strict';
//
// Marker overlay — coordinate-system reasoning (load-bearing; do not delete).
//
//   * The overlay root is `position: fixed` at the viewport origin and is
//     attached to <html>, outside <body>: a positioned, offset or transformed
//     body would otherwise move the origin markers are measured from.
//
//   * Markers are placed at the element's viewport rect
//     (`getBoundingClientRect`), with no scroll offsets. That holds whatever
//     scrolls — the window, the body or a panel inside the page.
//
//   * Viewport rects change on any scroll, so the agent re-measures on scroll
//     (capture phase, which also sees inner panels), resize and DOM changes,
//     once per frame. A marker whose element is clipped by a scrolling panel
//     or not found is hidden.
(function (root, factory) {
  const api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    root.hunkyard = root.hunkyard || {};
    root.hunkyard.agent = root.hunkyard.agent || {};
    root.hunkyard.agent.markers = api;
  }
})(typeof window !== 'undefined' ? window : globalThis, function () {

  // Marker boxes are 22px; stacked and clustered ones are spaced 24px apart.
  const MARKER_SIZE = 22;

  // A marker sits above its element so the first letters stay readable. At the
  // top of the viewport it goes beside the element, or failing that against the
  // edge; an element scrolled past the top takes its marker with it.
  function markerCorner(rect) {
    if (rect.top < 0 || rect.top >= MARKER_SIZE) return { x: rect.left, y: rect.top - MARKER_SIZE };
    if (rect.left >= MARKER_SIZE) return { x: rect.left - MARKER_SIZE, y: rect.top };
    return { x: rect.left, y: 0 };
  }

  function createOverlay(doc) {
    const root = doc.createElement('div');
    root.setAttribute('id', 'hunkyard-marker-root');
    // Fixed at the viewport origin, outside <body>. See top-of-file comment.
    root.style.position = 'fixed';
    root.style.top = '0';
    root.style.left = '0';
    root.style.width = '0';
    root.style.height = '0';
    root.style.pointerEvents = 'none';
    root.style.zIndex = '2147483600';
    doc.documentElement.appendChild(root);
    // markersById: pin_id -> { el, anchor, excerpt, status, element, rect }
    const markersById = new Map();
    return { root, markersById, clusters: new Map() };
  }

  function makeMarker(doc, pin, index) {
    const el = doc.createElement('div');
    el.className = 'hunkyard-live-marker';
    el.setAttribute('role', 'button');
    el.setAttribute('tabindex', '0');
    el.setAttribute('data-pin-id', pin.id);
    // Pin number is GLOBAL within the review (REVISION). Fall back to index+1
    // for tests/back-compat, but production set-pins payloads carry pin_number.
    const number = (typeof pin.pin_number === 'number') ? pin.pin_number : (index + 1);
    const targetLabel = pin.target_label ? ', ' + pin.target_label : '';
    el.setAttribute('aria-label', 'Comment ' + number + targetLabel);
    el.style.position = 'absolute';
    el.style.top = '0';
    el.style.left = '0';
    el.style.pointerEvents = 'auto';
    el.textContent = String(number);
    return el;
  }

  // Read all rects, then write all positions (no interleave).
  // `win` is optional and defaults to the global window — pass it explicitly
  // from tests. Scroll offsets convert viewport coords (rect.left/top) into
  // document coords, so absolute-positioned markers stay anchored to the
  // element they annotate as the page scrolls.
  // clippedOut reports whether rect lies outside the visible area of an
  // ancestor that clips its content (a panel that scrolls on its own).
  function clippedOut(target, rect, win) {
    if (!win || typeof win.getComputedStyle !== 'function') return false;
    for (let node = target.parentElement; node; node = node.parentElement) {
      const style = win.getComputedStyle(node);
      const clipsX = style.overflowX !== 'visible';
      const clipsY = style.overflowY !== 'visible';
      if (!clipsX && !clipsY) continue;
      const box = node.getBoundingClientRect();
      if (clipsY && (rect.bottom <= box.top || rect.top >= box.bottom)) return true;
      if (clipsX && (rect.right <= box.left || rect.left >= box.right)) return true;
    }
    return false;
  }

  // topPageElement is the topmost element at (x, y) that is not part of
  // Hunkyard's own overlays: in Browse mode markers are hit-testable.
  function topPageElement(doc, x, y) {
    const hits = typeof doc.elementsFromPoint === 'function' ? doc.elementsFromPoint(x, y) : [doc.elementFromPoint(x, y)];
    for (const hit of hits) {
      if (!hit) continue;
      if (typeof hit.closest === 'function' && hit.closest('#hunkyard-marker-root, #hunkyard-agent-overlay')) continue;
      return hit;
    }
    return null;
  }

  // covered reports whether something else is on top of the element where
  // its marker sits and at its centre (a panel, modal or dropdown), so the
  // marker does not float over it.
  function covered(target, rect, win) {
    const doc = win && win.document;
    if (!doc || (typeof doc.elementFromPoint !== 'function' && typeof doc.elementsFromPoint !== 'function')) return false;
    const width = rect.width != null ? rect.width : (rect.right - rect.left) || 0;
    const height = rect.height != null ? rect.height : (rect.bottom - rect.top) || 0;
    const points = [
      [rect.left + Math.min(6, width / 2), rect.top + Math.min(6, height / 2)],
      [rect.left + width / 2, rect.top + height / 2],
    ];
    let sampled = false;
    for (const [x, y] of points) {
      const hit = topPageElement(doc, x, y);
      if (!hit) continue;
      sampled = true;
      if (hit === target || (typeof target.contains === 'function' && target.contains(hit)) ||
          (typeof hit.contains === 'function' && hit.contains(target))) return false;
    }
    return sampled;
  }

  function applyRects(markers, win, overlay, canCluster) {
    const reads = markers.map(m => {
      if (!m.target) return null;
      if (typeof m.target.isConnected !== 'undefined' && !m.target.isConnected) return null;
      const rect = m.target.getBoundingClientRect();
      return clippedOut(m.target, rect, win) || covered(m.target, rect, win) ? null : rect;
    });
    const markersPerTarget = new Map();
    const positions = [];
    for (let i = 0; i < markers.length; i++) {
      const m = markers[i];
      const r = reads[i];
      if (!r) { m.el.style.display = 'none'; continue; }
      const index = markersPerTarget.get(m.target) || 0;
      markersPerTarget.set(m.target, index + 1);
      const direction = win && r.left > win.innerWidth / 2 ? -1 : 1;
      const corner = markerCorner(r);
      const room = !win ? Infinity : direction < 0 ? corner.x : win.innerWidth - corner.x - MARKER_SIZE;
      const columns = Number.isFinite(room) ? Math.max(1, Math.floor(room / 24) + 1) : Infinity;
      const x = corner.x + (index % columns) * 24 * direction;
      const y = corner.y + Math.floor(index / columns) * 24;
      m.el.style.display = '';
      m.el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
      if (canCluster && x + 24 > 0 && x < win.innerWidth && y + 24 > 0 && y < win.innerHeight) {
        positions.push({ el: m.el, x: Math.round(x), y: Math.round(y), order: i });
      }
    }
    if (overlay) updateClusters(overlay, positions, win);
  }

  function updateClusters(overlay, positions, win) {
    const ungrouped = new Set(positions);
    const active = new Set();
    for (const position of ungrouped) {
      const group = [position];
      ungrouped.delete(position);
      for (const member of group) {
        for (const other of ungrouped) {
          if (Math.abs(member.x - other.x) >= 24 || Math.abs(member.y - other.y) >= 24) continue;
          group.push(other);
          ungrouped.delete(other);
        }
      }
      if (group.length < 2) continue;
      group.sort((a, b) => a.order - b.order);
      const ids = group.map(({ el }) => el.getAttribute('data-pin-id'));
      const markerLabels = group.map(({ el }, index) => {
        const label = el.getAttribute('aria-label');
        const anchor = overlay.markersById.get(ids[index]).anchor;
        return label.includes(', ') || !anchor.accessible_name ? label : label + ', ' + anchor.accessible_name;
      });
      const labels = markerLabels.map((label, index) => {
        if (markerLabels.indexOf(label) === markerLabels.lastIndexOf(label)) return label;
        return label + ' · ' + overlay.markersById.get(ids[index]).anchor.css_selector;
      });
      const excerpts = ids.map(id => overlay.markersById.get(id).excerpt || '');
      const key = JSON.stringify([ids, labels, excerpts]);
      let cluster = overlay.clusters.get(key);
      if (!cluster) {
        cluster = createCluster(overlay, ids, labels, excerpts);
        overlay.clusters.set(key, cluster);
      }
      active.add(key);
      for (const { el } of group) el.style.display = 'none';
      const { x, y } = group[0];
      cluster.trigger.style.transform = `translate(${x}px, ${y}px)`;
      cluster.picker.style.left = Math.max(8, Math.min(x, win.innerWidth - 248)) + 'px';
      const below = win.innerHeight - y - 28;
      const above = y - 4;
      const opensBelow = below >= Math.min(240, above);
      cluster.picker.style.top = opensBelow ? (y + 28) + 'px' : '';
      cluster.picker.style.bottom = opensBelow ? '' : (win.innerHeight - above) + 'px';
      cluster.picker.style.maxHeight = Math.max(0, Math.min(320, (opensBelow ? below : above) - 8)) + 'px';
    }
    for (const [key, cluster] of overlay.clusters) {
      if (active.has(key)) continue;
      cluster.picker.remove();
      cluster.trigger.remove();
      overlay.clusters.delete(key);
    }
  }

  function createCluster(overlay, ids, labels, excerpts) {
    const doc = overlay.root.ownerDocument;
    const trigger = doc.createElement('button');
    trigger.type = 'button';
    trigger.className = 'hunkyard-live-marker hunkyard-live-marker-cluster';
    trigger.textContent = String(ids.length);
    trigger.setAttribute('aria-label', ids.length + ' overlapping markers');
    const picker = doc.createElement('div');
    picker.className = 'hunkyard-live-cluster-picker';
    picker.setAttribute('popover', 'auto');
    picker.setAttribute('role', 'group');
    picker.setAttribute('aria-label', 'Overlapping markers');
    trigger.popoverTargetElement = picker;
    ids.forEach((id, index) => {
      const option = doc.createElement('button');
      option.type = 'button';
      option.textContent = labels[index];
      if (excerpts[index]) {
        const excerpt = doc.createElement('span');
        excerpt.textContent = excerpts[index];
        option.appendChild(excerpt);
      }
      option.setAttribute('data-cluster-pin-id', id);
      if (index === 0) option.autofocus = true;
      option.addEventListener('click', () => {
        picker.hidePopover();
        trigger.focus({ preventScroll: true });
        overlay.markersById.get(id)?.el.click();
      });
      picker.appendChild(option);
    });
    overlay.root.appendChild(trigger);
    overlay.root.appendChild(picker);
    return { trigger, picker };
  }

  function setMarkersTabindex(markersById, value) {
    if (!markersById || !markersById.forEach) return;
    markersById.forEach(m => {
      if (m && m.el && typeof m.el.setAttribute === 'function') {
        m.el.setAttribute('tabindex', value);
      }
    });
  }

  // While the reviewer is picking an element, markers let the pointer
  // through so the element underneath can be picked. Set inline so it
  // holds before the marker stylesheet has loaded.
  function setMarkersPassThrough(markersById, on) {
    if (!markersById || !markersById.forEach) return;
    markersById.forEach(m => {
      if (!m || !m.el || !m.el.style) return;
      m.el.style.pointerEvents = on ? 'none' : 'auto';
    });
  }

  return { createOverlay, makeMarker, applyRects, setMarkersTabindex, setMarkersPassThrough };
});
