import { test, expect, type Page } from '@playwright/test';
import {
  clearAllLivePins, exitPinMode, getIframe, setIframeRoute, waitAgentReadyAfterRoute, waitForAgentReady,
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
