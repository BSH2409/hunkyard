import { rmSync } from 'node:fs';
import { execFileSync, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import * as path from 'node:path';

export const binary = process.env.HUNKYARD_BIN || path.resolve(__dirname, '../../../hunkyard');

/** Stops every daemon a spec started with root/home as its home, then deletes root. */
export async function removeDaemonFixture(root: string, ...daemons: (ChildProcess | null | undefined)[]) {
  if (!root) return;
  const home = path.join(root, 'home');
  // A signal kills the daemon at once on Windows, and a git it was running keeps the repository open.
  try { execFileSync(binary, ['stop', '--all'], { env: { ...process.env, HOME: home, USERPROFILE: home }, stdio: 'ignore' }); } catch { /* none left */ }
  for (const daemon of daemons) {
    if (!daemon || daemon.exitCode !== null || daemon.signalCode !== null) continue;
    const exited = once(daemon, 'exit');
    daemon.kill('SIGTERM');
    await exited;
  }
  try {
    rmSync(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  } catch (error) {
    // Windows can hold a folder longer than a test should wait, and the runner is thrown away.
    if (process.platform !== 'win32' || (error as NodeJS.ErrnoException).code !== 'EBUSY') throw error;
  }
}
