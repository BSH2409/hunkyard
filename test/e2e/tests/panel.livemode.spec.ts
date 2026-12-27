import { test, expect } from '@playwright/test';
import {
  clearAllLivePins,
  exitPinMode,
  getIframe,
  navigateInIframe,
  openPinComposer,
  openPinComposerNoNav,
  PIN_TARGET,
  seedLivePin,
  waitForAgentReady,
} from './livemode-helpers';

test.describe('mobile Comments sheet', () => {
  test.use({ viewport: { width: 375, height: 812 }, hasTouch: true });

  test.beforeEach(async ({ request }) => { await clearAllLivePins(request); });

  test('collapses for target picking and restores the draft, focus and page scroll', async ({ page }) => {
    await waitForAgentReady(page);
    await exitPinMode(page);
    await navigateInIframe(page, '#dash-link', '/dashboard');
    await openPinComposerNoNav(page, '#dash-title');
    const frame = getIframe(page);
    const panel = page.locator('#commentsPanel');
    const toggle = page.locator('#commentCount');
    const draft = page.getByRole('textbox', { name: 'Live comment' });
    const add = page.getByRole('button', { name: 'Add target', exact: true });
    const cancel = page.getByRole('button', { name: 'Cancel picking', exact: true });
    const appScroll = () => frame.locator('body').evaluate(() => window.scrollY);
    await draft.fill('Keep both dashboard actions consistent.');
    await frame.locator('body').evaluate(() => window.scrollTo(0, 320));
    await expect.poll(appScroll).toBe(320);
    const originalHeight = (await page.locator('#hunkyardLiveIframe').boundingBox())!.height;

    await expect(toggle).toBeInViewport({ ratio: 1 });
    await expect(toggle.locator('.comment-count-number')).toBeHidden();
    await expect.poll(async () => {
      const box = (await toggle.boundingBox())!;
      const sheet = (await panel.boundingBox())!;
      return {
        seam: Math.abs(box.y - sheet.y),
        center: Math.abs(box.x + box.width / 2 - (sheet.x + sheet.width / 2)),
      };
    }).toEqual({ seam: 0, center: 0 });
    await page.locator('#commentCount').tap();
    await expect(panel).toBeHidden();
    await expect(toggle).toBeFocused();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(toggle).toBeInViewport({ ratio: 1 });
    await toggle.press('Enter');
    await expect(draft).toBeFocused();
    await expect(draft).toHaveValue('Keep both dashboard actions consistent.');
    await expect.poll(appScroll).toBe(320);

    await add.tap();
    await expect(panel).toBeHidden();
    await expect(cancel).toBeInViewport();
    await expect.poll(async () => (await page.locator('#hunkyardLiveIframe').boundingBox())!.height)
      .toBeGreaterThan(originalHeight + 150);
    await page.keyboard.press('Escape');
    await expect(add).toBeFocused();
    await expect.poll(appScroll).toBe(320);

    await add.tap();
    await toggle.tap();
    await expect(add).toBeFocused();
    await expect(cancel).toBeHidden();

    await add.tap();
    await expect(panel).toBeHidden();
    await frame.locator('#dash-bottom-action').tap();
    await expect(draft).toBeFocused();
    await expect(draft).toHaveValue('Keep both dashboard actions consistent.');
    await expect(page.getByRole('button', { name: /Remove target.*Bottom action/ })).toBeVisible();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  });

  test('keeps thread actions visible and touch-sized', async ({ page, request }) => {
    const pin = await seedLivePin(request, 'Check the primary action.', {
      pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'],
    });
    await waitForAgentReady(page);
    const card = page.locator('.comment-card[data-id="' + pin.id + '"]');
    const reply = card.getByRole('button', { name: 'Reply to comment' });
    await expect(reply.getByText('Reply', { exact: true })).toBeVisible();
    for (const name of ['Reply to comment', 'Edit comment', 'Delete comment', 'Resolve thread']) {
      const button = card.getByRole('button', { name, exact: true });
      await expect(button).toBeVisible();
      await expect.poll(async () => (await button.boundingBox())?.height).toBeGreaterThanOrEqual(44);
    }
    await reply.tap();
    const draft = card.locator('.hunkyard-live-reply-textarea');
    await expect(draft).toBeFocused();
    await draft.fill('Check it in the next round.');
    const toggle = page.locator('#commentCount');
    await toggle.tap();
    await expect(draft).toBeHidden();
    await toggle.tap();
    await expect(draft).toBeFocused();
    await expect(draft).toHaveValue('Check it in the next round.');
  });
});

