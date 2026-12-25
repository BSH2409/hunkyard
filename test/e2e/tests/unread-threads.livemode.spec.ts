import { test, expect } from '@playwright/test';
import { readFile } from 'node:fs/promises';
import { getReviewFilePath } from './helpers';
import {
  appendAgentReply, clearAllLivePins, clickInIframe, exitPinMode, PIN_TARGET, seedLivePin, waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('Expand all leaves replies unread and every matching thread in the list', async ({ page, request }) => {
  const cards = page.locator('#commentsPanelBody .comment-card');
  await waitForAgentReady(page);
  for (const [body, selector] of [['First', PIN_TARGET], ['Second', '#secondary-btn']]) {
    const pin = await seedLivePin(request, body, { pathname: '/', css_selector: selector, tag_chain: ['BUTTON'] });
    await appendAgentReply(request, '/', pin.id, 'Done: ' + body);
  }
  await expect(cards.getByText('Unread replies', { exact: true })).toHaveCount(2);
  await page.getByRole('button', { name: 'Collapse all' }).click();
  await page.getByRole('checkbox', { name: 'Unread replies' }).check();
  await expect(cards).toHaveCount(2);

  await page.getByRole('button', { name: 'Expand all' }).click();
  await expect(page.getByRole('button', { name: 'Collapse all' })).toBeVisible();
  await expect(cards).toHaveCount(2);
  for (const text of ['Done: First', 'Done: Second']) await expect(cards.getByText(text, { exact: true })).toBeVisible();
  await expect(cards.getByRole('button', { name: 'Collapse comment' })).toHaveCount(2);
});

test('tracks agent replies across pages and reloads while leaving reviewer replies read', async ({ page, request }) => {
  const home = await seedLivePin(request, 'Home thread', {
    pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'],
  });
  const dashboard = await seedLivePin(request, 'Dashboard thread', {
    pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'],
  });
  const reviewer = await seedLivePin(request, 'Reviewer thread', {
    pathname: '/', css_selector: '#secondary-btn', tag_chain: ['BUTTON'],
  });
  await expect(await request.post('/api/comment/' + reviewer.id + '/replies?path=%2F', {
    data: { body: 'A reviewer follow-up.', author: 'Codex' },
  })).toBeOK();
  await expect(await request.put('/api/comment/' + dashboard.id + '/resolve?path=%2Fdashboard', {
    data: { resolved: true },
  })).toBeOK();

  const reviewFile = await getReviewFilePath(request);
  await expect(async () => {
    expect(await readFile(reviewFile, 'utf8')).toContain('A reviewer follow-up.');
  }).toPass();
  await page.setViewportSize({ width: 375, height: 812 });
  await waitForAgentReady(page);

  const cards = page.locator('#commentsPanelBody .comment-card');
  const homeCard = cards.filter({ hasText: 'Home thread' });
  const dashboardCard = cards.filter({ hasText: 'Dashboard thread' });
  const unread = page.getByRole('checkbox', { name: 'Unread replies' });
  const next = page.getByRole('button', { name: 'Next unread' });
  const previous = page.getByRole('button', { name: 'Previous unread' });
  const unreadBadges = cards.getByText('Unread replies', { exact: true }).filter({ visible: true });
  await expect(cards).toHaveCount(3);
  await expect(next).toBeDisabled();
  await expect(previous).toBeDisabled();
  await appendAgentReply(request, '/', home.id, 'The home action is fixed.');
  await expect(homeCard.getByText('Unread replies', { exact: true })).toBeVisible();
  await appendAgentReply(request, '/dashboard', dashboard.id, 'The dashboard heading is fixed.');
  await expect(unreadBadges).toHaveCount(2);
  await expect(unread).toBeInViewport();
  await expect(previous).toBeEnabled();
  await expect(page.locator('.comments-panel-header-row2').getByRole('checkbox', { name: 'Unread replies' })).toBeVisible();

  await waitForAgentReady(page);
  await expect(unreadBadges).toHaveCount(2);
  await unread.check();
  await expect(cards).toHaveCount(2);
  await homeCard.press('Enter');
  await expect(unreadBadges).toHaveCount(1);
  await expect(homeCard.getByText('The home action is fixed.', { exact: true })).toBeVisible();

  const currentPage = page.getByRole('checkbox', { name: 'Current page' });
  await currentPage.check();
  await expect(next).toBeDisabled();
  await currentPage.uncheck();
  await expect(next).toBeEnabled();
  await expect(next).toHaveAttribute('aria-keyshortcuts', 'u');
  await next.press('u');
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  await expect(dashboardCard.getByText('The dashboard heading is fixed.', { exact: true })).toBeVisible();
  await expect(dashboardCard).toBeFocused();
  await expect(unreadBadges).toHaveCount(0);
  await expect(cards).toHaveCount(1);
  await expect(next).toBeDisabled();

  await waitForAgentReady(page);
  await expect(cards).toHaveCount(3);
  await expect(unreadBadges).toHaveCount(0);
  await appendAgentReply(request, '/', home.id, 'One more update on the home action.');
  await expect(homeCard.getByText('Unread replies', { exact: true })).toBeVisible();
  await expect(unreadBadges).toHaveCount(1);
  await appendAgentReply(request, '/dashboard', dashboard.id, 'One more dashboard update.');
  await expect(unreadBadges).toHaveCount(2);
  const search = page.getByRole('searchbox', { name: 'Search threads' });
  await search.fill('Dashboard thread');
  await expect(cards).toHaveCount(1);
  await expect(previous).toBeEnabled();
  await expect(previous).toHaveAttribute('aria-keyshortcuts', 'Shift+U');
  await previous.press('Shift+U');
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  await expect(dashboardCard).toBeFocused();
  await expect(unreadBadges).toHaveCount(0);
  await search.clear();
  await expect(unreadBadges).toHaveCount(1);
  await page.setViewportSize({ width: 1280, height: 800 });
  await waitForAgentReady(page);
  await expect(page.locator('#liveRouteName')).toHaveText('/');
  await exitPinMode(page);
  await clickInIframe(page, '.hunkyard-live-marker[data-pin-id="' + home.id + '"]');
  await expect(unreadBadges).toHaveCount(0);
  await expect(homeCard.getByText('One more update on the home action.', { exact: true })).toBeVisible();
  await unread.check();
  await expect(page.getByText('No unread replies.', { exact: true })).toBeVisible();
});
