import { expect, test } from '@playwright/test';
import { askFixtureDecision, awaitFixtureFeedback, signalRoundComplete, submitReviewDialog } from './helpers';
import { clearAllLivePins, getIframe, waitForAgentReady } from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('a blocking question asked during a live review is answered on the page and reaches the agent', async ({ page, request }) => {
  await waitForAgentReady(page);
  await askFixtureDecision(request, { question: 'Which layout?', options: ['Sidebar', 'Top bar'], blocking: true, context: { path: 'app/layout.tsx', line: 3 } });
  const dock = page.locator('#decisionDock');
  await expect(dock.locator('.decision-question')).toHaveText('Which layout?');
  await expect(dock.locator('.decision-ref')).toHaveText('app/layout.tsx:3');
  await expect(dock.getByRole('button', { name: 'app/layout.tsx:3' })).toHaveCount(0);

  await page.locator('#finishBtn').click();
  await expect(page.locator('#publishApproveBlocked')).toContainText('1 blocking decision is unanswered.');
  await page.locator('#publishReviewCancel').click();

  await dock.getByRole('radio', { name: /Top bar/ }).click();
  await dock.getByRole('button', { name: 'Submit answers' }).click();
  await expect(dock.getByRole('status')).toHaveText('Sent to the agent');
  await page.locator('#finishBtn').click();
  await submitReviewDialog(page);

  await expect(async () => {
    const batches = await awaitFixtureFeedback(request);
    expect(batches.at(-1).decisions).toEqual([expect.objectContaining({ question: 'Which layout?', status: 'answered', chosen: 'Top bar' })]);
  }).toPass();
  await signalRoundComplete(request);
});

test('questions make way for the comment being written', async ({ page, request }) => {
  await waitForAgentReady(page);
  await getIframe(page).getByRole('button').first().click();
  const comment = page.getByRole('textbox', { name: 'Live comment' });
  await comment.fill('Use the brand colour here.');
  await askFixtureDecision(request, { question: 'Which shade?', options: ['Light', 'Dark'] });
  const dock = page.locator('#decisionDock');
  await expect(dock.locator('.decision-question')).toHaveText('Which shade?');
  await expect(dock).toBeHidden();
  await expect(comment).toBeFocused();
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(dock).toBeVisible();
  await dock.getByRole('button', { name: 'Dismiss question' }).click();
  await dock.getByRole('button', { name: 'Submit answers' }).click();
  await expect(dock.locator('.decision-count')).toHaveText('All answered');
});

test('a new question leaves the keyboard with the reviewer', async ({ page, request }) => {
  await waitForAgentReady(page);
  const search = page.getByPlaceholder('Search threads (/)');
  await search.fill('head');
  await askFixtureDecision(request, { question: 'Keep the old header?', options: ['Yes', 'No'] });
  const dock = page.locator('#decisionDock');
  await expect(dock.locator('.decision-question')).toHaveText('Keep the old header?');
  await expect(search).toBeFocused();
  await dock.getByRole('radio', { name: /Yes/ }).click();
  await dock.getByRole('button', { name: 'Submit answers' }).click();
  await expect(dock.locator('.decision-count')).toHaveText('All answered');
});
