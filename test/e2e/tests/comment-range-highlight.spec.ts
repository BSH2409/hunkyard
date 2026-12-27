import { test, expect, type Locator, type APIRequestContext } from '@playwright/test';
import { addComment, clearAllComments, loadPage, goSection, switchToDocumentView, reviewScroller, setDiffStyle } from './helpers';

async function expectDocumentHighlightRanges(section: Locator, ranges: Array<[number, number]>) {
  await expect(async () => {
    const states = await section.locator('.line-block[data-start-line][data-end-line]').evaluateAll(elements =>
      elements.map((element) => {
        const block = element as HTMLElement;
        return {
          range: `${block.dataset.startLine}-${block.dataset.endLine}`,
          start: Number(block.dataset.startLine),
          end: Number(block.dataset.endLine),
          highlighted: block.classList.contains('has-comment'),
        };
      }),
    );
    const expected = states
      .filter(block => ranges.some(([from, to]) => block.end >= from && block.start <= to))
      .map(block => block.range);
    expect(expected.length).toBeGreaterThan(0);
    expect(states.filter(block => block.highlighted).map(block => block.range)).toEqual(expected);
  }).toPass();
}

test.describe('Comment Range Highlighting — Document View', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('multi-line and single-line comments highlight exactly their blocks; deleting clears it', async ({ page, request }) => {
    const ranged = await request.post('/api/file/comments?path=plan.md', {
      data: { start_line: 3, end_line: 7, body: 'Range test' },
    });
    expect(ranged.ok()).toBeTruthy();
    await addComment(request, 'plan.md', 1, 'Single line');

    await loadPage(page);
    const section = await switchToDocumentView(page);
    await expect(section.locator('.comment-card')).toHaveCount(2);
    await expectDocumentHighlightRanges(section, [[3, 7], [1, 1]]);

    const rangedCard = section.locator('.comment-card', { hasText: 'Range test' });
    await rangedCard.hover();
    await rangedCard.locator('.comment-actions .delete-btn').click();
    await expect(section.locator('.comment-card')).toHaveCount(1);
    await expect(section.locator('.comment-card', { hasText: 'Single line' })).toBeVisible();
    await expectDocumentHighlightRanges(section, [[1, 1]]);
  });
});

type RowState = { index: number; line: number; type: string; tinted: boolean };

async function rowStates(item: Locator, column: 'unified' | 'additions' | 'deletions'): Promise<RowState[]> {
  const rows = item.locator(`code[data-${column}] [data-content] > [data-line]`);
  await expect(rows.first()).toBeVisible();
  return rows.evaluateAll(els => {
    const probe = document.createElement('span');
    probe.style.backgroundColor = 'var(--hunkyard-comment-range-bg)';
    document.body.appendChild(probe);
    const tint = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return els.map((el, index) => ({
      index,
      line: Number((el as HTMLElement).dataset.line),
      type: (el as HTMLElement).dataset.lineType || '',
      tinted: getComputedStyle(el).backgroundColor === tint,
    }));
  });
}

// Pierre virtualizes lines inside a file too: an annotation below the fold
// stays unslotted until its line mounts. Wheel down through the file until
// the comment (and the lines around it) is on screen.
async function showCard(item: Locator, body: string) {
  const page = item.page();
  const card = item.locator('.comment-card', { hasText: body });
  await expect(card).toBeAttached();
  await expect(async () => {
    if (!(await card.isVisible())) {
      const box = await reviewScroller(page).boundingBox();
      await page.mouse.move(box!.x + box!.width / 2, box!.y + box!.height / 2);
      await page.mouse.wheel(0, 300);
    }
    await expect(card).toBeVisible({ timeout: 500 });
  }).toPass({ timeout: 15_000 });
}

type DiffLine = { Type: string; OldNum: number; NewNum: number };
type Hunk = { Lines: DiffLine[] };

async function serverHunks(request: APIRequestContext): Promise<Hunk[]> {
  const res = await request.get('/api/file/diff?path=server.go');
  const data = await res.json();
  const hunks = (data.hunks || []) as Hunk[];
  expect(hunks.length).toBeGreaterThan(0);
  return hunks;
}

