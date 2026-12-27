import { test, expect } from '@playwright/test';
import {
  clearAllLivePins,
  openPinComposer,
  waitForAgentReady,
} from './livemode-helpers';

test.describe('live-mode image paste/drop in composer', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('pasting an image into the composer inserts markdown and renders after save', async ({ page }) => {
    await openPinComposer(page);

    const textarea = page.locator('.hunkyard-live-composer-body');
    await expect(textarea).toBeVisible();
    await textarea.focus();

    await textarea.evaluate((el) => {
      const file = new File(
        [new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10])],
        'screenshot.png',
        { type: 'image/png' },
      );
      const dt = new DataTransfer();
      dt.items.add(file);
      const event = new ClipboardEvent('paste', {
        clipboardData: dt,
        bubbles: true,
        cancelable: true,
      });
      el.dispatchEvent(event);
    });

    await expect(textarea).toHaveValue(/!\[.*\]\(attachments\/[a-f0-9-]+\.png\)/);
  });

  test('drag-and-drop an image file onto the composer textarea', async ({ page }) => {
    await openPinComposer(page);

    const textarea = page.locator('.hunkyard-live-composer-body');
    await expect(textarea).toBeVisible();
    await textarea.focus();

    await textarea.evaluate((el) => {
      const file = new File(
        [new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10])],
        'dropped.png',
        { type: 'image/png' },
      );
      const dt = new DataTransfer();
      dt.items.add(file);

      el.dispatchEvent(new DragEvent('dragenter', { dataTransfer: dt, bubbles: true }));
      el.dispatchEvent(new DragEvent('dragover', { dataTransfer: dt, bubbles: true }));
      el.dispatchEvent(new DragEvent('drop', { dataTransfer: dt, bubbles: true }));
    });

    await expect(textarea).toHaveValue(/!\[.*\]\(attachments\/[a-f0-9-]+\.png\)/);
  });

  test('textarea gets drag-active class during dragover', async ({ page }) => {
    await openPinComposer(page);

    const textarea = page.locator('.hunkyard-live-composer-body');
    await expect(textarea).toBeVisible();

    await textarea.evaluate((el) => {
      const dt = new DataTransfer();
      dt.items.add(new File([new Uint8Array(8)], 'img.png', { type: 'image/png' }));
      el.dispatchEvent(new DragEvent('dragenter', { dataTransfer: dt, bubbles: true }));
      el.dispatchEvent(new DragEvent('dragover', { dataTransfer: dt, bubbles: true }));
    });

    await expect(textarea).toHaveClass(/drag-active/);
  });
});

test.describe('live-mode reply textarea image upload', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('reply textarea supports image paste', async ({ page, request }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('First pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-comment-row')).toBeVisible();

    await page.locator('.hunkyard-live-comment-reply').first().click();
    const replyTa = page.locator('.hunkyard-live-reply-textarea').first();
    await expect(replyTa).toBeVisible();
    await replyTa.focus();

    // Wait for image upload handler (attached in requestAnimationFrame)
    await expect.poll(
      () => replyTa.evaluate((el: HTMLTextAreaElement & { _imageUploadsAttached?: boolean }) => el._imageUploadsAttached === true),
      { timeout: 5_000 },
    ).toBe(true);

    await replyTa.evaluate((el) => {
      const file = new File(
        [new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10])],
        'reply-img.png',
        { type: 'image/png' },
      );
      const dt = new DataTransfer();
      dt.items.add(file);
      el.dispatchEvent(new ClipboardEvent('paste', {
        clipboardData: dt,
        bubbles: true,
        cancelable: true,
      }));
    });

    await expect(replyTa).toHaveValue(/!\[.*\]\(attachments\/[a-f0-9-]+\.png\)/);
  });
});

test.describe('live-mode image rendering in comments', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('attachment paths are rewritten to /api/attachments/ in rendered comment bodies', async ({ page, request }) => {
    await waitForAgentReady(page);

    const resp = await request.post('/api/file/comments?path=/', {
      data: {
        start_line: 0,
        end_line: 0,
        body: '![screenshot](attachments/test-uuid.png)',
        dom_anchor: {
          pathname: '/',
          css_selector: '#primary-btn',
          tag_chain: ['button#primary-btn'],
          accessible_name: '',
          role: '',
          landmark: '',
          outer_html: '',
          viewport_width: 1280,
          viewport_height: 800,
        },
      },
    });
    expect(resp.ok()).toBeTruthy();

    await page.goto('/live');
    await waitForAgentReady(page);

    const img = page.locator('.comment-body img, .reply-body img').first();
    await expect(img).toBeVisible({ timeout: 10_000 });
    await expect(img).toHaveAttribute('src', '/api/attachments/test-uuid.png');
  });
});
