import { test, expect } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
import { clearAllLivePins, getIframe, openPinComposerNoNav, PIN_TARGET, waitForAgentReady } from './livemode-helpers';

test.beforeEach(async ({ request }) => { await clearAllLivePins(request); });

test('links a resolved thread across pages without delivering it again', async ({ page, context, request }) => {
  const response = await request.post('/api/file/comments?path=%2Fdashboard', { data: {
    body: 'Original dashboard feedback.',
    dom_anchor: { pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'] },
  } });
  await expect(response).toBeOK();
  const original = await response.json();
  const otherResponse = await request.post('/api/file/comments?path=%2Fdashboard', { data: {
    body: 'Check the dashboard footer.',
    dom_anchor: { pathname: '/dashboard', css_selector: '#dash-bottom-action', tag_chain: ['BUTTON'] },
  } });
  await expect(otherResponse).toBeOK();
  const other = await otherResponse.json();
  await expect(await publishFixtureReview(request)).toBeOK();
  await expect(await request.put('/api/comment/' + original.id + '/resolve?path=%2Fdashboard', {
    data: { resolved: true },
  })).toBeOK();

  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.setViewportSize({ width: 375, height: 812 });
  await waitForAgentReady(page);
  const originalCard = page.locator('.comment-card[data-id="' + original.id + '"]');
  await originalCard.getByRole('button', { name: 'Copy link', exact: true }).click();
  const copied = await page.evaluate(() => navigator.clipboard.readText());
  expect(new URL(copied).hash).toBe('#pin=' + original.id);
  expect(new URL(copied).pathname).toBe('/live');

  await openPinComposerNoNav(page, PIN_TARGET);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Apply the same fix to the home page.');
  const linkThread = page.getByRole('button', { name: 'Link thread', exact: true });
  const picker = page.getByRole('combobox', { name: 'Related thread' });
  await linkThread.click();
  await picker.selectOption(original.id);
  await expect(page.getByRole('button', { name: 'Remove link to thread #' + original.pin_number })).toBeVisible();
  await linkThread.click();
  await expect(picker.locator('option[value="' + original.id + '"]')).toHaveCount(0);
  await picker.selectOption(other.id);
  const removeOther = page.getByRole('button', { name: 'Remove link to thread #' + other.pin_number });
  await removeOther.click();
  await expect(removeOther).toHaveCount(0);
  await linkThread.click();
  await picker.selectOption(other.id);
  await waitForAgentReady(page);
  await openPinComposerNoNav(page, PIN_TARGET);
  await expect(draft).toHaveValue('Apply the same fix to the home page.');
  await expect(removeOther).toBeVisible();
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);

  const [created] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(created.related_thread_ids).toEqual([original.id, other.id]);
  const [resolved] = await (await request.get('/api/file/comments?path=%2Fdashboard')).json();
  expect(resolved).toMatchObject({ id: original.id, resolved: true });
  const published = await publishFixtureReview(request);
  await expect(published).toBeOK();
  const { batch } = await published.json();
  expect(batch.comments.map((comment: { id: string }) => comment.id)).toEqual([created.id]);
  expect(batch.comments[0].related_thread_ids).toEqual([original.id, other.id]);
  await expect(await signalRoundComplete(request)).toBeOK();
  await expect.poll(async () => (await (await request.get('/api/session')).json()).review_round).toBe(batch.round + 1);
  await expect.poll(async () => {
    const [carried] = await (await request.get('/api/file/comments?path=%2F')).json();
    return carried?.related_thread_ids;
  }).toEqual([original.id, other.id]);

  await waitForAgentReady(page);
  await page.getByRole('searchbox', { name: 'Search threads' }).fill('same fix');
  await expect(page.locator('#commentsPanelBody .comment-card')).toHaveCount(1);
  await page.getByRole('link', { name: 'Thread #' + original.pin_number, exact: true }).click();
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  await expect(getIframe(page).locator('#dash-title')).toHaveClass(/hunkyard-live-pending-highlight/);
  await expect(page.getByText('Original dashboard feedback.', { exact: true })).toBeVisible();
  const copyTab = await context.newPage();
  await copyTab.goto(copied);
  await expect(getIframe(copyTab).locator('#dash-title')).toHaveClass(/hunkyard-live-pending-highlight/);
  await copyTab.close();
  await expect(await request.delete('/api/comment/' + other.id + '?path=%2Fdashboard')).toBeOK();
  await expect(page.getByText('Unavailable thread', { exact: true })).toBeVisible();
});

test('rejects a missing or duplicate related thread without creating a pin', async ({ request }) => {
  const response = await request.post('/api/file/comments?path=%2F', { data: {
    body: 'Original home feedback.',
    dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
  } });
  await expect(response).toBeOK();
  const original = await response.json();
  for (const related_thread_ids of [['c_missing'], [original.id, original.id]]) {
    const rejected = await request.post('/api/file/comments?path=%2F', { data: {
      body: 'Invalid thread reference.',
      dom_anchor: { pathname: '/', css_selector: '#secondary-btn', tag_chain: ['BUTTON'] },
      related_thread_ids,
    } });
    expect(rejected.status()).toBe(400);
  }
  const pins = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(pins.map((pin: { id: string }) => pin.id)).toEqual([original.id]);
});