test.describe('live-mode comments panel — M12 toggle (navbar)', () => {
  test('navbar #commentCount toggles the panel open/closed', async ({ page }) => {
    await waitForAgentReady(page);
    const panel = page.locator('#commentsPanel');
    const btn = page.locator('#commentCount');
    await expect(btn).toBeVisible();
    await expect(panel).not.toHaveClass(/comments-panel-hidden/);
    // Regression for commit 07bd353: a `.hunkyard-mode-live .comments-panel
    // { display: flex !important }` rule used to outweigh
    // `.comments-panel-hidden { display: none }`, so the class would flip
    // but the panel stayed visible. Assert actual visibility, not just
    // the class toggle.
    await expect(panel).toBeVisible();
    await btn.click();
    await expect(panel).toHaveClass(/comments-panel-hidden/);
    await expect(panel).toBeHidden();
    await btn.click();
    await expect(panel).not.toHaveClass(/comments-panel-hidden/);
    await expect(panel).toBeVisible();
  });

  test('persists open/closed across reloads via hunkyard-settings cookie', async ({ page }) => {
    await waitForAgentReady(page);
    await page.locator('#commentCount').click();
    await expect(page.locator('#commentsPanel')).toHaveClass(/comments-panel-hidden/);
    await page.reload();
    await expect(page.locator('#commentsPanel')).toHaveClass(/comments-panel-hidden/);
  });
});

test.describe('live-mode comments panel — M12 count badge', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('count badge reflects total pin count and updates live', async ({ page }) => {
    // Parity with code-review: the panel-header count badge tracks TOTAL
    // comments (resolved + open). The per-state breakdown is shown by the
    // filter pill counts (All / Open / Resolved). See app.js#renderCommentsPanel
    // and live-mode.panel-render.js#updateUnresolvedBadge — both write
    // `String(totalCount)` into #commentsPanelCountBadge.
    await openPinComposer(page);
    const badge = page.locator('#commentsPanelCountBadge');
    await expect(badge).toHaveText('0');
    await page.locator('.hunkyard-live-composer-body').fill('Pin one');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(badge).toHaveText('1');
    await page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first().click();
    // Resolving doesn't drop total count — the filter pill's Open/Resolved
    // counts shift, but the header badge stays at the total.
    await expect(badge).toHaveText('1');
    await expect(page.locator('#commentsFilterPill .toggle-btn[data-filter="open"] .filter-count'))
      .toHaveText('0');
    await expect(page.locator('#commentsFilterPill .toggle-btn[data-filter="resolved"] .filter-count'))
      .toHaveText('1');
  });
});

test.describe('live-mode comments panel — M13 resize', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  // Drive pointerdown/pointermove/pointerup directly — the handler in
  // live-mode.js listens for native PointerEvents and headless Chromium's
  // page.mouse.* doesn't always synthesise pointer events that hit the
  // pointerdown listener.
  async function dragResizer(page: import('@playwright/test').Page, dx: number) {
    const handle = page.locator('#commentsPanelResizer');
    const box = await handle.boundingBox();
    if (!box) throw new Error('resize handle not visible');
    const sx = box.x + box.width / 2;
    const sy = box.y + box.height / 2;
    await handle.dispatchEvent('pointerdown', { pointerId: 1, clientX: sx, clientY: sy, button: 0, isPrimary: true });
    await handle.dispatchEvent('pointermove', { pointerId: 1, clientX: sx + dx, clientY: sy, button: 0, isPrimary: true });
    await handle.dispatchEvent('pointerup', { pointerId: 1, clientX: sx + dx, clientY: sy, button: 0, isPrimary: true });
  }

  test('drag handle resizes the panel and persists to hunkyard-settings', async ({ page }) => {
    await waitForAgentReady(page);
    const panel = page.locator('#commentsPanel');
    const before = await panel.evaluate(el => (el as HTMLElement).offsetWidth);
    await dragResizer(page, -150);
    await expect.poll(
      () => panel.evaluate(el => (el as HTMLElement).offsetWidth),
    ).toBeGreaterThan(before);

    await page.reload();
    await expect.poll(
      () => page.locator('#commentsPanel').evaluate(el => (el as HTMLElement).offsetWidth),
    ).toBeGreaterThan(before);
  });

  test('panel can grow past the viewport preset width, leaving the page a minimum', async ({ page }) => {
    await waitForAgentReady(page);
    const panel = page.locator('#commentsPanel');
    await dragResizer(page, -800);
    await expect.poll(
      () => panel.evaluate(el => (el as HTMLElement).offsetWidth),
    ).toBeGreaterThan(600);
    await dragResizer(page, -5000);
    await expect.poll(
      () => page.locator('#hunkyardLivePane').evaluate(el => (el as HTMLElement).offsetWidth),
    ).toBe(360);
  });
});

