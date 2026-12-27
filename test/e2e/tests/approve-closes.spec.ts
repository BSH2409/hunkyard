import { test, expect } from '@playwright/test';
import { existsSync, mkdtempSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import * as os from 'node:os';
import * as path from 'node:path';

// A standalone daemon (the shared fixtures must keep running) with a 2-second
// approval grace (test mode only): approving with no agent attached ends it.
let root: string, home: string, repo: string, env: NodeJS.ProcessEnv, daemon: ChildProcess;
const binary = process.env.HUNKYARD_BIN || path.resolve(__dirname, '../../../hunkyard');

function sessionEntry(pid: number | undefined): { port: number; review_path: string } | null {
  const sessions = path.join(home, '.hunkyard', 'sessions');
  try {
    for (const name of readdirSync(sessions)) {
      if (!name.endsWith('.json')) continue;
      const entry = JSON.parse(readFileSync(path.join(sessions, name), 'utf8'));
      if (entry.pid === pid) return entry;
    }
  } catch { /* not written yet */ }
  return null;
}

test.beforeAll(() => {
  root = mkdtempSync(path.join(os.tmpdir(), 'hunkyard-approve-'));
  home = path.join(root, 'home');
  repo = path.join(root, 'repo');
  mkdirSync(home);
  mkdirSync(repo);
  env = { ...process.env, HOME: home, USERPROFILE: home, CLAUDE_CONFIG_DIR: path.join(home, '.claude'), CODEX_HOME: path.join(home, '.codex'), HUNKYARD_PREFERENCES_HOME: path.join(home, '.hunkyard'), HUNKYARD_NO_INTEGRATION_CHECK: '1', HUNKYARD_NO_UPDATE_CHECK: '1', HUNKYARD_TEST_MODE: '1', HUNKYARD_APPROVAL_GRACE_SECONDS: '2', HUNKYARD_OWNER_ID: `codex:approve-fixture:${root}` };
  const git = (...args: string[]) => execFileSync('git', ['-c', 'core.hooksPath=/dev/null', ...args], { cwd: repo, env, encoding: 'utf8' });
  git('init', '-q', '-b', 'main');
  git('config', 'user.name', 'Fixture');
  git('config', 'user.email', 'fixture@example.invalid');
  writeFileSync(path.join(repo, 'a.go'), 'package a\n');
  git('add', 'a.go');
  git('commit', '-qm', 'base');
  writeFileSync(path.join(repo, 'a.go'), 'package a\n\nvar X = 1\n');
});

test.afterAll(async () => {
  if (daemon?.exitCode === null && daemon?.signalCode === null) {
    const exited = once(daemon, 'exit');
    daemon.kill('SIGTERM');
    await exited;
  }
  if (root) rmSync(root, { recursive: true, force: true });
});

test('approving with no agent attached ends the daemon and tells the open tab', async ({ page }) => {
  daemon = spawn(binary, ['_serve', '--no-open', '--host', '127.0.0.1', '--port', '0'], { cwd: repo, env, stdio: 'ignore' });
  const exited = once(daemon, 'exit');
  let entry: { port: number; review_path: string } | null = null;
  await expect.poll(() => (entry = sessionEntry(daemon.pid)) && entry.port, { timeout: 15_000 }).toBeTruthy();
  const url = `http://localhost:${entry!.port}`;
  await expect.poll(async () => (await page.request.get(url + '/api/session')).status()).toBe(200);
  await page.goto(url);
  await expect(page.locator('.loading')).toBeHidden();

  await page.locator('#finishBtn').click();
  const dialog = page.getByRole('dialog', { name: 'Submit review', exact: true });
  await dialog.getByLabel('Approve', { exact: true }).check();
  const posted = page.waitForResponse(response => response.url().endsWith('/api/finish') && response.request().method() === 'POST');
  await dialog.getByRole('button', { name: 'Submit review', exact: true }).click();
  expect((await (await posted).json()).batch.disposition).toBe('approve');

  // No agent acknowledges the approval: the grace ends the daemon.
  await exited;
  await expect.poll(async () => page.request.get(url + '/api/health').then(() => 'up', () => 'down')).toBe('down');
  // The tab saw server-shutdown; a closed review is not a paused one.
  await expect(page.locator('#finishBtn')).toHaveText('Session complete');
  await expect(page.locator('#pausedOverlay')).toBeHidden();
  const key = path.basename(entry!.review_path);
  expect(existsSync(path.join(home, '.hunkyard', 'sessions', `${key}.json`))).toBe(false);
  expect(existsSync(path.join(entry!.review_path, 'paused.json'))).toBe(false);
  // The approval stays queued for the agent.
  expect(existsSync(path.join(entry!.review_path, 'feedback', 'state.json'))).toBe(true);
});
