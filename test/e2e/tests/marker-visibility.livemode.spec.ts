import { test, expect } from '@playwright/test';
import {
  clearAllLivePins, enterPinMode, getIframe, openPinComposerNoNav, PIN_TARGET, seedLivePin, waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => { await clearAllLivePins(request); });

test('hides markers across routes and reloads while keeping review actions available', async ({ page, request }) => {
  const home = await seedLivePin(request, 'Check the home action.', {
    pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'],
  });
  const remote = await seedLivePin(request, 'Check the dashboard heading.', {
    pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'],
  });
  await waitForAgentReady(page);
  await page.evaluate(() => {
    const { hunkyard } = window as unknown as { hunkyard: { shared: { setSetting: (key: string, value: boolean) => void } } };
    hunkyard.shared.setSetting('live_hideMarkers', true);
  });
  await page.reload();
  const toggle = page.getByRole('button', { name: 'Hide markers', exact: true });
  const marks = getIframe(page).locator('.hunkyard-live-marker');
  await expect(marks).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await toggle.press('Enter');
  await expect(toggle).toBeFocused();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect(marks).toBeHidden();

  await openPinComposerNoNav(page, '#secondary-btn');
  await page.getByRole('textbox', { name: 'Live comment' }).fill('A new comment with the markers hidden.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(page.getByText('A new comment with the markers hidden.', { exact: true })).toBeVisible();

  const remoteCard = page.locator('.comment-card[data-id="' + remote.id + '"]');
  await remoteCard.press('Enter');
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  const heading = getIframe(page).locator('#dash-title');
  await expect(heading).toHaveClass(/hunkyard-live-pending-highlight/);
  const remoteMarker = getIframe(page).locator('.hunkyard-live-marker[data-pin-id="' + remote.id + '"]');
  await expect(remoteMarker).toBeAttached();
  await expect(remoteMarker).toBeHidden();
  await expect.poll(() => page.evaluate(id => {
    const events = (window as unknown as { __hunkyardLiveMessages: { type: string; pin_id?: string }[] })
      .__hunkyardLiveMessages;
    return events.some(event => event.type === 'pin-resolution-result' && event.pin_id === id);
  }, remote.id)).toBe(true);

  await page.reload();
  await expect(heading).toHaveClass(/hunkyard-live-pending-highlight/);
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect(remoteMarker).toBeHidden();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await expect(remoteMarker).toBeVisible();

  await page.locator('.comment-card[data-id="' + home.id + '"]').press('Enter');
  await enterPinMode(page);
  await expect(getIframe(page).locator('.hunkyard-live-marker[data-pin-id="' + home.id + '"]')).toBeVisible();
});
