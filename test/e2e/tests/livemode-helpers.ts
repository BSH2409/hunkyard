import { expect, type Page, type APIRequestContext, type FrameLocator } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { readFile, rename, writeFile } from 'node:fs/promises';
import { getReviewFilePath } from './helpers';

type StoredComment = {
  id: string;
  replies?: { id: string; author_kind: string; author: string; body: string; created_at: string; review_round: number }[];
};

/**
 * The helper cannot take the review lock, so a save by the server at the same
 * moment can hide the write from it; the file is then written again.
 */
export async function appendAgentReply(request: APIRequestContext, route: string, commentId: string, body: string) {
  const reviewFile = await getReviewFilePath(request);
  const id = 'rp_' + randomUUID();
  await expect(async () => {
    const review = JSON.parse(await readFile(reviewFile, 'utf8'));
    const comment = (review.files[route].comments as StoredComment[]).find(entry => entry.id === commentId);
    if (!comment) throw new Error('Missing persisted comment ' + commentId);
    const replies = (comment.replies ??= []);
    if (!replies.some(reply => reply.id === id)) {
      replies.push({
        id, author_kind: 'agent', author: 'Codex', body,
        created_at: new Date().toISOString(), review_round: review.review_round,
      });
    }
    const stagingPath = reviewFile + '.agent-reply';
    await writeFile(stagingPath, JSON.stringify(review));
    await rename(stagingPath, reviewFile);
    await expect.poll(async () => {
      const served = await (await request.get('/api/file/comments?path=' + encodeURIComponent(route))).json() as StoredComment[];
      return served.flatMap(entry => entry.replies ?? []).map(reply => reply.id);
    }, { timeout: 3_000 }).toContain(id);
  }).toPass();
}

export async function clearAllLivePins(request: APIRequestContext): Promise<void> {
  const resp = await request.delete('/api/comments');
  expect(resp.ok()).toBeTruthy();
}

export async function waitForAgentReady(page: Page): Promise<void> {
  await page.goto('/live');
  await expect(page.locator('#hunkyardLiveIframe')).toBeVisible({ timeout: 15_000 });
  await expect.poll(
    () => page.evaluate(() => {
      const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
        .__hunkyardLiveMessages;
      return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
    }),
    { timeout: 15_000 },
  ).toBe(true);
}

export async function enterPinMode(page: Page): Promise<void> {
  const pinBtn = page.locator('#liveModeToggle button[data-mode="pin"]');
  await expect(pinBtn).toBeVisible();
  await expect(pinBtn).toBeEnabled();
  if (!(await pinBtn.evaluate((el) => el.classList.contains('active')))) {
    await pinBtn.click();
  }
  await expect(pinBtn).toHaveClass(/active/);
}

export async function exitPinMode(page: Page): Promise<void> {
  const navBtn = page.locator('#liveModeToggle button[data-mode="navigate"]');
  await navBtn.click();
  await expect(navBtn).toHaveClass(/active/);
}

export function getIframe(page: Page): FrameLocator {
  return page.frameLocator('#hunkyardLiveIframe');
}

export async function clickInIframe(
  page: Page,
  selector: string,
  button: 'left' | 'right' = 'left',
): Promise<void> {
  const target = getIframe(page).locator(selector);
  await target.scrollIntoViewIfNeeded();
  await expect(target).toBeVisible();
  await target.click({ button });
}

export async function forgeUnauthedWrite(
  page: Page,
  body: Record<string, unknown>,
  apiOrigin: string,
): Promise<{ ok: boolean; status?: number; error?: string }> {
  return getIframe(page).locator('body').evaluate(async (_body, args) => {
    try {
      const r = await fetch(`${args.apiOrigin}/api/file/comments?path=/`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(args.body),
      });
      return { ok: r.ok, status: r.status };
    } catch (e) {
      return { ok: false, error: String(e) };
    }
  }, { apiOrigin, body });
}

export async function setViewportPreset(
  page: Page,
  preset: 'mobile' | 'tablet' | 'desktop' | 'fit',
): Promise<void> {
  const button = page.locator(`#liveViewportToggle button[data-viewport="${preset}"]`);
  await button.click();
  await expect(button).toHaveAttribute('aria-pressed', 'true');
}

/**
 * Clears the chrome's `__hunkyardLiveMessages` log first, so a later
 * waitAgentReadyAfterRoute() / openPinComposerNoNav() waits for the NEW
 * document's agent-ready instead of matching the previous page's handshake.
 */
export async function setIframeRoute(page: Page, path: string): Promise<void> {
  await expect(page.locator('#hunkyardLiveIframe')).toBeVisible({ timeout: 15_000 });
  await page.evaluate((p) => {
    const ifr = document.getElementById('hunkyardLiveIframe') as HTMLIFrameElement | null;
    if (!ifr) throw new Error('#hunkyardLiveIframe not found');
    (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    ifr.src = new URL(p, ifr.src).toString();
  }, path);
  await expect.poll(
    () => page.evaluate((p) => {
      const ifr = document.getElementById('hunkyardLiveIframe') as HTMLIFrameElement | null;
      return ifr?.src.endsWith(p) ?? false;
    }, path),
    { timeout: 5_000 },
  ).toBe(true);
}

export async function navigateInIframe(
  page: Page,
  selector: string,
  expectedRoute: string,
): Promise<void> {
  await getIframe(page).locator(selector).click();
  await expect(page.locator('#liveRouteName')).toHaveText(expectedRoute, { timeout: 10_000 });
}

export const PIN_TARGET = '#primary-btn';

export const NAV_OTHER = '#dash-link';

export async function openPinComposer(
  page: Page,
  selector: string = PIN_TARGET,
): Promise<void> {
  await waitForAgentReady(page);
  await openPinComposerNoNav(page, selector);
}

export async function seedLivePin(
  request: APIRequestContext,
  body: string,
  anchor: {
    pathname: string;
    css_selector: string;
    tag_chain: string[];
    accessible_name?: string;
    role?: string;
    landmark?: string;
    outer_html?: string;
    viewport_width?: number;
    viewport_height?: number;
  },
): Promise<{ id: string }> {
  const fullAnchor = {
    accessible_name: '',
    role: '',
    landmark: '',
    outer_html: '',
    viewport_width: 1280,
    viewport_height: 800,
    ...anchor,
  };
  const resp = await request.post(
    `/api/file/comments?path=${encodeURIComponent(anchor.pathname)}`,
    {
      data: {
        start_line: 0,
        end_line: 0,
        body,
        dom_anchor: fullAnchor,
      },
    },
  );
  if (!resp.ok()) {
    throw new Error(`seedLivePin failed: ${resp.status()} ${await resp.text()}`);
  }
  return resp.json() as Promise<{ id: string }>;
}

export async function openPinComposerNoNav(
  page: Page,
  selector: string = PIN_TARGET,
): Promise<void> {
  await waitAgentReadyAfterRoute(page);
  await enterPinMode(page);
  const target = getIframe(page).locator(selector);
  await target.scrollIntoViewIfNeeded();
  await target.click();
  await expect(page.locator('.hunkyard-live-composer')).toBeVisible();
}

export async function waitAgentReadyAfterRoute(page: Page): Promise<void> {
  await expect.poll(
    () => page.evaluate(() => {
      const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
        .__hunkyardLiveMessages;
      return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
    }),
    { timeout: 15_000 },
  ).toBe(true);
}

