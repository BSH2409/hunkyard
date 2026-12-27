import { test, expect } from '@playwright/test';
import { mkdtempSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import * as os from 'node:os';
import * as path from 'node:path';
import { publishFixtureReview } from './helpers';
import { appendAgentReply, clearAllLivePins, enterPinMode, exitPinMode, getIframe, openPinComposerNoNav, seedLivePin } from './livemode-helpers';

// `hunkyard preview page.html` serves a local HTML file through the same pin
// UI as live mode; pins there capture screenshots too. This spec runs its own
// daemon so the shared live fixture is untouched.
let root: string, home: string, env: NodeJS.ProcessEnv, daemon: ChildProcess, url: string;
const binary = process.env.HUNKYARD_BIN || path.resolve(__dirname, '../../../hunkyard');

const PAGE = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>preview fixture</title>
<style>body { margin: 0; font: 16px system-ui, sans-serif; background: oklch(96% 0.02 90); }
#cta { margin: 40px; padding: 12px 20px; border: 0; background: color-mix(in srgb, #2f6fde 80%, black); color: white; }</style>
</head><body><h1 id="heading">Preview fixture</h1><div data-hunkyard-component="TrialButton"><button id="cta">Start trial</button></div></body></html>`;

test.beforeAll(async () => {
  root = mkdtempSync(path.join(os.tmpdir(), 'hunkyard-preview-'));
  home = path.join(root, 'home');
  const site = path.join(root, 'site');
  mkdirSync(home);
  mkdirSync(site);
  writeFileSync(path.join(site, 'index.html'), PAGE);
  mkdirSync(path.join(site, '.hunkyard'));
  writeFileSync(path.join(site, '.hunkyard/component-sources.json'), JSON.stringify({
    TrialButton: { path: 'index.html', line: 5 },
  }));
  env = { ...process.env, HOME: home, USERPROFILE: home, CLAUDE_CONFIG_DIR: path.join(home, '.claude'), CODEX_HOME: path.join(home, '.codex'), HUNKYARD_PREFERENCES_HOME: path.join(home, '.hunkyard'), HUNKYARD_NO_INTEGRATION_CHECK: '1', HUNKYARD_NO_UPDATE_CHECK: '1', HUNKYARD_OWNER_ID: `codex:preview-fixture:${root}` };
  daemon = spawn(binary, ['_serve', '--no-open', '--host', '127.0.0.1', '--port', '0', '--preview-file', path.join(site, 'index.html')], { cwd: site, env, stdio: 'ignore' });
  let port = 0;
  await expect.poll(() => {
    try {
      const dir = path.join(home, '.hunkyard', 'sessions');
      for (const name of readdirSync(dir)) {
        if (!name.endsWith('.json')) continue;
        const entry = JSON.parse(readFileSync(path.join(dir, name), 'utf8'));
        if (entry.pid === daemon.pid) port = entry.port;
      }
    } catch { /* not written yet */ }
    return port;
  }, { timeout: 15_000 }).toBeGreaterThan(0);
  url = `http://127.0.0.1:${port}`;
  await expect.poll(async () => {
    try {
      const response = await fetch(url + '/api/session');
      await response.body?.cancel();
      return response.status;
    } catch {
      return 0;
    }
  }, { timeout: 15_000 }).toBe(200);
});

test.afterAll(async () => {
  if (daemon?.exitCode === null && daemon?.signalCode === null) {
    const exited = once(daemon, 'exit');
    daemon.kill('SIGTERM');
    await exited;
  }
  if (root) rmSync(root, { recursive: true, force: true });
});

