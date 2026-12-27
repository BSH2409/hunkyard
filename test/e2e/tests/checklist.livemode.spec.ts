import { expect, test, type Page } from '@playwright/test';
import { awaitFixtureFeedback, setFixtureChecklist, signalRoundComplete, submitReviewDialog } from './helpers';
import { clearAllLivePins, getIframe, waitForAgentReady } from './livemode-helpers';

const items = [
  { id: 'home', title: 'Check the home page', route: '/' },
  { id: 'dashboard', title: 'Check the dashboard', note: 'Scroll to the bottom action.', route: '/dashboard' },
];

const checklist = (page: Page) => page.locator('#liveReviewChecklist');

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
  await setFixtureChecklist(request, items);
});

test.afterEach(async ({ request }) => {
  await signalRoundComplete(request);
  await setFixtureChecklist(request, []);
});

test('an item opens its page and is marked as the current one', async ({ page }) => {
  await waitForAgentReady(page);
  const home = checklist(page).getByRole('link', { name: 'Check the home page' });
  const dashboard = checklist(page).getByRole('link', { name: 'Check the dashboard' });
  await expect(home).toHaveAttribute('aria-current', 'location');

  await dashboard.focus();
  await page.keyboard.press('Enter');

  await expect(getIframe(page).locator('#dash-title')).toBeVisible();
  await expect(dashboard).toHaveAttribute('aria-current', 'location');
  await expect(home).toHaveAttribute('aria-current', 'false');
});

test('reviewed items survive a reload and reach the agent', async ({ page, request }) => {
  await waitForAgentReady(page);
  await checklist(page).getByRole('button', { name: 'Mark Check the home page reviewed' }).click();
  await expect(checklist(page)).toContainText('1 of 2 reviewed');
  await page.reload();
  await expect(checklist(page)).toContainText('1 of 2 reviewed');

  await page.locator('#finishBtn').click();
  await expect(page.locator('#publishChecklist')).toContainText('Check the dashboard');
  await expect(page.locator('#publishChecklist')).not.toContainText('Check the home page');
  await submitReviewDialog(page);

  await expect(async () => {
    const batches = await awaitFixtureFeedback(request);
    expect(batches.at(-1).review_checklist).toEqual([
      { ...items[0], reviewed: true },
      { ...items[1], reviewed: false },
    ]);
  }).toPass();
});

test('an item left in the submit dialog opens its page and keeps the summary', async ({ page }) => {
  await waitForAgentReady(page);
  await checklist(page).getByRole('button', { name: 'Mark Check the home page reviewed' }).click();
  await page.locator('#finishBtn').click();
  const left = page.getByRole('region', { name: 'Checklist: 1 of 2 not reviewed' });
  await page.locator('#publishSummary').fill('Home looks right.');
  await left.getByRole('link', { name: 'Check the dashboard' }).click();
  await expect(page.locator('#publishReviewDialog')).toBeHidden();
  await expect(getIframe(page).locator('#dash-title')).toBeVisible();
  await page.locator('#finishBtn').click();
  await expect(page.locator('#publishSummary')).toHaveValue('Home looks right.');
});

test('a new round starts with every item open', async ({ page, request }) => {
  await waitForAgentReady(page);
  await checklist(page).getByRole('button', { name: 'Mark Check the home page reviewed' }).click();
  await expect(checklist(page)).toContainText('1 of 2 reviewed');
  await page.locator('#finishBtn').click();
  await submitReviewDialog(page);
  await expect(page.locator('#waitingDialog')).toBeVisible();

  await signalRoundComplete(request);

  await expect(checklist(page)).toContainText('0 of 2 reviewed');
});

test('the agent can replace the list while the page is open', async ({ page, request }) => {
  await waitForAgentReady(page);
  await page.locator('#finishBtn').click();
  await expect(page.locator('#publishChecklist')).toContainText('Check the dashboard');
  await setFixtureChecklist(request, [{ id: 'spa', title: 'Check the app shell', route: '/spa' }]);
  await expect(checklist(page)).toContainText('Check the app shell');

  await submitReviewDialog(page);

  await expect(page.getByRole('alert').filter({ hasText: 'Checklist changed' })).toBeVisible();
  await page.locator('#publishReviewCancel').click();
  await setFixtureChecklist(request, []);
  await expect(checklist(page)).toHaveCount(0);
});