test.describe('live-mode comments panel — M5 row controls', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('panel rows expose Expand, Edit, Resolve, Reply controls (parity with code review)', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('original body');
    await page.locator('.hunkyard-live-composer-save').click();
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await expect(row).toBeVisible();
    // Production class names — live pins use hunkyard-live-comment-* / .comment-collapse-btn.
    await expect(row.locator('.comment-collapse-btn')).toHaveCount(1);
    await expect(row.locator('.hunkyard-live-comment-edit')).toHaveCount(1);
    await expect(row.locator('.hunkyard-live-comment-reply')).toHaveCount(1);
    await expect(row.locator('.hunkyard-live-comment-resolve')).toHaveCount(1);
  });

  test('the button that folds every card says what it does', async ({ page, request }) => {
    const button = page.locator('#commentsPanelExpandAll');
    await waitForAgentReady(page);
    await expect(button).toBeHidden();
    await seedLivePin(request, 'First', { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] });
    const cards = page.locator('#commentsPanelBody .comment-card');
    await expect(cards).toHaveCount(1);
    await expect(cards).not.toHaveClass(/collapsed/);
    await expect(button).toHaveText('Collapse all');
    await button.click();
    await expect(cards).toHaveClass(/collapsed/);
    await expect(button).toHaveText('Expand all');
    await cards.locator('.comment-collapse-btn').click();
    await expect(button).toHaveText('Collapse all');
  });

  test('Edit opens inline editor, Save updates body via PUT', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('original body');
    await page.locator('.hunkyard-live-composer-save').click();
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.locator('.hunkyard-live-comment-edit').click();
    const ta = row.locator('.hunkyard-live-edit-textarea');
    await expect(ta).toBeVisible();
    await ta.fill('edited body');
    await ta.press('Meta+Enter');
    await expect(row.locator('.hunkyard-live-edit-composer')).toHaveCount(0);
    await expect(row.locator('.comment-body')).toContainText('edited body');
  });
});

test.describe('live-mode comments panel — M14 filter pill', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('filter pill (All / Open / Resolved) toggles row visibility and updates counts', async ({ page }) => {
    // Seed two pins, resolve one, verify filter behavior.
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Pin one');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer-body')).toHaveCount(0);
    await openPinComposer(page, '#secondary-btn');
    await page.locator('.hunkyard-live-composer-body').fill('Pin two');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer-body')).toHaveCount(0);

    const rows = page.locator('#commentsPanelBody .hunkyard-live-comment-row');
    await expect(rows).toHaveCount(2);

    // Resolve the first pin.
    await page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first().click();

    const pill = page.locator('#commentsFilterPill');
    // Open filter — only the unresolved row remains visible.
    await pill.locator('.toggle-btn[data-filter="open"]').click();
    await expect(pill.locator('.toggle-btn[data-filter="open"]')).toHaveClass(/active/);
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row:visible')).toHaveCount(1);

    // Resolved filter — only the resolved row.
    await pill.locator('.toggle-btn[data-filter="resolved"]').click();
    await expect(pill.locator('.toggle-btn[data-filter="resolved"]')).toHaveClass(/active/);
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row:visible')).toHaveCount(1);

    // All — both back.
    await pill.locator('.toggle-btn[data-filter="all"]').click();
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row:visible')).toHaveCount(2);
  });
});

