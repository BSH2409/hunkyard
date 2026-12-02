import { test, expect } from '@playwright/test';
import { clearAllLivePins, getIframe } from './livemode-helpers';

test.describe('Settings shortcuts — Live and Preview controller', () => {
  test.beforeEach(async ({ page, request }) => {
    await clearAllLivePins(request);
    await page.goto('/live');
  });

  test('custom shortcut can be set and used from live mode', async ({ page }) => {
    await page.locator('#settingsToggle').click();
    await page.locator('.settings-tab[data-tab="shortcuts"]').click();
    const togglePinMode = page.locator('[data-shortcut-id="toggle_pin_mode"]');
    await expect(togglePinMode).toBeVisible();
    await togglePinMode.click();
    await page.keyboard.press('x');
    await page.keyboard.press('x');
    await expect(page.locator('#liveModeShortcut')).toHaveText('X');
    await page.locator('.settings-overlay').click({ position: { x: 10, y: 10 } });

    // Default launch mode is Comment; switch to Browse so we can assert that
    // the rebound shortcut (X) enters Comment and the old P key does not.
    await page.locator('#liveModeToggle button[data-mode="navigate"]').click();
    await expect(page.locator('#liveModeToggle button[data-mode="pin"]')).not.toHaveClass(/active/);
    await page.keyboard.press('p');
    await expect(page.locator('#liveModeToggle button[data-mode="pin"]')).not.toHaveClass(/active/);
    await page.keyboard.press('x');
    await expect(page.locator('#liveModeToggle button[data-mode="pin"]')).toHaveClass(/active/);

    // The iframe relays safe key details to the chrome, which must resolve
    // the configured binding rather than assuming the default P key.
    await page.locator('#liveModeToggle button[data-mode="navigate"]').click();
    const target = getIframe(page).locator('#primary-btn');
    await target.focus();
    await target.press('p');
    await expect(page.locator('#liveModeToggle button[data-mode="navigate"]')).toHaveClass(/active/);
    await target.press('x');
    await expect(page.locator('#liveModeToggle button[data-mode="pin"]')).toHaveClass(/active/);

    await page.locator('#settingsToggle').click();
    await page.locator('.settings-tab[data-tab="shortcuts"]').click();
    await page.locator('.shortcut-reset-all').click();
  });

  test('shows and runs the Live shortcuts from the review and its iframe', async ({ page }) => {
    const area = page.getByRole('button', { name: 'Area', exact: true });
    await expect(area).toBeEnabled();
    await expect(area).toHaveAttribute('aria-keyshortcuts', 'a');
    await page.keyboard.press('a');
    await expect(area).toHaveAttribute('aria-pressed', 'true');
    await page.keyboard.press('Escape');
    await expect(area).toHaveAttribute('aria-pressed', 'false');
    const sidebar = page.locator('#commentCount');
    await page.keyboard.press('Shift+C');
    await expect(sidebar).toHaveAttribute('aria-expanded', 'false');
    await page.keyboard.press('/');
    const search = page.getByRole('searchbox', { name: 'Search threads' });
    await expect(search).toBeFocused();
    await search.press('r');
    await expect(page.getByRole('button', { name: 'Stop recording' })).toBeHidden();
    await sidebar.focus();
    await page.keyboard.press('m');
    await expect(page.getByRole('button', { name: 'Hide markers' })).toHaveAttribute('aria-pressed', 'true');
    await page.getByRole('button', { name: 'Browse', exact: true }).click();
    const target = getIframe(page).locator('#primary-btn');
    await target.press('r');
    const stop = page.getByRole('button', { name: 'Stop recording' });
    await expect(stop).toHaveAttribute('aria-keyshortcuts', 'r');
    await page.keyboard.press('r');
    await expect(stop).toBeHidden();
  });
});
