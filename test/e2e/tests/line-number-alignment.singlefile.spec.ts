import { test, expect, type Locator } from '@playwright/test';
import { loadPage } from './helpers';

// A correctly-aligned block sits ~0-3px off (ascender gap); the regression
// produced 7-9px. 4px is a comfortable, non-flaky threshold.
const MAX_DELTA = 4;

function topDelta(el: Locator): Promise<number> {
  return el.evaluate((node) => {
    const block = node.closest('.line-block');
    if (!block) throw new Error('no .line-block ancestor');
    const num = block.querySelector('.line-num');
    const content = block.querySelector('.line-content');
    if (!num || !content) throw new Error('missing gutter/content');

    // Range over the first non-whitespace text node gives the true top of the
    // first visual text line, independent of element box/margin.
    const walker = document.createTreeWalker(content, NodeFilter.SHOW_TEXT, {
      acceptNode(n) {
        return n.nodeValue && n.nodeValue.trim().length
          ? NodeFilter.FILTER_ACCEPT
          : NodeFilter.FILTER_REJECT;
      },
    });
    const textNode = walker.nextNode();
    if (!textNode) throw new Error('no text node');
    const range = document.createRange();
    range.setStart(textNode, 0);
    range.setEnd(textNode, 1);
    return Math.abs(range.getBoundingClientRect().top - num.getBoundingClientRect().top);
  });
}

test.describe('Line number alignment — Single File Mode', () => {
  test('h1, h2 and paragraph line numbers align with their first text line', async ({ page }) => {
    await loadPage(page);
    const targets: Array<[string, Locator]> = [
      ['h1', page.locator('h1#authentication-plan')],
      ['h2', page.locator('h2#overview')],
      ['paragraph', page.locator('.line-content > p', { hasText: 'adding API key authentication' })],
    ];
    for (const [name, el] of targets) {
      await expect(el, name).toBeVisible();
      await expect.poll(() => topDelta(el), { message: `${name} gutter alignment` }).toBeLessThanOrEqual(MAX_DELTA);
    }
  });
});
