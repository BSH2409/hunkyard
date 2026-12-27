import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, switchToDocumentView } from './helpers';

test.describe('Markdown Rendering — plan.md', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('document view renders headings, tables, code, lists, task items, blockquotes, nested bullets and gutters', async ({ page }) => {
    await loadPage(page);
    const section = await switchToDocumentView(page);

    const h1 = section.locator('h1', { hasText: 'Authentication Plan' });
    await expect(h1).toBeVisible();

    const h2s = section.locator('h2');
    await expect(h2s).not.toHaveCount(0);

    await expect(section.locator('h2', { hasText: 'Overview' })).toBeVisible();
    await expect(section.locator('h2', { hasText: 'Design Decisions' })).toBeVisible();
    await expect(section.locator('h2', { hasText: 'Implementation Steps' })).toBeVisible();
    await expect(section.locator('h2', { hasText: 'Open Questions' })).toBeVisible();
    await expect(section.locator('h2', { hasText: 'Timeline' })).toBeVisible();

    const tables = section.locator('table');
    await expect(tables.first()).toBeVisible();

    const thElements = section.locator('th');
    await expect(thElements).not.toHaveCount(0);

    await expect(section.locator('th', { hasText: 'Decision' })).toBeVisible();
    await expect(section.locator('th', { hasText: 'Options' })).toBeVisible();
    await expect(section.locator('th', { hasText: 'Chosen' })).toBeVisible();
    await expect(section.locator('th', { hasText: 'Rationale' })).toBeVisible();

    const tdElements = section.locator('td');
    await expect(tdElements).not.toHaveCount(0);

    await expect(section.getByRole('cell', { name: 'API keys', exact: true })).toBeVisible();

    const codeLines = section.locator('.line-block:has(> .line-content.code-line)');
    await expect(codeLines.first()).toBeVisible();

    const funcLine = codeLines.filter({ hasText: 'func authMiddleware' });
    await expect(funcLine).toHaveCount(1);
    await expect(codeLines.filter({ hasText: 'return func(w http.ResponseWriter' })).toHaveCount(1);

    const tokens = funcLine.locator('code.hunkyard-code span[style*="--diffs-token"]');
    await expect(tokens.first()).toBeVisible();
    await expect(tokens.filter({ hasText: /^func$/ }).first()).toBeVisible();

    const olElements = section.locator('ol');
    await expect(olElements.first()).toBeVisible();

    const liElements = section.locator('ol li');
    await expect(liElements).not.toHaveCount(0);

    await expect(section.locator('ol li', { hasText: 'Add auth middleware' })).toBeVisible();
    await expect(section.locator('ol li', { hasText: 'Write integration tests' })).toBeVisible();

    const uncheckedItem = section.getByRole('checkbox', { name: /^Create migration/ });
    await expect(uncheckedItem).toBeVisible();
    await expect(uncheckedItem).not.toBeChecked();
    await expect(uncheckedItem).toBeDisabled();

    const checkedItem = section.getByRole('checkbox', { name: /^Define key format/ });
    await expect(checkedItem).toBeChecked();
    await expect(section.locator('li.task-list-item', { hasText: /^\[[ x]\]/ })).toHaveCount(0);

    const blockquotes = section.locator('blockquote');
    await expect(blockquotes.first()).toBeVisible();

    await expect(section.locator('blockquote', { hasText: 'rate-limit' })).toBeVisible();

    // Match by visible text rather than line number, because plan.md line
    // offsets shift with fixture edits.
    const items = [
      'Top alpha',
      'Nested alpha-one',
      'Nested alpha-two',
      'Top beta',
      'Nested beta-one',
      'Deep beta-one-a',
      'Nested beta-two',
      'Top gamma',
    ];

    const startLines = new Set<string>();
    for (const text of items) {
      const block = section.locator('.line-block', { hasText: text }).first();
      await expect(block).toBeVisible();
      const startLine = await block.getAttribute('data-start-line');
      expect(startLine, `block for "${text}" must expose data-start-line`).not.toBeNull();
      startLines.add(startLine!);
    }

    expect(startLines.size).toBe(items.length);

    await expect(section.locator('.line-block ul.hunkyard-list-wrapper').first()).toBeVisible();

    const lineGutters = section.locator('.line-gutter');
    await expect(lineGutters.first()).toBeVisible();

    const lineNums = section.locator('.line-gutter .line-num');
    await expect(lineNums.first()).toBeVisible();

    const firstLineNumText = await lineNums.first().textContent();
    const firstNum = parseInt(firstLineNumText?.trim() || '0', 10);
    expect(firstNum).toBeGreaterThan(0);
  });
});
