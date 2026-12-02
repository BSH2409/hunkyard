import { test, expect } from '@playwright/test';
import {
  clearAllLivePins, exitPinMode, getIframe, navigateInIframe, PIN_TARGET, seedLivePin, waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('searches thread numbers, messages, replies and target labels across pages', async ({ page, request }) => {
  await seedLivePin(request, 'Improve the primary action contrast.', {
    pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'], accessible_name: 'Primary control',
  });
  const remote = await request.post('/api/file/comments?path=%2Fdashboard', { data: {
    body: 'Align the heading with the footer.',
    dom_anchor: { pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'] },
    additional_targets: [{ dom_anchor: {
      pathname: '/dashboard', css_selector: '#dash-bottom-action', accessible_name: 'Bottom action', tag_chain: ['BUTTON'],
    } }],
  } });
  await expect(remote).toBeOK();
  const thread = await remote.json();
  await expect(await request.post('/api/comment/' + thread.id + '/replies?path=%2Fdashboard', {
    data: { body: 'Check the violet state too.' },
  })).toBeOK();

  await waitForAgentReady(page);
  const search = page.getByRole('searchbox', { name: 'Search threads' });
  const cards = page.locator('#commentsPanelBody .comment-card');
  await expect(cards).toHaveCount(2);
  await search.fill('#' + thread.pin_number);
  await expect(cards).toHaveText([/Align the heading/]);
  await expect(cards.getByText('#' + thread.pin_number, { exact: true })).toBeVisible();
  await search.fill('CONTRAST');
  await expect(cards).toHaveText([/Improve the primary action contrast/]);
  await search.fill('bottom action');
  await expect(cards).toHaveText([/Align the heading/]);
  await search.fill('primary control');
  await expect(cards).toHaveText([/Improve the primary action contrast/]);
  await search.fill('unknown');
  await expect(page.getByText('No matching threads.')).toBeVisible();
  await expect(search).toBeFocused();
  await search.clear();
  await expect(cards).toHaveCount(2);
  await search.fill('violet');
  await expect(cards).toHaveText([/Align the heading/]);
  await cards.press('Enter');
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  await expect(getIframe(page).locator('#dash-title')).toHaveClass(/hunkyard-live-pending-highlight/);
});

test('Current page includes secondary targets and combines with status and search', async ({ page, request }) => {
  const created = await request.post('/api/file/comments?path=%2F', { data: {
    body: 'Update the spacing on both pages.',
    dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
    additional_targets: [{ dom_anchor: {
      pathname: '/dashboard', css_selector: '#dash-bottom-action', tag_chain: ['BUTTON'],
    } }],
  } });
  await expect(created).toBeOK();
  const thread = await created.json();
  const remote = await seedLivePin(request, 'Spacing around the heading.', {
    pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'],
  });
  await expect(await request.put('/api/comment/' + remote.id + '/resolve?path=%2Fdashboard', {
    data: { resolved: true },
  })).toBeOK();
  const variant = await request.post('/api/file/comments?path=%2Fdashboard', { data: {
    body: 'Spacing on the filtered dashboard.',
    dom_anchor: {
      pathname: '/dashboard', route_variant: '?filter=recent', css_selector: '#dash-title', tag_chain: ['H1'],
    },
  } });
  await expect(variant).toBeOK();

  await page.setViewportSize({ width: 375, height: 812 });
  await waitForAgentReady(page);
  const currentPage = page.getByRole('checkbox', { name: 'Current page' });
  const cards = page.locator('#commentsPanelBody .comment-card');
  await expect(cards).toHaveCount(3);
  await expect(currentPage).toBeInViewport();
  await expect(async () => {
    const status = await page.getByRole('radiogroup', { name: 'Filter comments' }).boundingBox();
    expect(status).not.toBeNull();
    for (const name of ['Unread replies', 'Current page']) {
      const label = page.locator('label').filter({ has: page.getByRole('checkbox', { name }) });
      const box = await label.boundingBox();
      expect(box).not.toBeNull();
      expect(box!.x).toBeGreaterThanOrEqual(status!.x + status!.width);
      expect(box!.y).toBe(status!.y);
      expect(box!.height).toBe(status!.height);
    }
  }).toPass();
  await currentPage.check();
  await expect(cards).toHaveText([/Update the spacing on both pages/]);
  await exitPinMode(page);
  await navigateInIframe(page, '#dash-link', '/dashboard');
  await expect(cards).toHaveCount(2);
  await page.getByRole('radio', { name: /^Resolved/ }).click();
  await expect(cards).toHaveText([/Spacing around the heading/]);
  const search = page.getByRole('searchbox', { name: 'Search threads' });
  await search.fill('both pages');
  await expect(page.getByText('No matching threads.')).toBeVisible();
  await page.getByRole('radio', { name: /^Open/ }).click();
  await expect(cards).toHaveText([/Update the spacing on both pages/]);
  await cards.press('Enter');
  await expect(page).toHaveURL(new RegExp('#pin=' + thread.id + '&target=' + thread.additional_targets[0].id + '$'));
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
});