test('a pin on an HTML preview saves a boxed screenshot', async ({ page }) => {
  await page.goto(url + '/live');
  const frame = page.frameLocator('#hunkyardLiveIframe');
  await expect(frame.locator('#cta')).toBeVisible({ timeout: 15_000 });
  await expect.poll(() => page.evaluate(() => {
    const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] }).__hunkyardLiveMessages;
    return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
  }), { timeout: 15_000 }).toBe(true);

  await enterPinMode(page);
  await frame.locator('#cta').click();
  await page.locator('.hunkyard-live-composer-body').fill('Trial button copy');
  await page.locator('.hunkyard-live-composer-save').click();
  await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
  const toggle = page.getByRole('button', { name: 'Hide markers', exact: true });
  const marker = frame.locator('.hunkyard-live-marker');
  await expect(marker).toBeVisible();
  await toggle.click();
  await expect(marker).toBeHidden();
  await expect(page.getByText('Trial button copy', { exact: true })).toBeVisible();

  type Pin = { body: string; dom_anchor?: { pathname: string }; pin_screenshot?: { file: string; marker_rect: { x: number; y: number; height: number } } };
  let pin: Pin | undefined;
  await expect.poll(async () => {
    const all = await (await page.request.get(url + '/api/files/comments')).json() as Record<string, Pin[]>;
    pin = Object.values(all).flat().find((c) => c.body === 'Trial button copy');
    return pin?.pin_screenshot?.file;
  }, { timeout: 15_000 }).toBeTruthy();

  const shot = pin!.pin_screenshot!;
  const r = shot.marker_rect;
  const line = await page.evaluate(async ({ file, x, y }) => {
    const bitmap = await createImageBitmap(await (await fetch(`/api/attachments/${file}`)).blob());
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    const ctx = canvas.getContext('2d')!;
    ctx.drawImage(bitmap, 0, 0);
    return Array.from(ctx.getImageData(x, y, 1, 1).data.slice(0, 3));
  }, { file: shot.file, x: r.x - 8, y: Math.round(r.y + r.height / 2) });
  expect(line[0] > 220 && line[1] < 40 && line[2] < 40, `outline pixel ${line}`).toBe(true);
  await page.getByRole('button', { name: 'Compare' }).click();
  const comparison = page.getByRole('dialog', { name: 'Visual comparison' });
  await expect(comparison.getByRole('img', { name: 'Original capture' })).toBeVisible();
  await expect(comparison.getByRole('img', { name: 'Current capture' })).toBeVisible();
  await comparison.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(comparison).toHaveCount(0);
});

test('a question from the agent can be answered on an HTML preview', async ({ page }) => {
  const session = readdirSync(path.join(home, '.hunkyard', 'sessions')).find(name => name.endsWith('.json'))!.replace('.json', '');
  execFileSync(binary, ['ask', '--session', session, '--option', 'Blue', '--option', 'Green', 'Which button colour?'], { cwd: path.join(root, 'site'), env });
  await page.goto(url + '/live');
  const dock = page.locator('#decisionDock');
  await expect(dock.locator('.decision-question')).toHaveText('Which button colour?');
  await dock.getByRole('radio', { name: /Green/ }).click();
  await dock.getByRole('button', { name: 'Submit answers' }).click();
  await expect(dock.locator('.decision-review-answer')).toHaveText('Green');
});

