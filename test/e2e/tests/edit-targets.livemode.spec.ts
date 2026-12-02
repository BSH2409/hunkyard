import { test, expect } from '@playwright/test';
import { getReviewFilePath, publishFixtureReview } from './helpers';
import { appendAgentReply, clearAllLivePins, exitPinMode, getIframe, navigateInIframe, PIN_TARGET, waitForAgentReady } from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('edits a saved target list across pages and republishes the existing thread', async ({ page, request }) => {
  const created = await request.post('/api/file/comments?path=%2F', { data: {
    body: 'Use consistent wording across these controls.',
    dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
    additional_targets: [
      { dom_anchor: { pathname: '/', css_selector: '#secondary-btn', accessible_name: 'Secondary', tag_chain: ['BUTTON'] } },
      { dom_anchor: { pathname: '/', css_selector: '#dash-link', accessible_name: 'Dashboard link', tag_chain: ['A'] } },
    ],
  } });
  await expect(created).toBeOK();
  const original = await created.json();
  await expect(await request.post('/api/comment/' + original.id + '/replies?path=%2F', {
    data: { body: 'Keep the original reply.' },
  })).toBeOK();
  const first = await publishFixtureReview(request);
  await expect(first).toBeOK();
  const originalBatch = (await first.json()).batch;
  await waitForAgentReady(page);

  await page.getByRole('button', { name: 'Edit targets', exact: true }).click();
  const editor = page.locator('.comment-card').getByRole('dialog', { name: 'Edit thread targets' });
  await expect(editor).toBeVisible();
  await expect(editor.locator('.comment-body + .hunkyard-live-composer-actions').getByRole('button', { name: 'Save targets' })).toBeVisible();
  await editor.getByRole('button', { name: /Remove target.*Dashboard/ }).click();
  const add = editor.getByRole('button', { name: 'Add target', exact: true });
  await expect(add).toBeFocused();
  await appendAgentReply(await getReviewFilePath(request), '/', original.id, 'Review update while editing targets.');
  await expect(page.getByText('Review update while editing targets.', { exact: true })).toBeVisible();
  await expect(add).toBeFocused();
  await expect(editor.getByRole('button', { name: /Remove target.*Dashboard/ })).toHaveCount(0);
  await exitPinMode(page);
  await navigateInIframe(page, '#dash-link', '/dashboard');
  await editor.getByRole('button', { name: 'Add target', exact: true }).click();
  await getIframe(page).locator('#dash-title').click();
  await expect(editor.getByRole('button', { name: /Remove target.*Dashboard.*dashboard/ })).toBeVisible();
  await page.locator('#finishBtn').click();
  await expect(page.getByText('Save or cancel your target edits before submitting the review.')).toBeVisible();
  await editor.getByRole('button', { name: 'Save targets', exact: true }).click();
  await expect(editor).toHaveCount(0);

  const [pin] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(pin).toEqual(expect.objectContaining({
    id: original.id,
    pin_number: original.pin_number,
    body: original.body,
    replies: [
      expect.objectContaining({ body: 'Keep the original reply.' }),
      expect.objectContaining({ body: 'Review update while editing targets.' }),
    ],
    additional_targets: [
      expect.objectContaining({ id: original.additional_targets[0].id }),
      expect.objectContaining({ dom_anchor: expect.objectContaining({ pathname: '/dashboard', css_selector: '#dash-title' }) }),
    ],
  }));
  expect(pin.additional_targets[1].id).not.toBe(original.additional_targets[1].id);
  await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);

  const published = await publishFixtureReview(request);
  await expect(published).toBeOK();
  const batch = (await published.json()).batch;
  const updated = batch.comments.find((comment: { id: string }) => comment.id === original.id);
  expect(updated).toEqual(expect.objectContaining({
    revision: originalBatch.comments.find((comment: { id: string }) => comment.id === original.id).revision,
    pin: expect.objectContaining({
      additional_targets: [
        expect.objectContaining({ selector: '#secondary-btn' }),
        expect.objectContaining({ selector: '#dash-title', route: '/dashboard' }),
      ],
    }),
  }));
});

test('re-anchors a secondary target and keeps its existing link', async ({ page, request }) => {
  const created = await request.post('/api/file/comments?path=%2F', { data: {
    body: 'Update the label in both places.',
    dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
    additional_targets: [{ dom_anchor: {
      pathname: '/dashboard', css_selector: '#dash-title', accessible_name: 'Dashboard', tag_chain: ['H1'],
    } }],
  } });
  await expect(created).toBeOK();
  const pin = await created.json();
  await waitForAgentReady(page);
  await page.getByRole('link', { name: /Show target.*Dashboard/ }).click();
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  const originalLink = page.url();
  await page.getByRole('button', { name: 'Edit targets', exact: true }).click();
  const editor = page.locator('.comment-card').getByRole('dialog', { name: 'Edit thread targets' });
  await editor.getByRole('button', { name: /Re-anchor target.*Dashboard/ }).click();
  await getIframe(page).locator('#dash-bottom-action').click();
  await expect(editor.getByRole('button', { name: /Re-anchor target.*Bottom action/ })).toBeVisible();
  await editor.getByRole('button', { name: 'Save targets', exact: true }).click();
  await expect(editor).toHaveCount(0);

  const [updated] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(updated.additional_targets).toEqual([expect.objectContaining({
    id: pin.additional_targets[0].id,
    dom_anchor: expect.objectContaining({ pathname: '/dashboard', css_selector: '#dash-bottom-action' }),
  })]);
  await page.goto(originalLink);
  await page.reload();
  await expect(getIframe(page).locator('#dash-bottom-action')).toHaveClass(/hunkyard-live-pending-highlight/);
  await expect(page).toHaveURL(originalLink);
});
