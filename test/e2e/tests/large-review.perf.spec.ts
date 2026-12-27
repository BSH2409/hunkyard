import { test, expect, type Page } from '@playwright/test';
import { loadPage, clearAllComments, expectSettledAt, fileHeader, fileItem } from './helpers';

// These assert structural invariants — mounted Pierre items, rendered diff
// rows, DOM size (shadow roots included), lazy file loads, and longtask-blocked
// main thread — rather than wall-clock time, so they only fail on real
// regressions and not on runner noise. Wall clock is logged, not gated.

const TOTAL_FILES = 301;

const TAIL_FILE = 'plan-big.md';

// Structural counts carry 3-5x headroom and are load-independent — they are the
// real regression tripwires (a mount-everything regression shows 301 items and
// trips them first). TBT is auxiliary: reference is ~40ms idle / ~700ms at 6x
// throttle, but a fully loaded CI runner (11 projects sharing 4 cores) has
// measured 4.1s, so the budget keeps ~45% headroom over the worst observed
// rather than the idle reference.
const MAX_MOUNTED_ITEMS = 15;
const MAX_RENDERED_ROWS = 400;
const MAX_DOM_NODES = 12_000;
const MAX_TBT_MS = 6_000;
const MAX_FILES_LOADED_AFTER_SCROLL = 100;

test.beforeEach(async ({ request }) => {
  await clearAllComments(request);
});

async function installLongtaskObserver(page: Page) {
  await page.addInitScript(() => {
    (window as unknown as { __longtasks: number[] }).__longtasks = [];
    try {
      new PerformanceObserver((list) => {
        const acc = (window as unknown as { __longtasks: number[] }).__longtasks;
        for (const entry of list.getEntries()) acc.push(entry.duration);
      }).observe({ type: 'longtask', buffered: true });
    } catch {
      // PerformanceObserver/longtask unavailable — metrics read as zero.
    }
  });
}

async function longtaskTBT(page: Page): Promise<number> {
  const durations = await page.evaluate(
    () => (window as unknown as { __longtasks?: number[] }).__longtasks ?? []
  );
  return durations.reduce((sum, d) => sum + Math.max(0, d - 50), 0);
}

function trackFileLoads(page: Page): Set<string> {
  const paths = new Set<string>();
  page.on('request', (r) => {
    const url = new URL(r.url());
    const p = url.searchParams.get('path');
    if (url.pathname.startsWith('/api/file') && p) paths.add(p);
  });
  return paths;
}

type Work = { items: number; rows: number; nodes: number };

async function mountedWork(page: Page): Promise<Work> {
  return page.evaluate(() => {
    let nodes = 0;
    let rows = 0;
    const walk = (root: Document | ShadowRoot) => {
      const all = root.querySelectorAll('*');
      nodes += all.length;
      for (const el of all) {
        if (el.shadowRoot) {
          rows += el.shadowRoot.querySelectorAll('[data-line]').length;
          walk(el.shadowRoot);
        }
      }
    };
    walk(document);
    return { items: document.querySelectorAll('#filesContainer diffs-container').length, rows, nodes };
  });
}

async function waitForListStable(page: Page) {
  await page.locator('#filesContainer').evaluate((el) => new Promise<void>((resolve) => {
    let last = '';
    let stable = 0;
    const check = () => {
      const now = `${el.scrollTop}:${el.scrollHeight}:${el.querySelectorAll('diffs-container').length}`;
      if (now === last) {
        if (++stable >= 10) return resolve();
      } else {
        stable = 0;
        last = now;
      }
      requestAnimationFrame(check);
    };
    requestAnimationFrame(check);
  }));
}

function expectBounded(work: Work) {
  expect(work.items).toBeLessThanOrEqual(MAX_MOUNTED_ITEMS);
  expect(work.rows).toBeLessThanOrEqual(MAX_RENDERED_ROWS);
  expect(work.nodes).toBeLessThan(MAX_DOM_NODES);
}

