import { test, expect } from '@playwright/test';
import { clearAllLivePins, openPinComposer, waitForAgentReady } from './livemode-helpers';
import { publishFixtureReview, signalRoundComplete } from './helpers';

test.describe('live-mode round transition', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('round-complete reloads the proxied iframe', async ({ page, request }) => {
    await waitForAgentReady(page);

    // `framenavigated` fires on initial load too — count from a baseline so we
    // only assert on the bump-driven reload.
    const proxyNavigations: string[] = [];
    page.on('framenavigated', (frame) => {
      if (frame === page.mainFrame()) return;
      proxyNavigations.push(frame.url());
    });

    const baseline = proxyNavigations.length;

    const resp = await signalRoundComplete(request);
    expect(resp.ok()).toBeTruthy();

    await expect.poll(
      () => proxyNavigations.length,
      { timeout: 10_000 },
    ).toBeGreaterThan(baseline);
  });

  test('round-complete refreshes the comment panel against the post-bump list', async ({ page, request }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('round one pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);

    const row = page.locator('#commentsPanelBody .hunkyard-live-comment-row').first();
    const pinId = await row.getAttribute('data-comment-id');
    expect(pinId).toBeTruthy();

    const reply = await request.post(
      `/api/comment/${pinId}/replies?path=%2F`,
      { data: { body: 'reply before round bump' } },
    );
    expect(reply.ok()).toBeTruthy();

    // Confirm the reply landed in the panel via SSE before bumping the
    // round — otherwise we can't tell whether a missing post-bump reply
    // means "carry-forward dropped it" or "SSE never rendered it".
    const replyRow = page.locator(
      '#commentsPanelBody .hunkyard-live-comment-replies .hunkyard-live-comment-reply',
    ).first();
    await expect(replyRow).toBeVisible();
    await expect(replyRow.locator('.reply-body')).toContainText('reply before round bump');

    // The carry-forward pipeline reloads PreviousComments from disk in
    // handleRoundCompleteFiles. Without this, SignalRoundComplete cancels the
    // debounced write and replies posted just before the bump are dropped.
    const finish = await publishFixtureReview(request);
    expect(finish.ok()).toBeTruthy();

    await signalRoundComplete(request);

    // live-round-start reloads the iframe — clear stale agent-ready so the
    // poll below observes the post-bump handshake, not the pre-bump one.
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });

    await expect.poll(async () => {
      const text = await page.locator('#liveRoundCounter').textContent();
      const m = text?.match(/Round #(\d+)/);
      return m ? parseInt(m[1], 10) > 1 : false;
    }, { timeout: 15_000 }).toBe(true);

    // Iframe reload must settle before panel assertions — on Windows the
    // comment re-render can race with a still-navigating proxy frame.
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
          .__hunkyardLiveMessages;
        return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
      }),
      { timeout: 15_000 },
    ).toBe(true);

    await expect.poll(async () => {
      const r = await request.get('/api/file/comments?path=%2F');
      if (!r.ok()) return false;
      const comments = await r.json() as Array<{ replies?: Array<{ body: string }> }>;
      const pin = comments[0];
      return pin?.replies?.some((rep) => rep.body.includes('reply before round bump')) ?? false;
    }, { timeout: 15_000 }).toBe(true);

    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(1);
    await expect(
      page.locator('#commentsPanelBody .hunkyard-live-comment-replies .reply-body'),
    ).toContainText('reply before round bump');
  });
});