test('mobile preview keeps review and viewport controls reachable', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto(url + '/preview');
  await expect(page.locator('#liveModeToggle [data-mode="navigate"]')).toBeVisible();
  const viewport = page.getByRole('group', { name: 'Viewport size' });
  await expect(viewport).toBeVisible();
  await expect(page.locator('#settingsToggle')).toBeInViewport();
  await expect(page.locator('#finishBtn')).toBeInViewport();
  await viewport.getByRole('button', { name: 'Fit', exact: true }).click();
  await expect(viewport.getByRole('button', { name: 'Fit', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#liveModeToggle [data-mode="navigate"]').click();
  await expect(page.locator('#liveModeToggle [data-mode="navigate"]')).toHaveAttribute('aria-pressed', 'true');
});

test('an HTML preview saves separately boxed evidence for both targets', async ({ page }) => {
  await page.goto(url + '/preview');
  const frame = page.frameLocator('#hunkyardLiveIframe');
  await enterPinMode(page);
  await frame.locator('#cta').click();
  await page.getByRole('textbox', { name: 'Live comment' }).fill('Align the heading and call to action.');
  await page.getByRole('button', { name: 'Add target', exact: true }).click();
  await frame.locator('#heading').click();
  await expect(frame.locator('.hunkyard-live-pending-highlight')).toHaveCount(2);
  const saved = page.waitForResponse(res => res.url().includes('/api/file/comments?') && res.request().method() === 'POST');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  const response = await saved;
  expect(response.ok(), await response.text()).toBeTruthy();
  const pin = await response.json();
  expect(pin.pin_screenshot.file).toBeTruthy();
  expect(pin.additional_targets).toEqual([expect.objectContaining({
    dom_anchor: expect.objectContaining({ css_selector: '#heading' }),
    pin_screenshot: expect.objectContaining({ file: expect.any(String), marker_rect: expect.any(Object) }),
  })]);
  const secondary = pin.additional_targets[0].pin_screenshot;
  expect(secondary.file).not.toEqual(pin.pin_screenshot.file);
  expect(secondary.marker_rect).not.toEqual(pin.pin_screenshot.marker_rect);
  await expect(await page.request.get(url + '/api/attachments/' + secondary.file)).toBeOK();
  await page.locator('.comment-card[data-id="' + pin.id + '"]').getByRole('button', { name: 'Compare' }).click();
  const comparison = page.getByRole('dialog', { name: 'Visual comparison' });
  await comparison.getByRole('combobox', { name: 'Target' }).selectOption({ index: 1 });
  await expect(comparison.getByRole('img', { name: 'Original capture' }))
    .toHaveAttribute('src', '/api/attachments/' + secondary.file);
  await expect(comparison.getByRole('img', { name: 'Current capture' })).toBeVisible();
  await comparison.getByRole('button', { name: 'Save round capture' }).click();
  await expect(comparison.getByRole('link', { name: 'Round 1 link' })).toBeVisible();
  const comments = await (await page.request.get(url + '/api/files/comments')).json();
  expect(Object.values(comments).flat()).toContainEqual(expect.objectContaining({
    id: pin.id,
    pin_captures: [expect.objectContaining({
      target_id: pin.additional_targets[0].id,
      original: expect.objectContaining({ file: secondary.file }),
    })],
  }));
});

test('reopens an area and reads its replies in HTML preview', async ({ page, playwright }) => {
  await page.goto(url + '/preview');
  await page.getByRole('button', { name: 'Area', exact: true }).click();
  const picker = page.frameLocator('#hunkyardLiveIframe').locator('.hunkyard-area-picker');
  await picker.press('Enter');
  await picker.press('Shift+ArrowRight');
  await picker.press('Shift+ArrowDown');
  await picker.press('Enter');
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Preview area spacing.');
  const saved = page.waitForResponse(res => res.url().includes('/api/file/comments?') && res.request().method() === 'POST');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  const response = await saved;
  expect(response.ok()).toBe(true);
  const pin = await response.json();
  await expect(draft).toHaveCount(0);
  await page.getByRole('checkbox', { name: 'Current page' }).check();
  await page.getByRole('searchbox', { name: 'Search threads' }).fill('area spacing');
  await expect(page.locator('#commentsPanelBody .comment-card')).toHaveCount(1);
  await page.getByRole('button', { name: 'View area', exact: true }).click();
  const evidence = page.getByRole('dialog', { name: 'Area evidence' });
  await expect(evidence.getByText(/32 × 32/)).toBeVisible();
  await expect(evidence.getByRole('img', { name: 'Captured review area' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(evidence).toBeHidden();

  const api = await playwright.request.newContext({ baseURL: url });
  try {
    await appendAgentReply(api, pin.dom_anchor.pathname, pin.id, 'The preview area has been adjusted.');
    await page.getByRole('checkbox', { name: 'Unread replies' }).check();
    await page.getByRole('button', { name: 'Next unread' }).click();
    await expect(evidence).toBeHidden();
    await expect(page.getByText('The preview area has been adjusted.', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Next unread' })).toBeDisabled();

    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: url });
    await page.getByRole('button', { name: 'Copy link', exact: true }).click();
    const copied = await page.evaluate(() => navigator.clipboard.readText());
    expect(new URL(copied).pathname).toBe('/preview');
    expect(new URL(copied).hash).toBe('#pin=' + pin.id);
    const copyTab = await page.context().newPage();
    await copyTab.goto(copied);
    await expect(copyTab.getByRole('dialog', { name: 'Area evidence' })
      .getByRole('img', { name: 'Captured review area' })).toBeVisible();
    await copyTab.close();
  } finally {
    await api.dispose();
  }
});

test('opens overlapping markers from the preview iframe', async ({ page, playwright }) => {
  const api = await playwright.request.newContext({ baseURL: url });
  try {
    await clearAllLivePins(api);
    const route = '/preview-content';
    const body = await seedLivePin(api, 'Review the whole document.', {
      pathname: route, css_selector: 'body', tag_chain: ['BODY'],
    });
    const heading = await seedLivePin(api, 'Review the heading.', {
      pathname: route, css_selector: '#heading', tag_chain: ['H1'],
    });
    await page.goto(url + '/preview');
    const frame = getIframe(page);
    await expect(frame.locator('.hunkyard-live-marker[data-pin-id]')).toHaveCount(2);
    await exitPinMode(page);
    await frame.getByRole('button', { name: '2 overlapping markers', exact: true }).click();
    const picker = frame.getByRole('group', { name: 'Overlapping markers' });
    await expect(picker.locator('[data-cluster-pin-id="' + body.id + '"]')).toBeVisible();
    await picker.locator('[data-cluster-pin-id="' + heading.id + '"]').click();
    await expect(page).toHaveURL(new RegExp('#pin=' + heading.id + '$'));
    await expect(picker).toBeHidden();
    await expect(page.getByText('Review the heading.', { exact: true })).toBeInViewport();
  } finally {
    await api.dispose();
  }
});

test('records and attaches explicit Browse steps in HTML Preview', async ({ page, playwright }) => {
  await page.goto(url + '/preview');
  await expect(page.getByRole('button', { name: 'Area', exact: true })).toBeEnabled();
  await exitPinMode(page);
  await page.getByRole('button', { name: 'Record steps', exact: true }).click();
  await getIframe(page).locator('#cta').click();
  await page.getByRole('button', { name: 'Stop recording', exact: true }).click();
  const draft = page.getByRole('textbox', { name: 'Live comment' });
  await draft.fill('Check the trial button.');
  await page.getByRole('button', { name: 'Choose element', exact: true }).click();
  await getIframe(page).locator('#cta').click();
  const saved = page.waitForResponse(res => res.url().includes('/api/file/comments?') && res.request().method() === 'POST');
  await page.getByRole('button', { name: 'Comment', exact: true }).click();
  const response = await saved;
  expect(response.ok()).toBe(true);
  const pin = await response.json();
  await expect(draft).toHaveCount(0);
  const card = page.locator('.comment-card[data-id="' + pin.id + '"]');
  await card.getByText('Recorded steps', { exact: true }).click();
  const recordedStep = card.getByText('Click · Start trial', { exact: true });
  await expect(recordedStep).toBeVisible();

  const api = await playwright.request.newContext({ baseURL: url });
  try {
    await appendAgentReply(api, pin.dom_anchor.pathname, pin.id, 'I reproduced the trial button click.');
    await expect(card.getByText('I reproduced the trial button click.')).toBeVisible();
    await expect(recordedStep).toBeVisible();
  } finally {
    await api.dispose();
  }
});

test('opens mapped source and preserves the pin when its mapping disappears', async ({ page, playwright }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const api = await playwright.request.newContext({ baseURL: url });
  const manifestPath = path.join(root, 'site', '.hunkyard/component-sources.json');
  const manifest = readFileSync(manifestPath);
  try {
    await clearAllLivePins(api);
    await page.goto(url + '/preview');
    await openPinComposerNoNav(page, '#cta');
    const draft = page.getByRole('textbox', { name: 'Live comment' });
    await draft.fill('Update the trial component.');
    await page.getByRole('button', { name: 'Comment', exact: true }).click();
    await expect(draft).toHaveCount(0);
    const card = page.locator('.comment-card').filter({ hasText: 'Update the trial component.' });
    const action = card.getByRole('button', { name: 'View source', exact: true });
    await expect(action).toBeVisible();
    await action.press('Enter');
    const source = page.getByRole('dialog', { name: 'Component source' });
    await expect(source.getByText('index.html:5', { exact: true })).toBeVisible();
    await expect(source.locator('[aria-current="location"]')).toContainText('Start trial');
    await expect(source.locator('[aria-current="location"]')).toBeInViewport();
    await expect(source.getByRole('button', { name: 'Close' })).toBeFocused();
    await expect(source).toBeInViewport({ ratio: 1 });

    // A reply redraws the card, and with it the button that opened the dialog.
    const id = await card.getAttribute('data-id');
    const replies = `/api/comment/${id}/replies`;
    const reply = await api.post(replies + '?path=%2Fpreview-content', { data: { body: 'Looking at it.' } });
    await expect(reply).toBeOK();
    await expect(card).toContainText('Looking at it.');
    await page.keyboard.press('Escape');
    await expect(source).toBeHidden();
    await expect(action).toBeFocused();
    await expect(await api.delete(`${replies}/${(await reply.json()).id}?path=%2Fpreview-content`)).toBeOK();

    const response = await publishFixtureReview(api);
    await expect(response).toBeOK();
    const { batch } = await response.json();
    expect(batch.comments).toMatchObject([{
      body: 'Update the trial component.',
      pin: { component_source: { component: 'TrialButton', path: 'index.html', line: 5 } },
    }]);
    const sourceURL = '/api/comment/' + batch.comments[0].id + '/source?path=%2Fpreview-content';
    expect((await api.get(sourceURL, { headers: { 'Sec-Fetch-Site': 'same-site' } })).status()).toBe(403);
    expect((await api.get(sourceURL + '&target=missing')).status()).toBe(404);

    writeFileSync(manifestPath, '{}');
    await action.click();
    await expect(source.getByText('Source is unavailable.', { exact: true })).toBeVisible();
    await source.getByRole('button', { name: 'Close' }).click();
    const updated = await publishFixtureReview(api);
    await expect(updated).toBeOK();
    const changed = (await updated.json()).batch.comments;
    expect(changed).toMatchObject([{ id: batch.comments[0].id, pin: { selector: '#cta' } }]);
    expect(changed[0].pin).not.toHaveProperty('component_source');
    await page.reload();
    await expect(card).toBeVisible();
    await expect(action).toHaveCount(0);
  } finally {
    writeFileSync(manifestPath, manifest);
    await api.dispose();
  }
});
