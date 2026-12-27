// Shiki/VS Code colour input -> Hunkyard foundations. Syntax tokens are untouched.
// Keep this mapping separate from component CSS and from the renderer adapter.
// Colour maths lives in web/hunkyard-theme-boost.js, shared with the runtime.
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
const { parse, mix, luminance, contrast, oklch, fromOklch, distance, TOKEN_CONTRAST } = createRequire(import.meta.url)('../web/hunkyard-theme-boost.js');
export { distance };
// Shiki themes use CSS hex in short, long and alpha forms. Translucent role
// colours are flattened onto the editor background rather than discarded.
const color = parse;

// hunkyard-palette.css owns the tints components paint behind text, and the
// foundations a palette pins by hand.
const stylesheet = readFileSync(new URL('../web/hunkyard-palette.css', import.meta.url), 'utf8');
function declarations(selector) {
  const start = stylesheet.indexOf(`${selector} {`);
  const body = start < 0 ? '' : stylesheet.slice(start, stylesheet.indexOf('}', start));
  return Object.fromEntries([...body.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(match => [match[1], match[2].trim()]));
}
const SHARED = declarations(':root[data-hunkyard-palette]');
const share = token => Number(SHARED[token].match(/(\d+)%/)[1]) / 100;
const TINT = {
  comment: share('--hunkyard-editor-comment-bg'),
  subtle: share('--hunkyard-brand-subtle'),
  selected: share('--hunkyard-brand-bg'),
  quote: share('--hunkyard-blockquote-bg'),
  segmentTrack: share('--hunkyard-seg-track'),
  segment: share('--hunkyard-seg-active'),
  // The strongest tint a status or author colour puts behind its own text.
  badge: Math.max(...['--author-0-bg', '--hunkyard-drift-badge-bg', '--hunkyard-yellow-bg', '--hunkyard-badge-resolved-bg',
    '--hunkyard-badge-modified-bg', '--hunkyard-badge-deleted-bg', '--hunkyard-resolve-hover-bg', '--hunkyard-live-badge-bg'].map(share)),
};

// The opaque colours behind cards, comment headers and replies: where tinted
// badges and labels sit.
function cardSurfaces({ bg, surface, elevated }, accent) {
  const comment = mix(accent, bg, TINT.comment);
  return [bg, surface, elevated, comment, mix(accent, comment, TINT.subtle)];
}

// Everything comment, tree and toolbar text can end up on: also hovered and
// active rows, chat bubbles and quotes.
function textSurfaces(foundations, accent) {
  const { bg, surface, hover } = foundations;
  const bubble = mix(accent, bg, TINT.subtle);
  const comment = mix(accent, bg, TINT.comment);
  return [...cardSurfaces(foundations, accent), hover, bubble, mix(accent, surface, TINT.subtle),
    ...[comment, bubble, hover].map(under => mix(accent, under, TINT.quote))];
}

// Tree count badges: plain text on the selection fill, also on the active row.
function badgeSurfaces({ surface }, accent) {
  return [surface, mix(accent, surface, TINT.subtle)].map(under => mix(accent, under, TINT.selected));
}

// Accent text also sits on its own tint: chips, active rows and the active
// half of a segmented control.
function accentSurfaces(foundations, accent) {
  const track = mix(accent, foundations.bg, TINT.segmentTrack);
  return [...textSurfaces(foundations, accent),
    mix(accent, foundations.elevated, TINT.subtle), mix(accent, track, TINT.segment)];
}

export function themePalette(theme) {
  const colors = theme.colors || {};
  const fallbackBg = theme.type === 'light' ? '#ffffff' : '#1a1b26';
  const bg = color(theme.bg, fallbackBg) || color(colors['editor.background'], fallbackBg) || fallbackBg;
  const pick = (keys, fallback) => keys.map(key => color(colors[key], bg)).find(Boolean) || fallback;
  const editorFg = color(theme.fg, bg) || pick(['editor.foreground'], theme.type === 'light' ? '#24292f' : '#c0caf5');
  // VS Code sidebars/inputs may invert the editor's palette. Their backgrounds
  // cannot be reused without their companion foregrounds. Hunkyard's ordinary
  // cards share the editor foreground, so derive a cohesive surface hierarchy.
  const surface = mix(editorFg, bg, 0.035);
  const elevated = mix(editorFg, bg, 0.07);
  const pinned = declarations(`:root[data-hunkyard-palette="${theme.name}"]`);
  const foundations = {
    bg,
    surface: pinned['--hunkyard-editor-bg-card'] || surface,
    elevated: pinned['--hunkyard-editor-bg-elevated'] || elevated,
  };
  // hunkyard-palette.css mixes the hover fill from the final foreground.
  const hover = ink => mix(ink, foundations.elevated, 0.05);
  foundations.hover = hover(pinned['--hunkyard-editor-fg'] || editorFg);
  // Some source colours are unreadable as they are. Adjust only Hunkyard's UI
  // roles, leaving Pierre/Shiki's original theme untouched.
  const endpoint = contrast('#000000', bg) > contrast('#ffffff', bg) ? '#000000' : '#ffffff';
  const accent = readableHue(pick(['textLink.foreground', 'button.background', 'focusBorder'], editorFg),
    candidate => accentSurfaces(foundations, candidate), endpoint);
  const fg = readableHue(editorFg, () => [...textSurfaces(foundations, accent), ...badgeSurfaces(foundations, accent)], endpoint);
  foundations.hover = hover(pinned['--hunkyard-editor-fg'] || fg);
  const surfaces = textSurfaces(foundations, accent);
  const readableRole = value => readableHue(value, () => surfaces, fg);
  const badgeHosts = cardSurfaces(foundations, accent);
  // A status or author colour reads as text anywhere, and on its own tint
  // where badges sit.
  const hueRole = value => readableHue(value, () => surfaces, fg, { share: TINT.badge, over: badgeHosts });
  const hues = {
    red: hueRole(pick(['terminal.ansiRed', 'editorError.foreground'], '#d73a49')),
    green: hueRole(pick(['terminal.ansiGreen', 'editorGutter.addedBackground'], '#22863a')),
    yellow: hueRole(pick(['terminal.ansiYellow', 'editorWarning.foreground'], '#b08800')),
    purple: hueRole(pick(['terminal.ansiMagenta'], '#8957e5')),
    blue: hueRole(pick(['terminal.ansiBlue'], '#0969da')),
    cyan: hueRole(pick(['terminal.ansiCyan'], '#1b7c83')),
  };
  hues.orange = orangeRole(['terminal.ansiBrightYellow', 'editorWarning.foreground', 'editorGutter.modifiedBackground']
    .map(key => color(colors[key], bg)).filter(Boolean), hues.yellow, hueRole);
  return {
    id: theme.name, type: theme.type, displayName: theme.displayName || theme.name,
    colors: {
      bg, fg, accent,
      'on-accent': contrast(accent, '#000000') > contrast(accent, '#ffffff') ? '#000000' : '#ffffff',
      muted: readableRole(pick(['descriptionForeground', 'editorLineNumber.foreground'], mix(fg, bg, 0.65))),
      // Not panel.border: themes design that for one divider line, so it can
      // be an accent (Dracula) or match the background (Material, Rose Pine).
      // Hunkyard borders every card and file, so derive a faint neutral one.
      border: borderFor(endpoint, bg, /high-contrast/.test(theme.name || '') ? 2.2 : BORDER_CONTRAST),
      surface, elevated,
      ...hues,
      ...authorColors(hues, hueRole),
      shadow: theme.type === 'light' ? 'rgba(0, 0, 0, 0.12)' : 'rgba(0, 0, 0, 0.35)',
      overlay: theme.type === 'light' ? 'rgba(0, 0, 0, 0.3)' : 'rgba(0, 0, 0, 0.6)',
    },
  };
}

// Author tags (comment-card-helpers hashes a name to 0-5): the theme's own
// terminal colours in the classic order. Some themes reuse a colour (Synthwave
// blue = cyan) or have near-identical ones; such a tag gets the classic hue at
// the theme's usual lightness and colourfulness instead.
const AUTHOR_HUES = [['blue', 250], ['red', 25], ['green', 145], ['yellow', 90], ['purple', 305], ['cyan', 195]];
export const AUTHOR_MIN_DISTANCE = 0.06;
function authorColors(hues, hueRole) {
  const lch = AUTHOR_HUES.map(([role]) => oklch(hues[role]));
  const middle = values => values.slice().sort((a, b) => a - b)[values.length >> 1];
  const lightness = middle(lch.map(c => c[0]));
  const chroma = Math.min(0.18, Math.max(0.12, middle(lch.map(c => c[1]))));
  const chosen = [];
  const nearest = candidate => Math.min(...chosen.map(other => distance(candidate, other)), Infinity);
  const out = {};
  AUTHOR_HUES.forEach(([role, hue], i) => {
    let value = hues[role];
    if (nearest(value) < AUTHOR_MIN_DISTANCE) {
      // Classic hue first; otherwise the nearby hue that stands apart most.
      let best = null;
      for (const shift of [0, 15, -15, 30, -30, 45, -45, 60, -60]) {
        const candidate = hueRole(fromOklch(lightness, chroma, hue + shift));
        if (!best || nearest(candidate) > nearest(best)) best = candidate;
        if (nearest(candidate) >= AUTHOR_MIN_DISTANCE) break;
      }
      value = best;
    }
    chosen.push(value);
    out['author-' + i] = value;
  });
  return out;
}

// Orange marks modified, outdated and drifted content. Many themes paint the
// keys that would supply it blue or teal, so a candidate counts only when it is
// still orange, and apart from the theme's yellow, once made readable.
const ORANGE_HUES = [35, 75];
function orangeRole(candidates, yellow, hueRole) {
  const looksOrange = value => {
    const hue = oklch(value)[2];
    return hue >= ORANGE_HUES[0] && hue <= ORANGE_HUES[1] && distance(value, yellow) >= 0.05;
  };
  const [lightness, chroma] = oklch(hueRole('#d18616'));
  const shifted = [0, 0.08, -0.08].flatMap(step => [50, 40].map(hue => fromOklch(lightness + step, Math.max(chroma, 0.13), hue)));
  for (const candidate of [...candidates, '#d18616', ...shifted]) {
    const value = hueRole(candidate);
    if (looksOrange(value)) return value;
  }
  return hueRole('#d18616');
}

// Keep the theme's hue and colourfulness and move only lightness until the
// colour reads on every surface given. Blending toward the foreground instead
// turns dim colours grey (Solarized Dark's red came out grey), so that is only
// the fallback. Surfaces tinted by the colour being chosen are rebuilt for each
// candidate.
function readableHue(value, surfacesFor, fallback, ownTint = { share: 0, over: [] }) {
  const reads = candidate => [...surfacesFor(candidate), ...ownTint.over.map(bg => mix(candidate, bg, ownTint.share))]
    .every(bg => contrast(candidate, bg) >= TOKEN_CONTRAST);
  const [l, c, h] = oklch(value);
  const lighten = luminance(surfacesFor(value)[0]) < 0.2;
  for (let step = 0; step <= 100; step++) {
    const target = lighten ? l + step / 100 : l - step / 100;
    if (target < 0 || target > 1) break;
    const candidate = step === 0 ? value : fromOklch(target, c, h);
    if (reads(candidate)) return candidate;
  }
  for (let share = 1; share < 10; share++) {
    const candidate = mix(fallback, value, share / 10);
    if (reads(candidate)) return candidate;
  }
  return fallback;
}

// Card and file borders: faint but always visible on the editor background.
// Blend toward black/white, not the editor foreground, which can be coloured
// (min-dark's is purple); the background keeps its own tint.
export const BORDER_CONTRAST = 1.45;
function borderFor(endpoint, bg, target) {
  for (let share = 1; share <= 100; share++) {
    const candidate = mix(endpoint, bg, share / 100);
    if (contrast(candidate, bg) >= target) return candidate;
  }
  return endpoint;
}
