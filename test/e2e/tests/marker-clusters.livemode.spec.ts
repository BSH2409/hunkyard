import { test, expect } from '@playwright/test';
import {
  clearAllLivePins, enterPinMode, exitPinMode, getIframe, PIN_TARGET, waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => { await clearAllLivePins(request); });

test('overlapping Browse markers expose every target by pointer and keyboard', async ({ page, request }) => {
  const pinIDs: string[] = [];
  for (const selector of [PIN_TARGET, '#secondary-btn']) {
    for (let index = 0; index < 6; index++) {
      const response = await request.post('/api/file/comments?path=%2F', { data: {
        body: 'Dense feedback ' + (pinIDs.length + 1),
        start_new_thread: true,
        dom_anchor: { pathname: '/', css_selector: selector, tag_chain: ['BUTTON'] },
      } });
      await expect(response).toBeOK();
      pinIDs.push((await response.json()).id);
    }
  }

  await waitForAgentReady(page);
  const frame = getIframe(page);
  const clusters = frame.getByRole('button', { name: /overlapping markers/ });
  const singleMarkers = frame.locator('.hunkyard-live-marker[data-pin-id]:visible');
  const picker = frame.getByRole('group', { name: 'Overlapping markers' });
  await expect(clusters).toHaveCount(0);
  await expect(singleMarkers).toHaveCount(12);
  await exitPinMode(page);
  await expect(clusters).toHaveCount(1);
  await expect(clusters).toHaveAccessibleName('8 overlapping markers');
  await expect.poll(() => frame.locator('.hunkyard-live-marker:visible').evaluateAll(markers => markers.every(marker => {
    const rect = marker.getBoundingClientRect();
    return document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2) === marker;
  }))).toBe(true);

  const directIDs = await singleMarkers.evaluateAll(markers => markers.map(marker => marker.getAttribute('data-pin-id')));
  const clusteredIDs: string[] = [];
  for (const cluster of await clusters.all()) {
    await cluster.click();
    await expect(picker).toBeVisible();
    const options = picker.getByRole('button');
    const ids = await options.evaluateAll(rows => rows.map(row => row.getAttribute('data-cluster-pin-id')!));
    expect(ids.length).toBeGreaterThan(1);
    clusteredIDs.push(...ids);
    await expect(options.first()).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(picker).toBeHidden();
    await expect(cluster).toBeFocused();

    for (const [index, id] of ids.entries()) {
      if (index === 0) {
        await cluster.click();
        await options.first().click();
      } else {
        await cluster.press('Enter');
        await expect(options.first()).toBeFocused();
        for (let step = 0; step < index; step++) await page.keyboard.press('Tab');
        await expect(options.nth(index)).toBeFocused();
        await page.keyboard.press('Enter');
      }
      await expect(page).toHaveURL(new RegExp('#pin=' + id + '$'));
      await expect(picker).toBeHidden();
    }
  }
  expect([...directIDs, ...clusteredIDs].sort()).toEqual(pinIDs.sort());

  await clusters.first().click();
  await page.getByRole('button', { name: 'Hide markers', exact: true }).click();
  await expect(picker).toBeHidden();
  await expect(clusters).toHaveCount(0);
  await page.getByRole('button', { name: 'Hide markers', exact: true }).click();
  await expect(clusters.first()).toBeVisible();
  await enterPinMode(page);
  await expect(clusters).toHaveCount(0);
  await expect(singleMarkers).toHaveCount(12);
});

test.describe('touch marker clusters', () => {
  test.use({ viewport: { width: 375, height: 812 }, hasTouch: true });

  test('opens the selected secondary target from a cluster', async ({ page, request }) => {
    for (let index = 0; index < 5; index++) {
      await expect(await request.post('/api/file/comments?path=%2F', { data: {
        body: 'Home feedback ' + index,
        start_new_thread: true,
        dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
      } })).toBeOK();
    }
    const response = await request.post('/api/file/comments?path=%2Fdashboard', { data: {
      body: 'Review the dashboard title and the secondary button together.',
      dom_anchor: { pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'] },
      additional_targets: [{
        dom_anchor: { pathname: '/', css_selector: '#secondary-btn', tag_chain: ['BUTTON'], accessible_name: 'Secondary' },
      }],
    } });
    await expect(response).toBeOK();
    const thread = await response.json();
    await waitForAgentReady(page);
    const frame = getIframe(page);
    await frame.locator('#secondary-btn').scrollIntoViewIfNeeded();
    await exitPinMode(page);
    const cluster = frame.getByRole('button', { name: /overlapping markers/ });
    await expect(cluster).toHaveCount(1);
    await cluster.tap();
    const option = frame.getByRole('button', { name: new RegExp('^Comment ' + thread.pin_number + ', Secondary') });
    await expect(option).toBeInViewport({ ratio: 1 });
    await option.tap();
    await expect(page).toHaveURL(new RegExp('#pin=' + thread.id + '&target=' + thread.additional_targets[0].id + '$'));
    await expect(page.locator('#liveRouteName')).toHaveText('/');
    await expect(frame.locator('#secondary-btn')).toHaveClass(/hunkyard-live-pending-highlight/);
  });
});

test('comment text stays out of the reviewed app', async ({ page, request }) => {
  await page.addInitScript(() => {
    const seen: string[] = [];
    (window as unknown as { __seenMessages: string[] }).__seenMessages = seen;
    window.addEventListener('message', (event) => seen.push(JSON.stringify(event.data)));
  });
  for (let index = 0; index < 3; index++) {
    await expect(await request.post('/api/file/comments?path=%2F', { data: {
      body: 'Private wording',
      start_new_thread: true,
      dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
    } })).toBeOK();
  }
  await waitForAgentReady(page);
  await exitPinMode(page);
  const frame = getIframe(page);
  await expect(frame.locator('.hunkyard-live-marker').first()).toBeAttached();
  const messages = await frame.locator('body').evaluate(
    () => (window as unknown as { __seenMessages: string[] }).__seenMessages.join('\n'));
  expect(messages).toContain('set-pins');
  expect(messages).not.toContain('Private wording');
  await expect(frame.locator('#hunkyard-marker-root')).not.toContainText('Private wording');
});
