// When automatic maintenance and auto polish run next, as `hunkyard preferences
// status --json` reports it under `schedule`
// (internal/preferences/schedule.go).

import type { Job, JobTiming, RunNow, Schedule } from '../types'

export const START_GRACE_MS = 60_000

const STATES: readonly string[] = ['off', 'idle', 'due', 'scheduled', 'running']

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

function timingOf(value: unknown): JobTiming | null {
  if (!isRecord(value) || typeof value.state !== 'string' || !STATES.includes(value.state) || typeof value.next !== 'string') {
    return null
  }
  return {
    state: value.state as JobTiming['state'],
    next: value.next,
    ...(typeof value.at === 'string' ? { at: value.at } : {}),
    ...(typeof value.failed === 'string' && value.failed !== '' ? { failed: value.failed } : {}),
  }
}

export function parseSchedule(stdout: string): Schedule | null {
  let value: unknown
  try {
    value = JSON.parse(stdout)
  } catch {
    return null
  }
  const schedule = isRecord(value) ? value.schedule : null
  if (!isRecord(schedule) || !Number.isSafeInteger(schedule.pending)) {
    return null
  }
  const maintenance = timingOf(schedule.maintenance)
  const polish = timingOf(schedule.polish)
  return maintenance && polish ? { pending: schedule.pending as number, maintenance, polish } : null
}

const RUNNING: JobTiming = { state: 'running', next: 'running' }

const isRunning = (schedule: Schedule) => schedule.maintenance.state === 'running' || schedule.polish.state === 'running'

export function withStarted(schedule: Schedule, started: RunNow | null): Schedule {
  if (!started || isRunning(schedule)) {
    return schedule
  }
  return { ...schedule, [started.job]: { ...schedule[started.job], ...RUNNING } }
}

export function settled(started: RunNow | null, schedule: Schedule, now: number): RunNow | null {
  if (!started) {
    return null
  }
  if (isRunning(schedule)) {
    return started.isSeen ? started : { ...started, isSeen: true }
  }
  return started.isSeen || now - started.at > START_GRACE_MS ? null : started
}

/** Failures the machine caused, which the jobs retry once the network or machine is back. */
const RETRIED_FAILURES = ['offline', 'suspended']

function part(label: string, timing: JobTiming): string {
  if (timing.state === 'off' || timing.state === 'idle') {
    return ''
  }
  if (!timing.failed || timing.state === 'running') {
    return `${label} ${timing.next}`
  }
  return `${label} ${RETRIED_FAILURES.includes(timing.failed) ? 'retrying' : 'failed'}`
}

export function tailOf(schedule: Schedule | null): string {
  if (!schedule) {
    return ''
  }
  return [part('maint', schedule.maintenance), part('polish', schedule.polish)].filter(Boolean).join(' · ')
}

export type Band = {
  text: string
  running: Job | null
}

export function bandOf(schedule: Schedule | null): Band | null {
  if (!schedule || schedule.maintenance.state === 'off') {
    return null
  }
  const { pending, maintenance, polish } = schedule
  const running: Job | null = maintenance.state === 'running' ? 'maintenance' : polish.state === 'running' ? 'polish' : null
  const isActionable = pending > 0 || maintenance.failed !== undefined || polish.state === 'due' || polish.failed !== undefined
  if (!running && !isActionable) {
    return null
  }
  const waiting = pending > 0 ? `${pending} observation${pending === 1 ? '' : 's'} pending` : ''
  return { text: [waiting, tailOf(schedule)].filter(Boolean).join(' · '), running }
}

const LABELS: Record<Job, string> = { maintenance: 'Maintenance', polish: 'Polish' }

export function startReplyOf(job: Job, stdout: string): { isStarted: boolean; message: string } {
  let reply: unknown
  try {
    reply = JSON.parse(stdout)
  } catch {
    reply = null
  }
  const status = isRecord(reply) ? reply.status : undefined
  switch (status) {
    case 'started':
      return { isStarted: true, message: `${LABELS[job]} started in the background.` }
    case 'disabled':
      return { isStarted: false, message: 'Set preferences_maintenance.host in ~/.hunkyard.config.json to run it.' }
    case 'already_running':
      return { isStarted: false, message: 'A maintenance or polish run is already going.' }
  }
  return { isStarted: false, message: `${LABELS[job]} could not start.` }
}

export const finishedOf = (job: Job) => `${LABELS[job]} finished.`
