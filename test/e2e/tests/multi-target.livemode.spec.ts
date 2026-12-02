import { test, expect } from '@playwright/test';
import { publishFixtureReview, signalRoundComplete } from './helpers';
import { clearAllLivePins, exitPinMode, getIframe, navigateInIframe, openPinComposer, openPinComposerNoNav, PIN_TARGET } from './livemode-helpers';

test.beforeEach(async ({ request }) => {
  await clearAllLivePins(request);
});

test('keeps a draft while adding targets and publishes one thread', async ({ page, request }) => {
  await openPinComposer(page);
  const app = getIframe(page);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Align the primary and secondary buttons.');
  await page.getByRole('button', { name: 'Add target', exact: true }).click();
  await app.locator('#secondary-btn').click();
  await expect(draft).toHaveValue('Align the primary and secondary buttons.');
  await expect(app.locator('.hunkyard-live-pending-highlight')).toHaveCount(2);
  await page.getByRole('button', { name: /Remove target.*Secondary/ }).click();
  await expect(draft).toHaveValue('Align the primary and secondary buttons.');
  await expect(app.locator('.hunkyard-live-pending-highlight')).toHaveCount(1);
  await page.getByRole('button', { name: 'Add target', exact: true }).click();
  await app.locator('#secondary-btn').click();
  await expect(draft).toBeFocused();
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);

  const response = await request.get('/api/file/comments?path=%2F');
  await expect(response).toBeOK();
  const comments = await response.json();
  expect(comments).toEqual([expect.objectContaining({
    body: 'Align the primary and secondary buttons.',
    dom_anchor: expect.objectContaining({ css_selector: '#primary-btn' }),
    additional_targets: [expect.objectContaining({
      id: expect.any(String),
      dom_anchor: expect.objectContaining({ css_selector: '#secondary-btn' }),
    })],
  })]);
  const thread = page.locator('[data-comment-id="' + comments[0].id + '"] .comment-card');
  const markers = app.locator('.hunkyard-live-marker');
  await expect(markers).toHaveCount(2);
  await exitPinMode(page);
  await app.getByRole('button', { name: /Comment.*Primary/ }).click();
  const threadURL = new URL('#pin=' + comments[0].id, page.url()).href;
  await expect(page).toHaveURL(threadURL);
  await expect(thread).toBeVisible();
  await expect(app.locator(PIN_TARGET)).toHaveClass(/hunkyard-live-pending-highlight/);
  await app.getByRole('button', { name: /Comment.*Secondary/ }).click();
  await expect(page).toHaveURL(threadURL + '&target=' + comments[0].additional_targets[0].id);
  await expect(app.locator('#secondary-btn')).toHaveClass(/hunkyard-live-pending-highlight/);
  await page.getByRole('link', { name: /Show target.*Primary/ }).click();
  await expect(app.locator(PIN_TARGET)).toHaveClass(/hunkyard-live-pending-highlight/);

  await page.reload();
  await expect(markers).toHaveCount(2);
  await exitPinMode(page);
  await expect(app.getByRole('button', { name: /Comment.*Primary/ })).toBeVisible();
  await app.locator(PIN_TARGET).evaluate(element => element.remove());
  await expect(app.getByRole('button', { name: /Comment.*Primary/ })).toBeHidden();
  await expect(app.getByRole('button', { name: /Comment.*Secondary/ })).toBeVisible();
  await expect(thread).toBeVisible();

  const published = await publishFixtureReview(request);
  await expect(published).toBeOK();
  const { batch } = await published.json();
  expect(batch.comments).toEqual([expect.objectContaining({
    id: comments[0].id,
    pin: expect.objectContaining({
      selector: '#primary-btn',
      additional_targets: [expect.objectContaining({
        id: comments[0].additional_targets[0].id,
        selector: '#secondary-btn',
      })],
    }),
  })]);
  await expect(await signalRoundComplete(request)).toBeOK();
  await expect.poll(async () => {
    const pins = await (await request.get('/api/file/comments?path=%2F')).json();
    return pins.find((pin: { carried_forward?: boolean }) => pin.carried_forward);
  }).toEqual(expect.objectContaining({
    id: comments[0].id,
    additional_targets: comments[0].additional_targets,
  }));
});

