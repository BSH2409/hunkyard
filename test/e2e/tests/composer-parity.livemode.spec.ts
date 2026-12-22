import { test, expect } from '@playwright/test';
import { clearAllLivePins, exitPinMode, getIframe, openPinComposer, waitForAgentReady } from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('the new-pin composer offers labels, blocking and saved templates like a review comment', async ({ page, request }) => {
  await page.context().addCookies([{
    name: 'hunkyard-templates',
    value: encodeURIComponent(JSON.stringify([{ title: 'Spacing', body: 'Spacing is off' }])),
    url: test.info().project.use.baseURL!,
  }]);
  await openPinComposer(page);
  const composer = page.getByRole('dialog', { name: 'New live pin' });
  await expect(composer.locator('.comment-form-header')).toContainText('Comment on ');
  const submit = composer.getByRole('button', { name: 'Comment', exact: true });
  await expect(submit).toBeDisabled();
  await composer.getByRole('button', { name: /^Spacing/ }).click();
  await expect(composer.getByRole('textbox', { name: 'Live comment' })).toHaveValue('Spacing is off');
  await expect(submit).toBeEnabled();
  await composer.getByRole('button', { name: 'issue', exact: true }).click();
  await composer.getByRole('button', { name: 'blocking', exact: true }).click();

  await composer.getByRole('button', { name: '+ Template' }).click();
  await expect(page.getByRole('dialog', { name: 'Save as template' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(composer).toBeVisible();

  await submit.click();
  await expect(composer).toHaveCount(0);
  const card = page.locator('.hunkyard-live-comment-row');
  await expect(card.locator('.comment-header .comment-label:visible')).toHaveText(['issue', 'blocking']);
  const [saved] = await (await request.get('/api/file/comments?path=%2F')).json();
  expect(saved.label).toBe('issue');
  expect(saved.blocking).toBe(true);
});

test('a reload restores the drafted label, and a labelled draft cannot be sent as a reply', async ({ page }) => {
  await openPinComposer(page);
  const composer = page.getByRole('dialog', { name: 'New live pin' });
  await composer.getByRole('textbox', { name: 'Live comment' }).fill('First thread');
  await composer.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(composer).toHaveCount(0);

  await openPinComposer(page);
  await composer.getByRole('textbox', { name: 'Live comment' }).fill('Second look');
  const reply = composer.getByRole('button', { name: 'Reply to thread' });
  await expect(reply).toBeEnabled();
  const question = composer.getByRole('button', { name: 'question', exact: true });
  await question.click();
  await expect(reply).toBeDisabled();
  await expect(composer.getByText('Clear yours to reply.')).toBeVisible();

  await openPinComposer(page);
  await expect(question).toHaveAttribute('aria-pressed', 'true');
  await question.click();
  await expect(reply).toBeEnabled();
});

test('the composer keeps its actions on screen in a short window', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 450 });
  await openPinComposer(page);
  await expect(page.getByRole('dialog', { name: 'New live pin' }).getByRole('button', { name: 'Cancel' }))
    .toBeInViewport({ ratio: 1 });
});

test('overlapping markers are listed with their comments and sit above their elements', async ({ page, request }) => {
  const seed = (body: string, css_selector: string, tag_chain: string[]) => request.post('/api/file/comments?path=%2F', {
    data: { body, start_new_thread: true, dom_anchor: { pathname: '/', css_selector, tag_chain } },
  });
  await expect(await seed('Tighten the card', 'ul > li:first-child', ['UL', 'LI'])).toBeOK();
  await expect(await seed('<img src=x> wrong colour', 'ul > li:first-child > h2', ['UL', 'LI', 'H2'])).toBeOK();
  await waitForAgentReady(page);
  await exitPinMode(page);

  const app = getIframe(page);
  const cluster = app.getByRole('button', { name: '2 overlapping markers' });
  await expect(cluster).toBeVisible();
  const marker = await cluster.boundingBox();
  const heading = await app.locator('h2').first().boundingBox();
  expect(marker!.y).toBeLessThan(heading!.y);

  await cluster.click();
  const options = app.getByRole('group', { name: 'Overlapping markers' }).getByRole('button');
  await expect(options).toHaveText([/Comment 1.*Tighten the card/, /Comment 2.*<img src=x> wrong colour/]);
  await expect(app.locator('.hunkyard-live-cluster-picker img')).toHaveCount(0);
});
