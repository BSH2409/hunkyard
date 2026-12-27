import { test, expect } from '@playwright/test';
import { clearAllComments, loadPage, revealFile, setDiffStyle } from './helpers';

test.describe('Unified diff — comment range scoping', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('single-line comment on new-side context line below a deletion block does not highlight the deletion', async ({ page, request }) => {
    const diffRes = await request.get('/api/file/diff?path=legacy.go');
    const diffData = await diffRes.json();
    const hunks = diffData.hunks || [];
    expect(hunks.length).toBeGreaterThan(0);

    const allLines = hunks.flatMap((h: { Lines: { Type: string; OldNum: number; NewNum: number }[] }) => h.Lines);
    const delAt13 = allLines.find((l: { Type: string; OldNum: number }) => l.Type === 'del' && l.OldNum === 13);
    const contextAt13 = allLines.find((l: { Type: string; NewNum: number }) => l.Type === 'context' && l.NewNum === 13);
    expect(delAt13).toBeTruthy();
    expect(contextAt13).toBeTruthy();

    const res = await request.post('/api/file/comments?path=legacy.go', {
      data: { start_line: 13, end_line: 13, body: 'comment on Keep1' },
    });
    expect(res.ok()).toBeTruthy();

    await loadPage(page);

    await setDiffStyle(page, 'unified');

    const item = await revealFile(page, 'legacy.go');
    await expect(item.locator('.comment-card', { hasText: 'comment on Keep1' })).toBeVisible();

    const rows = item.locator('code[data-unified] [data-content] > [data-line]');
    await expect(rows.filter({ hasText: 'func Keep1() {}' })).toBeVisible();
    await expect(rows.filter({ hasText: 'func Old6() {}' })).toBeVisible();
    await expect.poll(() => rows.evaluateAll(els => {
      const probe = document.createElement('span');
      probe.style.backgroundColor = 'var(--hunkyard-comment-range-bg)';
      document.body.appendChild(probe);
      const tint = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return els.filter(el => getComputedStyle(el).backgroundColor === tint)
        .map(el => `${(el as HTMLElement).dataset.line}:${(el as HTMLElement).dataset.lineType}:${el.textContent!.trim()}`);
    }))
      .toEqual(['13:context:func Keep1() {}']);
  });
});
