import { test, expect, type Page } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import { existsSync, mkdtempSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';

// Each review page gets its own daemon and home: trusting a project is saved
// in the user's global config, which the shared fixtures must not change.
const binary = process.env.HUNKYARD_BIN || path.resolve(__dirname, '../../../hunkyard');
let root: string, home: string, repo: string, env: NodeJS.ProcessEnv;
let daemon: ChildProcess | null = null;

test.skip(process.platform === 'win32', 'the hook is a shell command');

function daemonPort(): number | undefined {
  const sessions = path.join(home, '.hunkyard', 'sessions');
  if (!existsSync(sessions)) return undefined;
  return readdirSync(sessions).filter((name) => name.endsWith('.json'))
    .map((name) => JSON.parse(readFileSync(path.join(sessions, name), 'utf8')))
    .find((entry) => entry.pid === daemon?.pid)?.port;
}

function writeHook(command: string) {
  writeFileSync(path.join(repo, '.hunkyard.config.json'), JSON.stringify({ hooks: { on_finish_approved: 'inline:' + command } }));
}

async function openReview(page: Page, args: string[], pagePath: string) {
  daemon = spawn(binary, ['_serve', '--no-open', '--host', '127.0.0.1', '--port', '0', ...args], { cwd: repo, env, stdio: 'ignore' });
  await expect.poll(daemonPort, { timeout: 15_000 }).toBeTruthy();
  const url = `http://localhost:${daemonPort()}`;
  await expect.poll(async () => (await page.request.get(url + '/api/session')).status()).toBe(200);
  await page.goto(url + pagePath);
}

async function askForTrust(page: Page) {
  const trust = page.getByRole('dialog', { name: "Trust this project's instructions and commands?" });
  await expect(async () => {
    await page.locator('#finishBtn').click({ timeout: 1_000 });
    await expect(trust).toBeVisible({ timeout: 1_000 });
  }).toPass();
  return trust;
}

test.beforeEach(() => {
  root = mkdtempSync(path.join(os.tmpdir(), 'hunkyard-hooks-'));
  home = path.join(root, 'home');
  repo = path.join(root, 'repo');
  mkdirSync(home);
  mkdirSync(repo);
  env = { ...process.env, HOME: home, CLAUDE_CONFIG_DIR: path.join(home, '.claude'), CODEX_HOME: path.join(home, '.codex'), HUNKYARD_PREFERENCES_HOME: path.join(home, '.hunkyard'), HUNKYARD_NO_INTEGRATION_CHECK: '1', HUNKYARD_NO_UPDATE_CHECK: '1', HUNKYARD_TELEMETRY: '0', HUNKYARD_OWNER_ID: `codex:hooks-fixture:${root}` };
  const git = (...args: string[]) => execFileSync('git', ['-c', 'core.hooksPath=/dev/null', '-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', ...args], { cwd: repo, env });
  git('init', '-q', '-b', 'main');
  writeFileSync(path.join(repo, 'page.html'), '<!doctype html><title>Page</title><p>One</p>\n');
  writeHook('printf "$HUNKYARD_MODE" > "$HOME/hook-ran"');
  git('add', '.');
  git('commit', '-qm', 'base');
  writeFileSync(path.join(repo, 'page.html'), '<!doctype html><title>Page</title><p>Two</p>\n');
});

test.afterEach(async () => {
  if (daemon && daemon.exitCode === null && daemon.signalCode === null) {
    const exited = once(daemon, 'exit');
    daemon.kill('SIGTERM');
    await exited;
  }
  daemon = null;
  rmSync(root, { recursive: true, force: true });
});

test('submitting goes on when the hook is removed while the dialog asks about it', async ({ page }) => {
  await openReview(page, [], '/');
  const trust = await askForTrust(page);
  rmSync(path.join(repo, '.hunkyard.config.json'));
  await trust.getByRole('button', { name: 'Trust until they change' }).click();
  await expect(trust).toBeHidden();
  await expect(page.locator('#publishReviewDialog')).toBeVisible();
});

for (const review of [
  { name: 'code', args: [] as string[], page: '/', mode: 'diff' },
  { name: 'HTML preview', args: ['--preview-file', 'page.html'], page: '/preview', mode: 'preview' },
]) {
  test(`approving a ${review.name} review asks to trust the project's hook, then runs it`, async ({ page }) => {
    const args = review.args.map((arg) => arg === 'page.html' ? path.join(repo, arg) : arg);
    await openReview(page, args, review.page);
    const trust = await askForTrust(page);
    await expect(trust.locator('#projectPromptPreview')).toContainText('printf "$HUNKYARD_MODE"');

    // An edit made while the dialog is open has to be read before it is trusted.
    writeHook('printf "$HUNKYARD_MODE edited" > "$HOME/hook-ran"');
    await trust.getByRole('button', { name: 'Trust until they change' }).click();
    await expect(trust.locator('#projectPromptPreview')).toContainText('$HUNKYARD_MODE edited');
    await trust.getByRole('button', { name: 'Trust until they change' }).click();
    await expect(trust).toBeHidden();

    const publish = page.locator('#publishReviewDialog');
    await publish.locator('input[value="approve"]').check();
    await publish.locator('#publishReviewSubmit').click();
    await expect(page.locator('#waitingHeading')).toHaveText('Approved');
    const marker = path.join(home, 'hook-ran');
    await expect.poll(() => existsSync(marker) && readFileSync(marker, 'utf8')).toBe(review.mode + ' edited');
  });
}
