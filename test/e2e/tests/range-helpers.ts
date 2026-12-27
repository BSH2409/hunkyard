import { expect, type APIRequestContext } from '@playwright/test';
import * as fs from 'node:fs';
import { stateFilePath } from './state-file';

type RangeFixtureState = {
  base: string;
  head: string;
  defaultSHA: string;
  headAfter: string;
  fixtureDir: string;
};

let cachedState: RangeFixtureState | undefined;

function readState(): RangeFixtureState {
  if (cachedState) return cachedState;
  const port = process.env.HUNKYARD_TEST_RANGE_PORT || '3128';
  const text = fs.readFileSync(stateFilePath(port), 'utf8');
  const grab = (key: string) => {
    const m = text.match(new RegExp(`^${key}=(.+)$`, 'm'));
    if (!m) throw new Error(`fixture state missing ${key}`);
    return m[1];
  };
  cachedState = {
    base: grab('RANGE_BASE'),
    head: grab('RANGE_HEAD'),
    defaultSHA: grab('RANGE_DEFAULT'),
    headAfter: grab('RANGE_HEAD_AFTER'),
    fixtureDir: grab('HUNKYARD_FIXTURE_DIR'),
  };
  return cachedState;
}

export function rangeFixture(): RangeFixtureState {
  return readState();
}

export async function ensureRangeFocus(request: APIRequestContext) {
  const s = readState();
  const post = await request.post('/api/focus', {
    data: {
      kind: 'range',
      base_sha: s.base,
      head_sha: s.head,
      diff_scope: 'layer',
    },
  });
  expect(post.ok()).toBeTruthy();
}

export async function ensureStackedFocus(request: APIRequestContext, scope: 'layer' | 'full_stack' = 'layer') {
  const s = readState();
  const post = await request.post('/api/focus', {
    data: {
      kind: 'range',
      base_sha: s.base,
      head_sha: s.head,
      default_sha: s.defaultSHA,
      diff_scope: scope,
      is_stacked: true,
    },
  });
  expect(post.ok()).toBeTruthy();
}