test.describe('live-mode comments panel — M14 body expand toggle', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  // Regression for commit 2aef74c: live-mode.row.js used to pass
  // collapseDefault: false unconditionally, so resolving a pin left the
  // card expanded. Code-review uses collapseDefault: !!c.resolved at every
  // panel mount → buildCommentCard auto-collapses resolved threads.
  test('resolving a pin auto-collapses the card on next render', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('to be resolved');
    await page.locator('.hunkyard-live-composer-save').click();
    // The card element carries BOTH .comment-card and .hunkyard-live-comment-row.
    const card = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await expect(card).toBeVisible();
    // Open thread by default — not collapsed.
    await expect.poll(
      () => card.evaluate((el) => el.classList.contains('collapsed')),
    ).toBe(false);
    // Resolve.
    await page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first().click();
    // After resolution + re-render, the card defaults to collapsed
    // (collapseDefault: !!c.resolved).
    await expect.poll(
      () => card.evaluate((el) => el.classList.contains('collapsed')),
      { timeout: 5_000 },
    ).toBe(true);
  });

  test('Expand chevron on resolved card toggles .comment-card.collapsed', async ({ page }) => {
    // buildCommentCard auto-collapses resolved threads; clicking the chevron
    // (.comment-collapse-btn) toggles `.collapsed` on the card. Drive the
    // visible behavior using actual production selectors.
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('a long-ish body that is collapsible after resolve');
    await page.locator('.hunkyard-live-composer-save').click();

    const card = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await expect(card).toBeVisible();
    // Resolve to trigger the auto-collapse default for resolved cards.
    await page.locator('#commentsPanelBody .hunkyard-live-comment-resolve').first().click();

    // Wait for resolve to settle — fetch is async and panel re-renders on
    // its `.then`. Asserting on the resolved auto-collapse first removes
    // the race between the resolve PUT and the chevron click below.
    await expect.poll(
      () => card.evaluate((el) => el.classList.contains('collapsed')),
      { timeout: 5_000 },
    ).toBe(true);

    // Now the visible chevron toggle should expand the card.
    const collapseBtn = card.locator('.comment-collapse-btn').first();
    await expect(collapseBtn).toBeVisible();
    await collapseBtn.click();
    await expect.poll(
      () => card.evaluate((el) => el.classList.contains('collapsed')),
    ).toBe(false);
    // And clicking again collapses it back.
    await collapseBtn.click();
    await expect.poll(
      () => card.evaluate((el) => el.classList.contains('collapsed')),
    ).toBe(true);
  });
});

test.describe('live-mode comments panel — M15 panel close button', () => {
  test('the sidebar edge button collapses the panel in place', async ({ page }) => {
    await waitForAgentReady(page);
    const panel = page.locator('#commentsPanel');
    await expect(panel).not.toHaveClass(/comments-panel-hidden/);
    const toggle = page.locator('#commentCount');
    const pane = page.locator('.hunkyard-live-iframe-pane');
    await expect.poll(async () => {
      const box = (await toggle.boundingBox())!;
      const drawer = (await panel.boundingBox())!;
      return Math.abs(box.x + box.width - drawer.x);
    }).toBeLessThan(1);
    const resizer = page.getByRole('separator', { name: 'Resize comments panel' });
    await expect(resizer).toBeVisible();
    await expect.poll(() => resizer.evaluate(handle => {
      const rect = handle.getBoundingClientRect();
      return document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)?.id;
    })).toBe('commentsPanelResizer');
    const beforeWidth = (await pane.boundingBox())!.width;
    await page.locator('#commentCount').click();
    await expect(panel).toHaveClass(/comments-panel-hidden/);
    await expect(panel).toHaveCSS('display', 'none');
    await expect(page.getByRole('button', { name: 'Expand comments panel' })).toBeFocused();
    await expect(toggle).toBeInViewport({ ratio: 1 });
    await toggle.locator('.comment-count-number').evaluate(el => { el.textContent = '12'; });
    const count = (await toggle.locator('.comment-count-number').boundingBox())!;
    expect(count.x + count.width).toBeLessThanOrEqual(page.viewportSize()!.width);
    await expect.poll(async () => (await pane.boundingBox())!.width).toBeGreaterThan(beforeWidth);
  });
});

test.describe('live-mode comments panel — M15 reopen via navbar', () => {
  test('reopening via the same edge button restores prior width (M13 persistence)', async ({ page }) => {
    await waitForAgentReady(page);
    const panel = page.locator('#commentsPanel');
    // Set an explicit width via the persisted setting key so the test isn't
    // sensitive to the resizer-drag implementation.
    await page.evaluate(() => {
      const shared = (window as unknown as {
        hunkyard?: { shared?: { setSetting?: (key: string, value: number) => void } };
      }).hunkyard?.shared;
      if (!shared?.setSetting) throw new Error('window.hunkyard.shared.setSetting missing');
      shared.setSetting('live_commentsPanelWidth', 540);
    });
    await page.reload();
    await expect.poll(
      () => panel.evaluate(el => (el as HTMLElement).offsetWidth),
    ).toBeGreaterThan(500);

    // Collapse and expand from the same edge button — width should be preserved.
    await page.locator('#commentCount').click();
    await expect(panel).toHaveClass(/comments-panel-hidden/);
    await page.locator('#commentCount').click();
    await expect(panel).not.toHaveClass(/comments-panel-hidden/);
    await expect.poll(
      () => panel.evaluate(el => (el as HTMLElement).offsetWidth),
    ).toBeGreaterThan(500);
  });
});

