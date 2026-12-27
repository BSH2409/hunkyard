import { expect, test, type APIRequestContext } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
import { clearAllLivePins, openPinComposer, seedLivePin, waitForAgentReady } from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('Finish Review returns focus to an unsaved pin on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPinComposer(page);
  const draft = page.locator('.hunkyard-live-composer-body');
  await draft.fill('Keep this pin draft.');
  await page.locator('#finishBtn').click();

  const notice = page.getByRole('status').filter({ hasText: 'Save or cancel your draft before submitting the review.' });
  await expect(notice).toBeVisible();
  await expect(draft).toBeFocused();
  await expect(draft).toHaveValue('Keep this pin draft.');
  await expect(page.locator('#publishReviewDialog')).toBeHidden();

  const cancel = page.locator('.hunkyard-live-composer-cancel');
  const noticeBox = await notice.boundingBox();
  const cancelBox = await cancel.boundingBox();
  expect(noticeBox!.y + noticeBox!.height).toBeLessThanOrEqual(cancelBox!.y);
  await cancel.click();
  await page.locator('#finishBtn').click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
});

test('Finish Review reveals a reply draft hidden by a filter', async ({ page, request }) => {
  await seedLivePin(request, 'Existing pin', {
    pathname: '/',
    css_selector: '#primary-btn',
    tag_chain: ['BUTTON'],
  });
  await waitForAgentReady(page);
  await page.getByRole('button', { name: 'Reply to comment' }).click();
  const draft = page.locator('.hunkyard-live-reply-textarea');
  await draft.fill('Keep this reply draft.');
  await page.locator('#commentsFilterPill [data-filter="resolved"]').click();
  await expect(draft).toHaveCount(0);

  await page.locator('#finishBtn').click();

  await expect(draft).toBeFocused();
  await expect(draft).toHaveValue('Keep this reply draft.');
  await expect(page.locator('#publishReviewDialog')).toBeHidden();
});

test('Finish Review returns to a reply edit and allows publication after cancel', async ({ page, request }) => {
  const pin = await seedLivePin(request, 'Existing pin', {
    pathname: '/',
    css_selector: '#primary-btn',
    tag_chain: ['BUTTON'],
  });
  const reply = await request.post(`/api/comment/${pin.id}/replies?path=%2F`, {
    data: { body: 'Saved reply' },
  });
  await expect(reply).toBeOK();
  await waitForAgentReady(page);
  const replyRow = page.locator('#commentsPanelBody [data-reply-id]').first();
  await replyRow.hover();
  await replyRow.locator('.hunkyard-live-reply-edit').click();
  const draft = page.locator('.hunkyard-live-reply-edit-textarea');
  await draft.fill('Unsaved reply edit.');
  await page.locator('#finishBtn').click();
  await expect(draft).toBeFocused();
  await expect(page.locator('#publishReviewDialog')).toBeHidden();

  await replyRow.getByRole('button', { name: 'Cancel' }).click();
  await expect(draft).toHaveCount(0);
  await expect(replyRow).toContainText('Saved reply');
  await page.locator('#finishBtn').click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
});

test('publication rechecks drafts written while the dialog was loading', async ({ page }) => {
  await openPinComposer(page);
  let releaseSkills: () => void = () => {};
  const holdSkills = new Promise<void>((resolve) => { releaseSkills = resolve; });
  await page.route('**/api/skills', async (route) => {
    await holdSkills;
    await route.continue();
  });
  const loading = page.waitForRequest('**/api/skills');
  await page.locator('#finishBtn').click();
  await loading;
  const draft = page.locator('.hunkyard-live-composer-body');
  try {
    await draft.fill('Written while loading.');
  } finally {
    releaseSkills();
  }
  await page.locator('#publishReviewSubmit').click();
  await expect(page.getByRole('status').filter({ hasText: 'Save or cancel your draft before submitting the review.' })).toBeVisible();
  await expect(draft).toBeFocused();
  await expect(draft).toHaveValue('Written while loading.');
  await expect(page.locator('#waitingOverlay')).not.toHaveClass(/active/);
});