function bracketedChange(hunks: Hunk[], which: 'first' | 'last') {
  const found: { startLine: number; endLine: number; delOld: number }[] = [];
  for (const hunk of hunks) {
    const lines = hunk.Lines;
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].Type !== 'del') continue;
      const before = lines.slice(0, i).reverse().find(l => l.Type !== 'del');
      const after = lines.slice(i + 1).find(l => l.Type === 'context');
      if (before?.Type === 'context' && after) {
        found.push({ startLine: before.NewNum, endLine: after.NewNum, delOld: lines[i].OldNum });
      }
    }
  }
  expect(found.length, 'fixture needs a deletion bracketed by context lines').toBeGreaterThan(0);
  return which === 'first' ? found[0] : found[found.length - 1];
}

test.describe('Comment Range Highlighting — Unified Diff', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('multi-line comment highlights all lines including deletions', async ({ page, request }) => {
    const { startLine, endLine } = bracketedChange(await serverHunks(request), 'first');

    const res = await request.post('/api/file/comments?path=server.go', {
      data: { start_line: startLine, end_line: endLine, body: 'Unified range test' },
    });
    expect(res.ok()).toBeTruthy();

    await loadPage(page);
    await setDiffStyle(page, 'unified');
    const item = await goSection(page);
    await showCard(item, 'Unified range test');

    await expect(async () => {
      const states = await rowStates(item, 'unified');
      const isNew = (r: RowState) => r.type !== 'change-deletion';
      const startIdx = states.find(r => r.line === startLine && isNew(r))?.index;
      const endIdx = states.find(r => r.line === endLine && isNew(r))?.index;
      expect(startIdx).toBeDefined();
      expect(endIdx).toBeDefined();
      const expected = states.filter(r => r.index >= startIdx! && r.index <= endIdx!).map(r => r.index);
      // The span must include a deletion row, or this proves nothing.
      expect(states.filter(r => expected.includes(r.index) && r.type === 'change-deletion').length).toBeGreaterThan(0);
      expect(states.filter(r => r.tinted).map(r => r.index)).toEqual(expected);
    }).toPass();
  });

  test('deletion lines within comment range get the comment tint', async ({ page, request }) => {
    const { startLine, endLine, delOld } = bracketedChange(await serverHunks(request), 'last');

    const res = await request.post('/api/file/comments?path=server.go', {
      data: { start_line: startLine, end_line: endLine, body: 'Spans deletion' },
    });
    expect(res.ok()).toBeTruthy();

    await loadPage(page);
    await setDiffStyle(page, 'unified');
    const item = await goSection(page);
    await showCard(item, 'Spans deletion');
    await expect.poll(async () => (await rowStates(item, 'unified'))
      .find(r => r.type === 'change-deletion' && r.line === delOld)?.tinted).toBe(true);
  });
});

test.describe('Comment Range Highlighting — Split Diff', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllComments(request);
  });

  test('multi-line comment highlights correct side in split view', async ({ page, request }) => {
    let startLine = 0;
    let endLine = 0;
    for (const hunk of await serverHunks(request)) {
      const adds = hunk.Lines.filter(l => l.Type === 'add');
      if (adds.length >= 3) { startLine = adds[0].NewNum; endLine = adds[2].NewNum; break; }
    }
    expect(startLine).toBeGreaterThan(0);

    const res = await request.post('/api/file/comments?path=server.go', {
      data: { start_line: startLine, end_line: endLine, body: 'Split range test' },
    });
    expect(res.ok()).toBeTruthy();

    await loadPage(page);
    await setDiffStyle(page, 'split');
    const item = await goSection(page);
    await showCard(item, 'Split range test');

    const expectedLines = Array.from({ length: endLine - startLine + 1 }, (_, i) => startLine + i);
    await expect.poll(async () => (await rowStates(item, 'additions')).filter(r => r.tinted).map(r => r.line))
      .toEqual(expectedLines);
    expect((await rowStates(item, 'deletions')).filter(r => r.tinted)).toEqual([]);
  });
});
