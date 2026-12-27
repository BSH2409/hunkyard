import { test, expect } from '@playwright/test';
import type { Page } from '@playwright/test';
import { addComment, clearAllComments, fileHeader, loadPage, revealFile } from './helpers';

async function switchSkillToDocumentView(page: Page) {
  await revealFile(page, 'skill.md');
  await fileHeader(page, 'skill.md').locator('.file-header-toggle .toggle-btn[data-mode="document"]').click();
  const section = page.locator('[id="file-section-skill.md"].pierre-document');
  await expect(section.locator('.document-wrapper')).toBeVisible();
  return section;
}

test.describe('Markdown frontmatter — skill.md', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('renders YAML frontmatter as commentable highlighted code', async ({ page, request }) => {
    const frontmatterComment = await addComment(request, 'skill.md', 2, 'Frontmatter comment');
    const bodyComment = await addComment(request, 'skill.md', 10, 'Body comment');
    await loadPage(page);
    const section = await switchSkillToDocumentView(page);

    await expect(section.locator('h1', { hasText: 'this would become an h1' })).toHaveCount(0);
    for (const line of [1, 8]) {
      const row = section.locator(`.line-block[data-start-line="${line}"]`);
      await expect(row).toBeVisible();
      await expect(row.locator('.fence-marker', { hasText: '---' })).toBeHidden();
    }
    await expect(section.locator('.line-block[data-start-line="2"] code.hunkyard-code')).toContainText('name: demo-skill');
    await expect(section.locator('.line-block[data-start-line="2"] code.hunkyard-code span[style*="--diffs-token"]').first()).toBeVisible();
    await expect(section.locator('.line-block[data-start-line="4"]')).toContainText('this would become an h1');
    await expect(section.locator('.line-block[data-start-line="4"] h1, .line-block[data-start-line="4"] h2')).toHaveCount(0);

    for (let line = 1; line <= 10; line++) {
      await expect(section.locator(`.line-block[data-start-line="${line}"]`)).toHaveCount(1);
    }

    const frontmatterCard = section.locator(`.comment-card[data-comment-id="${frontmatterComment.id}"]`);
    const bodyCard = section.locator(`.comment-card[data-comment-id="${bodyComment.id}"]`);
    await expect(frontmatterCard).toBeVisible();
    await expect(bodyCard).toBeVisible();
    await expect(frontmatterCard).toContainText('Frontmatter comment');
    await expect(bodyCard).toContainText('Body comment');
    await expect(section.locator('.line-block[data-start-line="2"].has-comment')).toBeVisible();
    await expect(section.locator('.line-block[data-start-line="10"].has-comment')).toBeVisible();
    await expect(section.locator('.line-block[data-start-line="2"]')).toContainText('name: demo-skill');
    await expect(section.locator('.line-block[data-start-line="10"]')).toContainText('Skill Body');
  });
});
