import { test, expect } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
import { clearAllLivePins, exitPinMode, getIframe, openPinComposerNoNav, setIframeRoute, waitForAgentReady } from './livemode-helpers';

test.describe('navigation — link, pushState, redirects (Scenarios 10–13)', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('link click in iframe lands on /dashboard', async ({ page }) => {
    await page.goto('/live');
    await waitForAgentReady(page);
    // Default Comment mode intercepts clicks for pinning — Browse first.
    await exitPinMode(page);
    await expect(getIframe(page).locator('#dash-link')).toBeVisible();
    await getIframe(page).locator('#dash-link').click();
    await expect(getIframe(page).locator('#dash-title')).toBeVisible();
    // Chrome breadcrumb updates via route announcer.
    await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  });

  test('pushState on /spa updates breadcrumb to /spa/section', async ({ page }) => {
    await page.goto('/live');
    await waitForAgentReady(page);
    await exitPinMode(page);
    await setIframeRoute(page, '/spa');
    await expect(getIframe(page).locator('#spa-title')).toBeVisible();
    await getIframe(page).locator('#push-btn').click();
    await expect(page.locator('#liveRouteName')).toHaveText('/spa/section');
  });

  test('pins can opt in to query and fragment state and reopen it from a thread link', async ({ page, request }) => {
    await waitForAgentReady(page);
    const frame = getIframe(page);
    const markers = frame.locator('.hunkyard-live-marker');
    const routeConsent = page.getByRole('checkbox', { name: 'Save URL query and fragment with feedback' });
    // Reading the location throws while the page navigates, and expect.poll does not retry a throw.
    const activeVariant = () => frame.locator('body').evaluate(() => location.search + location.hash).catch(() => null);
    for (const [index, variant] of ['?tab=billing#details', '?tab=billing#summary', '?tab=shipping'].entries()) {
      await frame.locator('body').evaluate((_body, suffix) => history.pushState({}, '', '/' + suffix), variant);
      await expect.poll(activeVariant).toBe(variant);
      await expect(markers).toHaveCount(0);
      await openPinComposerNoNav(page, '#primary-btn');
      expect(await activeVariant()).toBe(variant);
      await expect(routeConsent).not.toBeChecked();
      if (index < 2) await routeConsent.check();
      const draft = page.getByRole('textbox', { name: 'Live comment' });
      await draft.fill('Route observation ' + index);
      await page.locator('.hunkyard-live-composer-save').click();
      await expect(draft).toHaveCount(0);
      await expect(markers).toHaveCount(1);
    }

    const saved = await request.get('/api/file/comments?path=%2F');
    await expect(saved).toBeOK();
    const pins = await saved.json() as Array<{ id: string; body: string; dom_anchor: { route_variant?: string } }>;
    expect(pins).toHaveLength(3);
    expect(pins.find(pin => pin.body === 'Route observation 0')?.dom_anchor.route_variant).toBe('?tab=billing#details');
    expect(pins.find(pin => pin.body === 'Route observation 1')?.dom_anchor.route_variant).toBe('?tab=billing#summary');
    expect(pins.find(pin => pin.body === 'Route observation 2')?.dom_anchor.route_variant).toBeUndefined();

    await page.getByText('Route observation 0', { exact: true }).click();
    await expect.poll(activeVariant).toBe('?tab=billing#details');
    await expect(frame.locator('#primary-btn')).toHaveClass(/hunkyard-live-pending-highlight/);
    await expect(markers).toHaveCount(2);

    await page.getByText('Route observation 1', { exact: true }).click();
    await expect.poll(activeVariant).toBe('?tab=billing#summary');
    await expect(page).toHaveURL(new RegExp('#pin=' + pins.find(pin => pin.body === 'Route observation 1')!.id + '$'));
    await expect(markers).toHaveCount(2);

    await page.reload();
    await expect.poll(activeVariant).toBe('?tab=billing#summary');
    await expect(frame.locator('#primary-btn')).toHaveClass(/hunkyard-live-pending-highlight/);
    await expect(markers).toHaveCount(2);

    const published = await publishFixtureReview(request);
    await expect(published).toBeOK();
    const { batch } = await published.json();
    expect(batch.comments.map((comment: { pin?: { route_variant?: string } }) => comment.pin?.route_variant))
      .toEqual(expect.arrayContaining(['?tab=billing#details', '?tab=billing#summary', undefined]));
    await frame.locator('body').evaluate((body) => { body.dataset.beforeRound = 'true'; });
    await expect(await signalRoundComplete(request)).toBeOK();
    await expect(frame.locator('body')).not.toHaveAttribute('data-before-round');
    await expect.poll(activeVariant).toBe('?tab=billing#summary');
    await expect(markers).toHaveCount(2);
  });

  test('same-origin redirect lands on /dashboard via proxy', async ({ page }) => {
    await page.goto('/live');
    await waitForAgentReady(page);
    await exitPinMode(page);
    await setIframeRoute(page, '/redirect-same');
    // Iframe content lands on /dashboard via proxy's same-origin redirect rewrite.
    await expect(getIframe(page).locator('#dash-title')).toBeVisible();
  });

  test('chrome breadcrumb reflects post-redirect path', async ({ page }) => {
    await waitForAgentReady(page);
    await exitPinMode(page);
    await setIframeRoute(page, '/redirect-same');
    await expect(getIframe(page).locator('#dash-title')).toBeVisible();
    await expect(page.locator('#liveRouteName')).toHaveText('/dashboard', { timeout: 10_000 });
  });

  test('cross-origin redirect offers to open the page in a new tab', async ({ page }) => {
    await waitForAgentReady(page);
    await exitPinMode(page);
    await setIframeRoute(page, '/redirect-cross');
    const notice = page.locator('.hunkyard-live-redirect-notice');
    await expect(notice).toBeVisible({ timeout: 10_000 });
    await expect(notice.locator('.hunkyard-live-redirect-open')).toBeVisible();
  });
});
