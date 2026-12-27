import { test, expect, type APIRequestContext } from '@playwright/test';
import * as fs from 'fs';
import * as path from 'path';
import { clearAllComments, loadPage, goSection, fileHeader, jsSection, publishFixtureReview, sessionCwd, signalRoundComplete } from './helpers';

const MARKER = '// since-last-review marker';

async function servedServerGo(request: APIRequestContext) {
  return (await request.get('/api/file?path=server.go')).json() as Promise<{ content: string; file_hash: string }>;
}

async function writeServerGo(request: APIRequestContext, file: string, content: string) {
  const previousHash = (await servedServerGo(request)).file_hash;
  fs.writeFileSync(file, content);
  await expect(await signalRoundComplete(request)).toBeOK();
  // The viewed state compares the hash, so wait for it as well as the content.
  await expect.poll(async () => {
    const served = await servedServerGo(request);
    return served.content.includes(MARKER) === content.includes(MARKER) && served.file_hash !== previousHash;
  }, { timeout: 15_000 }).toBe(true);
}

async function appendMarker(request: APIRequestContext) {
  const file = path.join(await sessionCwd(request), 'server.go');
  const original = fs.readFileSync(file, 'utf8');
  await writeServerGo(request, file, original + MARKER + '\n');
  return () => writeServerGo(request, file, original);
}

// A timed-out attempt closes its request before it can restore the file.
test.beforeEach(async ({ request }) => {
  if (!(await servedServerGo(request)).content.includes(MARKER)) return;
  const file = path.join(await sessionCwd(request), 'server.go');
  await writeServerGo(request, file, fs.readFileSync(file, 'utf8').replace(MARKER + '\n', ''));
});

test('since last review shows only what changed after publishing', async ({ page, request }) => {
  await clearAllComments(request);
  await expect(await publishFixtureReview(request)).toBeOK();
  const restore = await appendMarker(request);
  try {
    await loadPage(page);
    await page.locator('#sinceToggle .toggle-btn[data-since="published"]').click();
    await expect((await goSection(page)).getByText(MARKER)).toBeVisible();
    await expect(fileHeader(page, 'server.go').locator('.file-header-stats')).toHaveText('+1');
    await expect(page.locator('#fileTreeStats')).toHaveText('+1');
    const body = await (await request.get('/api/file/diff?path=server.go&since=published')).json();
    expect(body.since).toBe('published');
    const added = body.hunks.flatMap((h: { Lines: { Type: string; Content: string }[] }) => h.Lines).filter((l: { Type: string }) => l.Type === 'add');
    expect(added.map((l: { Content: string }) => l.Content)).toEqual([MARKER]);
    await expect(await jsSection(page)).toContainText('No changes since your last review.');
    await expect(fileHeader(page, 'handler.js').locator('.file-header-stats')).toHaveCount(0);
    await page.locator('#sinceToggle .toggle-btn[data-since="all"]').click();
    await expect(page.locator('#sinceToggle .toggle-btn[data-since="all"]')).toHaveAttribute('aria-pressed', 'true');
  } finally {
    await restore();
  }
});

test('a viewed file that changes afterwards is un-viewed and badged', async ({ page, request }) => {
  await clearAllComments(request);
  await loadPage(page);
  await goSection(page);
  const viewed = fileHeader(page, 'server.go').locator('.file-header-viewed input');
  await viewed.check();
  await expect(viewed).toBeChecked();
  // Leave the page so its own round reload cannot race the fresh load below.
  await page.goto('about:blank');
  const restore = await appendMarker(request);
  try {
    await loadPage(page);
    await goSection(page);
    await expect(fileHeader(page, 'server.go').locator('.file-header-changed')).toHaveText('Changed since you viewed');
    await expect(fileHeader(page, 'server.go').locator('.file-header-viewed input')).not.toBeChecked();
  } finally {
    await restore();
  }
});

test('without a published review the toggle goes back to the full diff it shows', async ({ page, request }) => {
  await clearAllComments(request);
  await page.route(url => url.pathname === '/api/file/diff' && url.searchParams.has('since'), async route => {
    const response = await route.fetch({ url: route.request().url().replace('&since=published', '') });
    await route.fulfill({ response, json: { ...await response.json(), since_unavailable: true } });
  });
  await loadPage(page);
  await page.locator('#sinceToggle .toggle-btn[data-since="published"]').click();
  await expect(page.getByText('No review published yet. Showing the full diff.')).toBeVisible();
  await expect(page.locator('#sinceToggle .toggle-btn[data-since="all"]')).toHaveAttribute('aria-pressed', 'true');
});
