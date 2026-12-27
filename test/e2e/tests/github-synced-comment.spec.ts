import { test, expect } from '@playwright/test';
import * as fs from 'fs';
import {
  addComment, clearAllComments, getMdPath, loadPage, mdSection, switchToDocumentView,
  getReviewFilePath, roundComplete, publishFixtureReview } from './helpers';

test.describe('GitHub-synced comment badge', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('renders .github-badge when comment.github_id is set in the review file', async ({ page, request }) => {
    const mdPath = await getMdPath(request);

    await addComment(request, mdPath, 1, 'Synced from GitHub');

    await publishFixtureReview(request);
    const hunkyardJsonPath = await getReviewFilePath(request);

    await expect(async () => {
      expect(fs.readFileSync(hunkyardJsonPath, 'utf8')).toContain('Synced from GitHub');
    }).toPass();

    const hunkyardJson = JSON.parse(fs.readFileSync(hunkyardJsonPath, 'utf8'));
    let stamped = false;
    for (const fileKey of Object.keys(hunkyardJson.files)) {
      for (const comment of hunkyardJson.files[fileKey].comments) {
        comment.github_id = 12345;
        stamped = true;
      }
    }
    expect(stamped).toBeTruthy();
    fs.writeFileSync(hunkyardJsonPath, JSON.stringify(hunkyardJson, null, 2));

    // Use round-complete to force the daemon to reload the file
    // deterministically (avoids mtime-poll race on Windows CI).
    await roundComplete(request);

    await loadPage(page);
    await switchToDocumentView(page);

    const section = await mdSection(page);
    const badge = section.locator('.github-badge');
    await expect(badge).toHaveCount(1);
    await expect(badge).toHaveText('GitHub');
    await expect(badge).toHaveAttribute('title', 'Synced from GitHub');
  });
});
