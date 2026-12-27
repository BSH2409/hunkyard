import { test, expect, type Page } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
import {
  clearAllLivePins, exitPinMode, getIframe,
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
  await expect(record).toHaveText('RecordR');
  await expect(record).toHaveAttribute('title', 'Record steps (R)');
  await expect(record.locator('svg[aria-hidden="true"] circle')).toHaveCount(1);

  await open.click();
  await expect(dialog).toBeVisible();
  await field.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('button', { name: 'Preview steps' })).toBeHidden();

  await record.click();
  const stop = page.getByRole('button', { name: 'Stop recording', exact: true });
  await expect(stop).toHaveAttribute('title', 'Stop recording (R)');
  await expect(stop.locator('svg[aria-hidden="true"] rect')).toHaveCount(1);
  await expect(stop).toBeFocused();
  await expect(stop).toHaveText('StopR');
  await open.click();
  await expect(field).toBeFocused();
  await field.pressSequentially('typed-secret');
  await field.press('Escape');
  await expect(dialog).toBeHidden();
  await frame.getByRole('link', { name: 'Domain registry' }).click();
  await frame.getByRole('link', { name: 'example.com?token=fixture-secret' }).click();
  await stop.click();
  const draft = page.getByRole('dialog', { name: 'New live pin' });
  await draft.getByText(/^Recording 1 · /).click();
  await expect(draft.getByRole('listitem')).toContainText([
    'Click · Open sample dialog',
    'Focus · password field',
    'Escape · password field',
    'Click · Domain registry',
    'Click · link',
  ]);
  await expect(draft).not.toContainText(/typed-secret|fixture-secret|private-field|Private value/);
  await draft.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(draft).toBeHidden();
  await expect(record).toBeFocused();
});

test('publishes two recordings on one comment and keeps its target when recording more', async ({ page, request }) => {
  const frame = await openRecordingFixture(page);
  await page.getByRole('button', { name: 'Record steps', exact: true }).click();
  await frame.locator('#open-dialog').click();
  const field = frame.locator('#private-field');
  await field.pressSequentially('typed-secret');
  await field.press('Escape');

  await page.getByRole('button', { name: 'Stop recording', exact: true }).click();
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await expect(draft).toBeFocused();
  await draft.fill('Restore focus when the dialog closes.');
  await page.getByRole('button', { name: 'Choose element', exact: true }).click();
  await frame.locator('#open-dialog').click();
  await expect(draft).toBeFocused();
  await expect(draft).toHaveValue('Restore focus when the dialog closes.');
  await page.getByRole('button', { name: 'Record more', exact: true }).click();
  await frame.getByRole('button', { name: 'Repeat action' }).click();
  await page.getByRole('button', { name: 'Stop recording', exact: true }).click();
  await expect(draft).toBeFocused();
  await expect(draft).toHaveValue('Restore focus when the dialog closes.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Live comment' })).toHaveCount(0);
  const [saved] = await (await request.get('/api/file/comments?path=%2Fstep-recording')).json();
  expect(saved.dom_anchor.css_selector).toBe('#open-dialog');
  expect(saved.step_recordings).toHaveLength(2);
  expect(saved.step_recordings[0]).toContainEqual({ action: 'Click', target: 'dialog opener', label: 'Open sample dialog' });
  expect(saved.step_recordings[0]).toContainEqual({ action: 'Escape', target: 'password field' });
  expect(JSON.stringify(saved.step_recordings)).not.toMatch(/typed-secret|fixture-secret|private-field/);

  const published = await publishFixtureReview(request);
  await expect(published).toBeOK();
  const { batch } = await published.json();
  expect(batch.comments).toHaveLength(1);
  expect(batch.comments[0].step_recordings).toEqual(saved.step_recordings);
  await expect(await signalRoundComplete(request)).toBeOK();
  await expect.poll(async () => (await (await request.get('/api/session')).json()).review_round).toBe(batch.round + 1);
  await page.reload();
  const card = page.locator('.comment-card[data-id="' + saved.id + '"]');
  await card.getByText(/^Recording 1 · /).click();
  await expect(card.getByText('Escape · password field', { exact: true })).toBeVisible();
});