test('restores draft membership and supports keyboard selection and cancellation', async ({ page }) => {
  await openPinComposer(page);
  const app = getIframe(page);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  const add = page.getByRole('button', { name: 'Add target', exact: true });
  await draft.fill('Keep both actions together.');
  await add.press('Enter');
  const secondary = app.locator('#secondary-btn');
  await secondary.press('Escape');
  await expect(add).toBeFocused();
  await expect(draft).toHaveValue('Keep both actions together.');
  await add.press('Enter');
  await app.locator(PIN_TARGET).press('Enter');
  await expect(page.getByText('This element is already a target.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Cancel picking' })).toBeVisible();
  await secondary.press('Space');
  await expect(page.getByRole('button', { name: /Remove target.*Secondary/ })).toBeVisible();

  await page.reload();
  await openPinComposerNoNav(page);
  await expect(draft).toHaveValue('Keep both actions together.');
  await expect(page.getByRole('button', { name: /Remove target.*Secondary/ })).toBeVisible();
  await expect(app.locator('.hunkyard-live-pending-highlight')).toHaveCount(2);
});

test.describe('touch review', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test('keeps picking and saving within reach on a narrow screen', async ({ page }) => {
    await openPinComposer(page);
    const draft = page.getByRole('textbox', { name: 'Live comment' });
    await draft.fill('Use consistent mobile spacing.');
    await page.getByRole('button', { name: 'Add target', exact: true }).tap();
    const hint = page.locator('#liveModeHint');
    await expect(hint).toHaveText(/Select an element on this page/);
    await expect(hint).toBeInViewport();
    await getIframe(page).locator('#secondary-btn').tap();
    await expect(page.getByRole('button', { name: /Remove target.*Secondary/ })).toBeVisible();
    await expect(draft).toHaveValue('Use consistent mobile spacing.');
    const save = page.getByRole('button', { name: 'Comment', exact: true });
    await expect(save).toBeInViewport();
    await save.tap();
    await expect(draft).toHaveCount(0);
    await expect(page.getByRole('group', { name: 'Pin targets' })).toBeVisible();
  });
});

test('applies URL variant consent to every target in the thread', async ({ page, request }) => {
  await openPinComposer(page);
  const app = getIframe(page);
  for (const consent of [false, true]) {
    const variant = '?tab=' + (consent ? 'shared' : 'private') + '#details';
    await app.locator('body').evaluate((_body, suffix) => history.pushState({}, '', '/' + suffix), variant);
    await openPinComposerNoNav(page);
    const checkbox = page.getByRole('checkbox', { name: 'Save URL query and fragment with feedback' });
    await expect(checkbox).not.toBeChecked();
    if (consent) await checkbox.check();
    await page.getByRole('textbox', { name: 'Live comment' }).fill(consent ? 'Share URL variant' : 'Keep URL variant private');
    await page.getByRole('button', { name: 'Add target', exact: true }).click();
    await app.locator('#secondary-btn').click();
    await page.getByRole('button', { name: 'Comment', exact: true }).click();
    await expect(page.getByRole('textbox', { name: 'Live comment' })).toHaveCount(0);
  }

  const response = await request.get('/api/file/comments?path=%2F');
  await expect(response).toBeOK();
  const pins = await response.json();
  expect(pins).toHaveLength(2);
  expect(pins.map((pin: { dom_anchor: { route_variant?: string }; additional_targets: Array<{ dom_anchor: { route_variant?: string } }> }) =>
    [pin.dom_anchor.route_variant, pin.additional_targets[0].dom_anchor.route_variant]))
    .toEqual([[undefined, undefined], ['?tab=shared#details', '?tab=shared#details']]);
});

