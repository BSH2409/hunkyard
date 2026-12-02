import { test, expect } from '@playwright/test';
import {
  clearAllLivePins, exitPinMode, getIframe, navigateInIframe, openPinComposerNoNav, PIN_TARGET,
  waitForAgentReady,
} from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('either replies to the existing thread or starts a separate thread on the same element', async ({ page, request }) => {
  await waitForAgentReady(page);
  await openPinComposerNoNav(page);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Align this button.');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);
  await getIframe(page).locator(PIN_TARGET).click();
  await draft.fill('Match its label too.');
  const reply = page.getByRole('button', { name: 'Reply to thread' });
  const startNew = page.getByRole('button', { name: 'Start new thread' });
  await expect(reply).toBeVisible();
  await expect(startNew).toBeVisible();
  await draft.press('Control+Enter');
  await expect(draft).toHaveValue('Match its label too.');
  await expect(reply).toBeFocused();
  await reply.press('Enter');
  await expect(draft).toHaveCount(0);
  const readPins = async () => (await request.get('/api/file/comments?path=%2F')).json();
  expect(await readPins()).toEqual([expect.objectContaining({
    body: 'Align this button.',
    replies: [expect.objectContaining({ body: 'Match its label too.' })],
  })]);

  await getIframe(page).locator(PIN_TARGET).click();
  await draft.fill('This needs its own thread.');
  await startNew.click();
  await expect(draft).toHaveCount(0);
  const [first, second] = await readPins();
  expect(second).toEqual(expect.objectContaining({ body: 'This needs its own thread.', dom_anchor: expect.objectContaining({ css_selector: PIN_TARGET }) }));
  expect(second.id).not.toBe(first.id);
  await exitPinMode(page);
  for (const pin of [first, second]) {
    await getIframe(page).getByRole('button', { name: 'Comment ' + pin.pin_number, exact: true }).click();
    await expect(page).toHaveURL(new RegExp('#pin=' + pin.id + '$'));
  }

  await openPinComposerNoNav(page);
  await draft.fill('Reply only to the second thread.');
  const thread = page.getByRole('combobox', { name: 'Open thread' });
  await expect(reply).toBeDisabled();
  await thread.selectOption(second.id);
  await reply.click();
  await expect(draft).toHaveCount(0);
  expect((await readPins())[1].replies).toEqual([expect.objectContaining({ body: 'Reply only to the second thread.' })]);

  await getIframe(page).locator(PIN_TARGET).click();
  await draft.fill('Keep this draft until I choose the next destination.');
  await thread.selectOption(second.id);
  const resolved = await request.put('/api/comment/' + second.id + '/resolve?path=%2F', { data: { resolved: true } });
  await expect(resolved).toBeOK();
  await expect(thread).toHaveValue('');
  await expect(reply).toBeDisabled();
  await expect(draft).toHaveValue('Keep this draft until I choose the next destination.');
});

test('offers to reply from a secondary target on a different page', async ({ page, request }) => {
  const pin = await request.post('/api/file/comments?path=%2F', { data: {
    body: 'Keep the two pages consistent.',
    dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
    additional_targets: [{ dom_anchor: { pathname: '/dashboard', css_selector: '#dash-title', tag_chain: ['H1'] } }],
  } });
  await expect(pin).toBeOK();
  await waitForAgentReady(page);
  await exitPinMode(page);
  await navigateInIframe(page, '#dash-link', '/dashboard');
  await openPinComposerNoNav(page, '#dash-title');
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('The Dashboard title should use the same wording.');
  await page.getByRole('button', { name: 'Reply to thread' }).click();
  await expect(draft).toHaveCount(0);
  const comments = await (await request.get('/api/files/comments')).json();
  expect(Object.values(comments).flat()).toEqual([expect.objectContaining({
    id: (await pin.json()).id,
    replies: [expect.objectContaining({ body: 'The Dashboard title should use the same wording.' })],
  })]);
});

test.describe('thread choices on touch', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test('keeps both actions reachable and preserves the draft if the thread closes', async ({ page, request }) => {
    const created = await request.post('/api/file/comments?path=%2F', { data: {
      body: 'Check the button label.',
      dom_anchor: { pathname: '/', css_selector: PIN_TARGET, tag_chain: ['BUTTON'] },
    } });
    await expect(created).toBeOK();
    const pin = await created.json();
    await waitForAgentReady(page);
    await getIframe(page).locator(PIN_TARGET).tap();
    const draft = page.getByRole('textbox', { name: 'Live comment' });
    await draft.fill('A new observation about the same button.');
    const reply = page.getByRole('button', { name: 'Reply to thread' });
    await expect(reply).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole('button', { name: 'Start new thread' })).toBeInViewport({ ratio: 1 });

    const resolved = await request.put('/api/comment/' + pin.id + '/resolve?path=%2F', { data: { resolved: true } });
    await expect(resolved).toBeOK();
    await expect(reply).toBeHidden();
    await expect(draft).toHaveValue('A new observation about the same button.');
    await page.getByRole('button', { name: 'Comment', exact: true }).tap();
    await expect(draft).toHaveCount(0);
    const pins = await (await request.get('/api/file/comments?path=%2F')).json();
    expect(pins).toEqual([
      expect.objectContaining({ id: pin.id, resolved: true }),
      expect.objectContaining({ body: 'A new observation about the same button.' }),
    ]);
  });
});