test('removes one recording and saves the other with a mobile area pin', async ({ page, request }) => {
  await page.setViewportSize({ width: 320, height: 844 });
  const frame = await openRecordingFixture(page);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  const stop = page.getByRole('button', { name: 'Stop recording', exact: true });
  await page.getByRole('button', { name: 'Record steps', exact: true }).click();
  await expect(stop).toBeInViewport({ ratio: 1 });
  await frame.getByRole('button', { name: 'Repeat action' }).click();
  await stop.click();
  await draft.fill('Check the space between these controls.');
  await page.getByRole('button', { name: 'Record more', exact: true }).click();
  await expect(draft).toBeHidden();
  await frame.locator('#open-dialog').click();
  await frame.locator('#private-field').press('Escape');
  await stop.click();
  await page.getByText(/^Recording 1 · /).click();
  await expect(page.getByRole('button', { name: 'Draw area' })).toBeInViewport({ ratio: 1 });
  await page.getByRole('button', { name: 'Remove recording 1' }).click();
  await expect(page.getByRole('button', { name: 'Remove recording 2' })).toHaveCount(0);
  await expect(draft).toHaveValue('Check the space between these controls.');
  await page.getByRole('button', { name: 'Draw area' }).click();
  await expect(draft).toBeHidden();
  const picker = frame.locator('.hunkyard-area-picker');
  await picker.press('Enter');
  await picker.press('Shift+ArrowRight');
  await picker.press('Shift+ArrowDown');
  await picker.press('Enter');
  await expect(draft).toHaveValue('Check the space between these controls.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);
  const [saved] = await (await request.get('/api/file/comments?path=%2Fstep-recording')).json();
  expect(saved.dom_anchor.area).toBeTruthy();
  expect(saved.recorded_steps).toContainEqual({ action: 'Escape', target: 'password field' });
  expect(saved).not.toHaveProperty('step_recordings');
});

test('rejects sensitive or malformed recordings', async ({ request }) => {
  const pin = {
    body: 'Check modal dismissal.',
    dom_anchor: { pathname: '/step-recording', css_selector: '#open-dialog', tag_chain: ['BUTTON'] },
  };
  const unsafe = [{ action: 'Focus', target: '#private-field?token=fixture-secret' }];
  const safe = [{ action: 'Click', target: 'button' }];
  for (const recordings of [
    { recorded_steps: unsafe },
    { step_recordings: [safe, unsafe] },
    { step_recordings: [safe, []] },
    { step_recordings: Array(5).fill(safe) },
    { recorded_steps: safe, step_recordings: [safe] },
    { recorded_steps: [{ action: 'Click', target: 'link', label: 'https://example.com/?token=fixture-secret' }] },
    { step_recordings: [safe, [{ action: 'Focus', target: 'password field', label: 'Private value' }]] },
  ]) {
    const response = await request.post('/api/file/comments?path=%2Fstep-recording', {
      data: { ...pin, ...recordings },
    });
    expect(response.status()).toBe(400);
  }
});

test('protects an active capture and an untitled recording draft from publication', async ({ page }) => {
  const frame = await openRecordingFixture(page);
  const approve = page.getByRole('button', { name: 'Review changes', exact: true });
  const stop = page.getByRole('button', { name: 'Stop recording', exact: true });
  await page.getByRole('button', { name: 'Record steps', exact: true }).click();
  await approve.click();
  await expect(stop).toBeFocused();
  await frame.getByRole('button', { name: 'Repeat action' }).click();
  await stop.click();
  await approve.click();
  await expect(page.getByRole('textbox', { name: 'Live comment' })).toBeFocused();
  await expect(page.getByRole('dialog', { name: 'Submit review' })).toHaveCount(0);
});

test('stops at the step and time limits and keeps previews only in the tab', async ({ page }) => {
  const frame = await openRecordingFixture(page);
  const record = page.getByRole('button', { name: 'Record steps', exact: true });
  const repeat = frame.getByRole('button', { name: 'Repeat action' });
  await record.click();
  for (let index = 0; index < 55; index++) await repeat.click();
  const draft = page.getByRole('dialog', { name: 'New live pin' });
  await draft.getByText('Recording 1 · 50 steps', { exact: true }).click();
  await expect(draft.getByRole('listitem')).toHaveCount(50);
  await draft.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.clock.install();
  await record.click();
  await page.clock.fastForward(30_001);
  await expect(record).toBeVisible();
  await expect(draft).toHaveCount(0);

  await record.click();
  await repeat.click();
  await page.getByRole('button', { name: 'Stop recording', exact: true }).click();
  await expect(draft).toBeVisible();
  await page.reload();
  await exitPinMode(page);
  await expect(record).toBeVisible();
  await expect(draft).toHaveCount(0);
});