test('large review initial render stays within DOM and longtask budgets', async ({ page }) => {
  await installLongtaskObserver(page);
  const loaded = trackFileLoads(page);
  await loadPage(page);

  await expect(page.locator('.tree-file')).toHaveCount(TOTAL_FILES);
  await expect(page.locator('#filesContainer diffs-container [data-line]').first()).toBeVisible();
  await waitForListStable(page);

  const work = await mountedWork(page);
  const tbt = await longtaskTBT(page);
  console.log(`initial render: items=${work.items} rows=${work.rows} domNodes=${work.nodes} filesLoaded=${loaded.size} longtaskTBT=${Math.round(tbt)}ms`);

  expectBounded(work);
  expect(loaded.size).toBeLessThanOrEqual(30);
  expect(loaded.has(TAIL_FILE)).toBe(false);
  expect(tbt).toBeLessThan(MAX_TBT_MS);
});

// Stops a reader passes through, past the eager set (~25 files ≈ 10k px at
// 1280x720) so on-demand hydration runs, and far above the ~124k px tail.
const DWELL_OFFSETS = [12_000, 24_000, 36_000];

test('scrolling a large review mounts bodies on demand and leaves the tail deferred', async ({ page }) => {
  await installLongtaskObserver(page);
  const loaded = trackFileLoads(page);
  await loadPage(page);
  await expect(page.locator('#filesContainer diffs-container [data-line]').first()).toBeVisible();
  await waitForListStable(page);

  const tbtBefore = await longtaskTBT(page);
  const loadedBefore = loaded.size;
  const wallStart = Date.now();

  let maxWork: Work = { items: 0, rows: 0, nodes: 0 };
  for (const y of DWELL_OFFSETS) {
    await page.locator('#filesContainer').evaluate((el, offset) => { el.scrollTop = offset; }, y);
    await waitForListStable(page);
    // CodeView overscans neighbouring items, which can still be hidden loading
    // stubs. Require real hydrated code at this stop rather than the first
    // synthetic row in DOM order.
    await expect.poll(() => page.locator('#filesContainer diffs-container:not([data-hunkyard-stub]) [data-line]')
      .filter({ hasText: /\S/ }).evaluateAll(lines => {
        const viewport = document.getElementById('filesContainer')!.getBoundingClientRect();
        return lines.some(line => {
          const box = line.getBoundingClientRect();
          return box.height > 0 && box.bottom > viewport.top && box.top < viewport.bottom;
        });
      })).toBe(true);
    const work = await mountedWork(page);
    console.log(`scroll: y=${y} items=${work.items} rows=${work.rows} domNodes=${work.nodes} filesLoaded=${loaded.size}`);
    expectBounded(work);
    maxWork = {
      items: Math.max(maxWork.items, work.items),
      rows: Math.max(maxWork.rows, work.rows),
      nodes: Math.max(maxWork.nodes, work.nodes),
    };
  }

  const wallMs = Date.now() - wallStart;
  const scrollTBT = (await longtaskTBT(page)) - tbtBefore;
  console.log(`scroll: wall=${wallMs}ms scrollTBT=${Math.round(scrollTBT)}ms maxItems=${maxWork.items} maxRows=${maxWork.rows} maxDomNodes=${maxWork.nodes} filesLoaded=${loadedBefore}->${loaded.size}`);

  expect(loaded.size).toBeLessThan(MAX_FILES_LOADED_AFTER_SCROLL);
  expect(scrollTBT).toBeLessThan(MAX_TBT_MS);

  expect(loaded.has(TAIL_FILE)).toBe(false);
  await expect(fileHeader(page, TAIL_FILE)).toHaveCount(0);
});

test('tree jump to the deepest file lands on it and stays put while content settles', async ({ page }) => {
  await loadPage(page);
  await expect(page.locator('#filesContainer diffs-container [data-line]').first()).toBeVisible();

  await page.locator(`.tree-file[data-tree-path="${TAIL_FILE}"]`).click();

  const header = fileHeader(page, TAIL_FILE);
  await expect(header).toBeInViewport();
  await expect(fileItem(page, TAIL_FILE).locator('[data-line]').filter({ hasText: /\S/ }).first()).toBeVisible();

  const tops = await expectSettledAt(page, TAIL_FILE);
  console.log(`tree jump: header top samples ${tops.join(',')}`);
  const pane = (await page.locator('#filesContainer').boundingBox())!;
  expect(tops[tops.length - 1]).toBeLessThan(pane.y + 60);

  const work = await mountedWork(page);
  console.log(`tree jump: items=${work.items} rows=${work.rows} domNodes=${work.nodes}`);
  expectBounded(work);
});