test('keeps one draft across pages and opens a direct link to each target', async ({ page, request }) => {
  await openPinComposer(page);
  const app = getIframe(page);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Use the same terminology on Home and Dashboard.');
  await exitPinMode(page);
  await navigateInIframe(page, '#dash-link', '/dashboard');
  const variant = '?view=summary#dash-title';
  const activeVariant = () => app.locator('body').evaluate(() => location.search + location.hash);
  await app.locator('body').evaluate((_body, suffix) => history.replaceState({}, '', '/dashboard' + suffix), variant);
  await expect(draft).toHaveValue('Use the same terminology on Home and Dashboard.');
  await page.getByRole('button', { name: 'Add target', exact: true }).click();
  await app.locator('#dash-title').click();
  await expect(app.locator('#dash-title')).toHaveClass(/hunkyard-live-pending-highlight/);
  const routeConsent = page.getByRole('checkbox', { name: 'Save URL query and fragment with feedback' });
  await expect(routeConsent).not.toBeChecked();
  await routeConsent.check();
  await exitPinMode(page);
  await navigateInIframe(page, '#home-link', '/');
  await expect(app.locator(PIN_TARGET)).toHaveClass(/hunkyard-live-pending-highlight/);
  await expect(page.getByRole('button', { name: /Remove target.*Dashboard.*dashboard/ })).toBeVisible();

  await page.reload();
  await openPinComposerNoNav(page);
  await expect(draft).toHaveValue('Use the same terminology on Home and Dashboard.');
  await expect(page.getByRole('button', { name: /Remove target.*Dashboard.*dashboard/ })).toBeVisible();
  await expect(routeConsent).toBeChecked();
  await exitPinMode(page);
  await navigateInIframe(page, '#dash-link', '/dashboard');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(draft).toHaveCount(0);
  const response = await request.get('/api/files/comments');
  await expect(response).toBeOK();
  const comments = await response.json();
  const [pin] = comments['/'];
  expect(Object.values(comments).flat()).toEqual([expect.objectContaining({
    dom_anchor: expect.objectContaining({ pathname: '/', css_selector: PIN_TARGET }),
    additional_targets: [expect.objectContaining({
      id: expect.any(String),
      dom_anchor: expect.objectContaining({ pathname: '/dashboard', css_selector: '#dash-title', route_variant: variant }),
    })],
  })]);
  await expect(app.locator('.hunkyard-live-marker')).toHaveCount(0);
  const primaryLink = page.getByRole('link', { name: /Show target.*Primary/ });
  const secondaryLink = page.getByRole('link', { name: /Show target.*Dashboard.*dashboard/ });
  const secondaryFragment = '#pin=' + pin.id + '&target=' + pin.additional_targets[0].id;
  await expect(secondaryLink).toHaveAttribute('href', secondaryFragment);
  await primaryLink.click();
  await expect(page.locator('#liveRouteName')).toHaveText('/');
  await expect(app.locator(PIN_TARGET)).toHaveClass(/hunkyard-live-pending-highlight/);
  await secondaryLink.click();
  await expect(page.locator('#liveRouteName')).toHaveText('/dashboard');
  await expect.poll(activeVariant).toBe(variant);
  await expect(app.locator('#dash-title')).toHaveClass(/hunkyard-live-pending-highlight/);
  await exitPinMode(page);
  await app.getByRole('button', { name: /Comment.*Dashboard/ }).click();
  await expect(page).toHaveURL(new URL(secondaryFragment, page.url()).href);

  const linkedPage = await page.context().newPage();
  await linkedPage.goto(new URL(secondaryFragment, page.url()).href);
  const linkedTarget = getIframe(linkedPage).locator('#dash-title');
  await expect(linkedTarget).toHaveClass(/hunkyard-live-pending-highlight/);
  await linkedPage.reload();
  await expect(linkedTarget).toHaveClass(/hunkyard-live-pending-highlight/);
  await expect(linkedPage).toHaveURL(page.url());
  await linkedPage.close();

  const published = await publishFixtureReview(request);
  await expect(published).toBeOK();
  const { batch } = await published.json();
  expect(batch.comments).toEqual([expect.objectContaining({
    id: pin.id,
    pin: expect.objectContaining({
      route: '/',
      additional_targets: [expect.objectContaining({ route: '/dashboard', selector: '#dash-title', route_variant: variant })],
    }),
  })]);
});

test('requires URL consent to distinguish the same selector across two views', async ({ page, request }) => {
  await openPinComposer(page);
  const app = getIframe(page);
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Compare this control across views.');
  await app.locator('body').evaluate(() => history.pushState({}, '', '/?view=details'));
  await page.getByRole('button', { name: 'Add target', exact: true }).click();
  await app.locator(PIN_TARGET).click();
  await expect(page.getByRole('button', { name: /Remove target.*Primary/ })).toBeVisible();

  const save = page.getByRole('button', { name: 'Comment', exact: true });
  await save.click();
  await expect(page.getByText('Remove the duplicate target or save its URL query and fragment to distinguish the views.')).toBeVisible();
  await expect(draft).toHaveValue('Compare this control across views.');
  await page.getByRole('checkbox', { name: 'Save URL query and fragment with feedback' }).check();
  await save.click();
  await expect(draft).toHaveCount(0);

  const response = await request.get('/api/file/comments?path=%2F');
  await expect(response).toBeOK();
  const [pin] = await response.json();
  expect(pin.dom_anchor.route_variant).toBeUndefined();
  expect(pin.additional_targets[0].dom_anchor.route_variant).toBe('?view=details');
});
