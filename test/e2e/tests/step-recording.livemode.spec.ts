import { test, expect, type Page } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
import {
  clearAllLivePins, enterPinMode, exitPinMode, getIframe, openPinComposerNoNav,
  setIframeRoute, waitAgentReadyAfterRoute, waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => { await clearAllLivePins(request); });

async function openRecordingFixture(page: Page) {
  await waitForAgentReady(page);
  await setIframeRoute(page, '/step-recording?token=fixture-secret#private');
  await waitAgentReadyAfterRoute(page);
  await exitPinMode(page);
  return getIframe(page);
}

test('reviews an opt-in modal dismissal trace without recording typed values', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const frame = await openRecordingFixture(page);
  const open = frame.getByRole('button', { name: 'Open sample dialog' });
  const dialog = frame.getByRole('dialog', { name: 'Sample dialog' });
  const field = frame.locator('#private-field');
  const record = page.getByRole('button', { name: 'Record steps', exact: true });
  await expect(record).toBeInViewport({ ratio: 1 });

  await open.click();
  await expect(dialog).toBeVisible();
  await field.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('button', { name: 'Preview steps' })).toBeHidden();

  await record.click();
  await open.click();
  await expect(field).toBeFocused();
  await field.pressSequentially('typed-secret');
  await field.press('Escape');
  await expect(dialog).toBeHidden();
  await page.getByRole('button', { name: 'Stop recording', exact: true }).click();
  const preview = page.getByRole('dialog', { name: 'Recorded steps' });
  await expect(preview.getByRole('listitem')).toContainText([
    'Click · dialog opener',
    'Focus · password field',
    'Escape · password field',
  ]);
  await expect(preview).not.toContainText(/typed-secret|fixture-secret|private-field|Open sample dialog/);
  await preview.getByRole('button', { name: 'Close', exact: true }).click();
  const reopen = page.getByRole('button', { name: 'Preview steps', exact: true });
  await expect(reopen).toBeFocused();
  await reopen.click();
  await preview.getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(preview).toBeHidden();
  await expect(record).toBeFocused();
});

test('attaches the reviewed recording to exactly one saved and published comment', async ({ page, request }) => {
  const frame = await openRecordingFixture(page);
  await page.getByRole('button', { name: 'Record steps', exact: true }).click();
  await frame.locator('#open-dialog').click();
  const field = frame.locator('#private-field');
  await field.pressSequentially('typed-secret');
  await field.press('Escape');

  await enterPinMode(page);
  await openPinComposerNoNav(page, '#open-dialog');
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Restore focus when the dialog closes.');
  await page.getByRole('button', { name: 'Review recorded steps', exact: true }).click();
  const preview = page.getByRole('dialog', { name: 'Recorded steps' });
  await preview.getByRole('button', { name: 'Attach steps', exact: true }).click();
  await expect(draft).toBeFocused();
  await expect(page.getByRole('button', { name: 'Remove recorded steps' })).toBeVisible();
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Live comment' })).toHaveCount(0);
  const [saved] = await (await request.get('/api/file/comments?path=%2Fstep-recording')).json();
  expect(saved.recorded_steps).toContainEqual({ action: 'Escape', target: 'password field' });
  expect(JSON.stringify(saved.recorded_steps)).not.toMatch(/typed-secret|fixture-secret|private-field/);

  const published = await publishFixtureReview(request);
  await expect(published).toBeOK();
  const { batch } = await published.json();
  expect(batch.comments).toHaveLength(1);
  expect(batch.comments[0].recorded_steps).toEqual(saved.recorded_steps);
  await expect(await signalRoundComplete(request)).toBeOK();
  await expect.poll(async () => (await (await request.get('/api/session')).json()).review_round).toBe(batch.round + 1);
  await page.reload();
  const card = page.locator('.comment-card[data-id="' + saved.id + '"]');
  await card.getByText('Recorded steps', { exact: true }).click();
  await expect(card.getByText('Escape · password field', { exact: true })).toBeVisible();
});

test('clears an attachment when it is removed or its draft is cancelled', async ({ page, request }) => {
  const frame = await openRecordingFixture(page);
  const review = page.getByRole('button', { name: 'Review recorded steps', exact: true });
  const remove = page.getByRole('button', { name: 'Remove recorded steps' });
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  const attach = page.getByRole('dialog', { name: 'Recorded steps' }).getByRole('button', { name: 'Attach steps' });

  for (const discard of ['cancel draft', 'remove attachment']) {
    await exitPinMode(page);
    await page.getByRole('button', { name: 'Record steps', exact: true }).click();
    await frame.getByRole('button', { name: 'Repeat action' }).click();
    await enterPinMode(page);
    await openPinComposerNoNav(page, '#open-dialog');
    await expect(remove).toBeHidden();
    await draft.fill('Keep this feedback.');
    await review.click();
    await attach.click();
    await expect(remove).toBeVisible();
    if (discard === 'cancel draft') {
      await page.getByRole('button', { name: 'Cancel', exact: true }).click();
      await openPinComposerNoNav(page, '#open-dialog');
      await expect(remove).toBeHidden();
      await expect(review).toBeHidden();
      await page.getByRole('button', { name: 'Cancel', exact: true }).click();
    } else {
      await remove.click();
      await expect(draft).toHaveValue('Keep this feedback.');
      await expect(remove).toBeHidden();
      await page.getByRole('button', { name: 'Comment', exact: true }).click();
    }
  }
  await expect(draft).toHaveCount(0);
  const saved = await (await request.get('/api/file/comments?path=%2Fstep-recording')).json();
  expect(saved).toHaveLength(1);
  expect(saved[0]).not.toHaveProperty('recorded_steps');
});

test('rejects caller-supplied sensitive step text', async ({ request }) => {
  const response = await request.post('/api/file/comments?path=%2Fstep-recording', { data: {
    body: 'Check modal dismissal.',
    dom_anchor: { pathname: '/step-recording', css_selector: '#open-dialog', tag_chain: ['BUTTON'] },
    recorded_steps: [{ action: 'Focus', target: '#private-field?token=fixture-secret' }],
  } });
  expect(response.status()).toBe(400);
});

test('stops at the step and time limits and keeps previews only in the tab', async ({ page }) => {
  const frame = await openRecordingFixture(page);
  const record = page.getByRole('button', { name: 'Record steps', exact: true });
  const repeat = frame.getByRole('button', { name: 'Repeat action' });
  await record.click();
  for (let index = 0; index < 55; index++) await repeat.click();
  const previewButton = page.getByRole('button', { name: 'Preview steps', exact: true });
  await previewButton.click();
  const preview = page.getByRole('dialog', { name: 'Recorded steps' });
  await expect(preview.getByRole('listitem')).toHaveCount(50);
  await preview.getByRole('button', { name: 'Discard', exact: true }).click();

  await page.clock.install();
  await record.click();
  await page.clock.fastForward(30_001);
  await expect(previewButton).toBeVisible();
  await previewButton.click();
  await expect(preview.getByText('No steps recorded.', { exact: true })).toBeVisible();
  await page.reload();
  await exitPinMode(page);
  await expect(record).toBeVisible();
  await expect(previewButton).toBeHidden();
});
