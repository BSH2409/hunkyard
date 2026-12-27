import { test, expect, type Locator, type Page } from '@playwright/test';
import { clearAllComments, loadPage, goSection, diffLine, openLineComment, showLine, type DiffSide } from './helpers';

// First changed line of the given type on one side, as { line, text }.
async function firstChangedLine(page: Page, item: Locator, side: DiffSide): Promise<{ line: number; text: string }> {
  const code = side === 'old' ? 'code[data-deletions]' : 'code[data-additions]';
  const type = side === 'old' ? 'change-deletion' : 'change-addition';
  // The list is virtualized: scroll until a row of that type is mounted.
  const rows = item.locator(`${code} [data-content] > [data-line-type="${type}"]`);
  await showLine(page, rows);
  const row = rows.first();
  const line = Number(await row.getAttribute('data-line'));
  expect(line).toBeGreaterThan(0);
  const text = (await diffLine(item, line, side).first().textContent()) ?? '';
  expect(text.trim()).not.toBe('');
  return { line, text: text.replace(/\n$/, '') };
}

async function suggestOn(page: Page, item: Locator, line: number, side: DiffSide): Promise<Locator> {
  const form = await openLineComment(page, item, line, side);
  await form.locator('.btn', { hasText: '± Suggest' }).click();
  return form.locator('textarea');
}

test.describe('Old-side suggest button', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('Suggest inserts the old content on a deletion line and the new content on an addition line', async ({ page }) => {
    await loadPage(page);
    const section = await goSection(page);

    const old = await firstChangedLine(page, section, 'old');
    // The same line number on the new side holds different text, so an
    // old-side suggestion that reads the new file is caught.
    const newText = (await diffLine(section, old.line, 'new').first().textContent()) ?? '';
    expect(newText.trim()).not.toBe(old.text.trim());
    const oldTextarea = await suggestOn(page, section, old.line, 'old');
    await expect.poll(() => oldTextarea.inputValue()).toBe('```suggestion\n' + old.text + '\n```');
    // Close it so the next form is the only one open.
    await section.locator('.comment-form').getByRole('button', { name: 'Cancel' }).click();
    await expect(section.locator('.comment-form')).toHaveCount(0);

    const added = await firstChangedLine(page, section, 'new');
    const newTextarea = await suggestOn(page, section, added.line, 'new');
    await expect.poll(() => newTextarea.inputValue()).toBe('```suggestion\n' + added.text + '\n```');
  });

  test('Suggest puts the block on lines of its own', async ({ page }) => {
    await loadPage(page);
    const section = await goSection(page);
    const { line, text } = await firstChangedLine(page, section, 'new');
    const form = await openLineComment(page, section, line);
    const textarea = form.locator('textarea');
    await textarea.fill('Use this:thanks');
    await textarea.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(9, 9));
    await form.locator('.btn', { hasText: '± Suggest' }).click();
    await expect(textarea).toHaveValue('Use this:\n```suggestion\n' + text + '\n```\nthanks');
    // The suggested code is selected, ready to be typed over.
    expect(await textarea.evaluate((el: HTMLTextAreaElement) => el.value.slice(el.selectionStart, el.selectionEnd))).toBe(text);
  });
});