test.describe('live-mode comments panel — M18 reply composer', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  async function seedPinAndOpenReply(page: import('@playwright/test').Page) {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Top-level pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.locator('button.hunkyard-live-comment-reply').click();
    return row;
  }

  test('Reply on live pin posts to /api/comment/{id}/replies and renders below comment', async ({ page }) => {
    const rowWrap = page.locator('#commentsPanelBody .hunkyard-live-comment-row-wrap').first();
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('Top-level pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    await row.locator('button.hunkyard-live-comment-reply').click();
    const composer = rowWrap.locator('.hunkyard-live-reply-composer');
    await expect(composer).toBeVisible();
    await composer.locator('.hunkyard-live-reply-textarea').fill('a reply');
    await composer.locator('.hunkyard-live-reply-textarea').press('Meta+Enter');
    // makeReplyListBuilder writes the body into a shared `.reply-body` node
    // (matches code-review's reply DOM). Row class is the live-prefixed
    // `.hunkyard-live-comment-reply` for back-compat with existing CSS.
    const reply = rowWrap.locator('.hunkyard-live-comment-replies .hunkyard-live-comment-reply').first();
    await expect(reply.locator('.reply-body')).toContainText('a reply');
  });

  test('Esc with text triggers confirm before discarding draft', async ({ page }) => {
    const row = await seedPinAndOpenReply(page);
    const rowWrap = page.locator('#commentsPanelBody .hunkyard-live-comment-row-wrap').first();
    const ta = rowWrap.locator('.hunkyard-live-reply-textarea');
    await expect(ta).toBeVisible();
    await ta.fill('half-written');
    page.once('dialog', async d => { await d.dismiss(); });
    await ta.press('Escape');
    await expect(rowWrap.locator('.hunkyard-live-reply-composer')).toBeVisible();
    page.once('dialog', async d => { await d.accept(); });
    await ta.press('Escape');
    await expect(rowWrap.locator('.hunkyard-live-reply-composer')).toHaveCount(0);
    void row;
  });

  test('Esc on empty composer closes immediately', async ({ page }) => {
    await seedPinAndOpenReply(page);
    const rowWrap = page.locator('#commentsPanelBody .hunkyard-live-comment-row-wrap').first();
    await rowWrap.locator('.hunkyard-live-reply-textarea').press('Escape');
    await expect(rowWrap.locator('.hunkyard-live-reply-composer')).toHaveCount(0);
  });
});

test('comments panel fits after resizing and leaves the page usable', async ({ page }) => {
  await waitForAgentReady(page);
  await page.evaluate(() => {
    const shared = (window as unknown as {
      hunkyard: { shared: { setSetting: (key: string, value: number) => void } };
    }).hunkyard.shared;
    shared.setSetting('live_commentsPanelWidth', 540);
  });
  await page.setViewportSize({ width: 375, height: 812 });
  await page.reload();
  await waitForAgentReady(page);
  const panel = page.locator('#commentsPanel');
  await expect(page.locator('#commentCount')).toBeInViewport();
  await expect(page.locator('#hunkyardLiveIframe')).toBeVisible();
  await expect.poll(async () => {
    const frame = await page.locator('.hunkyard-live-iframe-pane').boundingBox();
    const box = await panel.boundingBox();
    return frame && box ? frame.y + frame.height <= box.y + 1 : false;
  }).toBe(true);
  await expect.poll(async () => (await panel.boundingBox())?.width).toBeLessThanOrEqual(375);
  await page.locator('#commentCount').click();
  await expect(panel).toBeHidden();
  await expect(page.locator('#hunkyardLiveIframe')).toBeVisible();

  await page.setViewportSize({ width: 850, height: 900 });
  await page.locator('#commentCount').click();
  await expect(panel).toBeVisible();
  await page.locator('#commentCount').click();
  await expect(panel).toBeHidden();
  await expect(page.locator('#hunkyardLiveIframe')).toBeVisible();
});

test('live comment composer is usable in landscape', async ({ page, request }) => {
  await clearAllLivePins(request);
  await page.setViewportSize({ width: 812, height: 375 });
  await openPinComposer(page);
  await page.locator('.hunkyard-live-composer-body').fill('Landscape comment');
  const save = page.locator('.hunkyard-live-composer-save');
  await expect(page.locator('#commentsPanel')).toHaveCSS('overflow-y', 'auto');
  await save.scrollIntoViewIfNeeded();
  await save.click();
  await expect(page.locator('#commentsPanelBody')).toContainText('Landscape comment');
});