for (const saveSucceeds of [true, false]) {
  test(`Finish Review waits for a pending pin save that ${saveSucceeds ? 'succeeds' : 'fails'}`, async ({ page }) => {
    await openPinComposer(page);
    const draft = page.locator('.hunkyard-live-composer-body');
    await draft.fill('Feedback from a delayed save.');
    let releaseSave: () => void = () => {};
    const holdSave = new Promise<void>((resolve) => { releaseSave = resolve; });
    await page.route('**/api/file/comments?path=%2F', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      await holdSave;
      if (saveSucceeds) return route.continue();
      await route.abort('failed');
    });
    const flight = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/api/file/comments?'));
    await page.locator('.hunkyard-live-composer-save').click();
    await flight;
    try {
      await page.locator('#finishBtn').click();
      await expect(page.getByRole('status').filter({ hasText: 'Feedback is still saving.' })).toBeVisible();
      await expect(page.locator('#publishReviewDialog')).toBeHidden();
    } finally {
      releaseSave();
    }

    if (!saveSucceeds) {
      await expect(page.locator('.hunkyard-live-composer-error')).toBeVisible();
      await page.locator('#finishBtn').click();
      await expect(draft).toBeFocused();
      await expect(draft).toHaveValue('Feedback from a delayed save.');
      await expect(page.locator('#publishReviewDialog')).toBeHidden();
      return;
    }

    await expect(draft).toHaveCount(0);
    await page.locator('#finishBtn').click();
    const published = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/api/finish'));
    await page.locator('#publishReviewSubmit').click();
    const response = await published;
    expect(response.ok()).toBeTruthy();
    const result = await response.json();
    expect(result.batch.comments.map((comment: { body: string }) => comment.body)).toContain('Feedback from a delayed save.');
  });
}

async function seedCarriedPin(request: APIRequestContext) {
  await seedLivePin(request, 'Carried pin', {
    pathname: '/',
    css_selector: '#primary-btn',
    tag_chain: ['BUTTON'],
  });
  await expect(await publishFixtureReview(request)).toBeOK();
  await expect(await signalRoundComplete(request)).toBeOK();
  await expect.poll(async () => {
    const response = await request.get('/api/file/comments?path=%2F');
    const pins = await response.json() as Array<{ carried_forward?: boolean }>;
    return pins.some((pin) => pin.carried_forward);
  }).toBe(true);
}

test('carried feedback actions recheck drafts before publishing or resolving', async ({ page, request }) => {
  await seedCarriedPin(request);

  await openPinComposer(page, '#secondary-btn');
  await page.locator('#finishBtn').click();
  await expect(page.locator('#noChangesOverlay')).toBeVisible();
  await page.locator('#noChangesSendAnyway').click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
  await page.locator('#publishReviewCancel').click();

  for (const action of ['#noChangesSendAnyway', '#noChangesResolveAll']) {
    const draft = page.locator('.hunkyard-live-composer-body');
    await page.locator('#finishBtn').click();
    await expect(page.locator('#noChangesOverlay')).toBeVisible();
    // The open modal makes the composer inert, so the draft cannot be typed.
    await draft.evaluate((el: HTMLTextAreaElement) => { el.value = 'Draft restored while No changes is open.'; });
    await page.locator(action).click();
    await expect(draft).toBeFocused();
    await expect(page.locator('#publishReviewDialog')).toBeHidden();
    await draft.clear();
  }
  const saved = await request.get('/api/file/comments?path=%2F');
  await expect(saved).toBeOK();
  const pins = await saved.json() as Array<{ resolved?: boolean }>;
  expect(pins.map((pin) => pin.resolved ?? false)).toEqual([false]);
});

test('Resolve all submits nothing while it runs or after a failure', async ({ page, request }) => {
  await seedCarriedPin(request);
  await waitForAgentReady(page);
  await expect(page.locator('#commentsPanelBody').getByText('Carried pin')).toBeVisible();
  let answerResolve = () => {};
  const held = new Promise<void>((resolve) => { answerResolve = resolve; });
  await page.route('**/api/comment/*/resolve?*', async (route) => {
    await held;
    await route.fulfill({ status: 500, body: 'cannot resolve' });
  });

  await page.locator('#finishBtn').click();
  const resolving = page.waitForRequest('**/api/comment/*/resolve?*');
  await page.locator('#noChangesResolveAll').click();
  await resolving;
  await page.locator('#finishBtn').click();
  await page.locator('#noChangesSendAnyway').click();
  await expect(page.locator('#noChangesOverlay')).toBeHidden();
  await expect(page.locator('#publishReviewDialog')).toBeHidden();

  answerResolve();
  await expect(page.getByText('Could not resolve 1 comment; the review was not finished.')).toBeVisible();
  await expect(page.locator('#publishReviewDialog')).toBeHidden();

  await page.locator('#finishBtn').click();
  await page.locator('#noChangesSendAnyway').click();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
});
