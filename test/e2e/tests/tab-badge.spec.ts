import { test, expect, type Page } from '@playwright/test';
import { clearAllComments, signalRoundComplete } from './helpers';

const BADGE_PREFIX = '● ';

async function setVisibility(page: Page, visible: boolean) {
  await page.evaluate((isVisible) => {
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => (isVisible ? 'visible' : 'hidden'),
    });
    Object.defineProperty(document, 'hidden', {
      configurable: true,
      get: () => !isVisible,
    });
    document.dispatchEvent(new Event('visibilitychange'));
  }, visible);
}

test.describe('Tab-Ready Indicator', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('round-complete badges a hidden tab, the badge clears when the tab becomes visible, and set/clear are idempotent', async ({ page, request }) => {
    // ?test exposes the tab-badge test hook; wait for it so listeners are wired.
    await page.goto('/?test');
    await expect(page.locator('.loading')).toBeHidden();
    await page.waitForFunction(() => !!(window as unknown as { __hunkyardTabBadge?: unknown }).__hunkyardTabBadge);
    expect((await page.title()).startsWith(BADGE_PREFIX)).toBe(false);

    await setVisibility(page, false);
    await signalRoundComplete(request);
    await expect.poll(() => page.title()).toMatch(new RegExp('^' + BADGE_PREFIX));

    await setVisibility(page, true);
    await expect.poll(() => page.title()).not.toMatch(new RegExp('^' + BADGE_PREFIX));

    const title = await page.title();
    const prefixed = await page.evaluate(() => {
      const api = (window as unknown as { __hunkyardTabBadge: { set: () => void; clear: () => void } }).__hunkyardTabBadge;
      api.set();
      api.set();
      const afterSet = document.title;
      api.clear();
      api.clear();
      api.set();
      api.clear();
      return { afterSet, afterClear: document.title };
    });
    expect(prefixed.afterSet).toBe(BADGE_PREFIX + title);
    expect(prefixed.afterClear).toBe(title);
  });
});
