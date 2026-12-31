import type { EngineInterface, On } from 'claude-code'

import { hasWebhook, isOn, optionNumber } from './switches'

const instructions = (quietMinutes: number) => `# Messages to the user's chat

The user has set up a chat that reaches them when they are away from this session. Only write when they seem to be away and have not noticed that you need them: your work has stopped until they act (a question, an approval, a login), or a long task has finished or failed, and ${quietMinutes === 1 ? 'a minute has' : `${quietMinutes} minutes have`} passed since their last message. Do not write every time you stop. After a quick exchange, or while they keep answering, they are reading along, so just say it here. Send no progress updates, and one message for each matter, right before you ask or end your turn.

Hunkyard does not send while they were active here in the last ${quietMinutes === 1 ? 'minute' : `${quietMinutes} minutes`}, and says so. That is not an error: do not try again.

\`\`\`sh
hunkyard notify --kind waiting <<'EOF'
Which database should the export use?

## What I need
Pick one, and I continue with the export. I suggest Postgres.

## Options
- **Postgres:** already running, one more table
- **Redis:** faster, lost on a restart
EOF
\`\`\`

\`--kind\` is \`waiting\`, \`done\` or \`failed\`. The first line is the title: what you need, or what happened. The rest is Markdown under one or two short \`## \` headings, the one that matters most first:

- \`waiting\`: What I need, Options or Why
- \`done\`: Result, Check this
- \`failed\`: Why, What I need

They read it on a phone: write one sentence or up to three one-line bullets under each, which make sense without this session. Do not repeat the title, and leave out a heading with nothing to say. Hunkyard adds the project and the branch, and keeps this session's messages in one thread. They answer here, not in the chat. The message leaves this computer, so leave out credentials, personal data and code. The command returns at once and sends in the background, so run it as an ordinary command. If it says that it cannot send, or that an earlier message did not arrive, say so here and carry on.`

const NOTED_EVERY_MS = 10_000
let activeAt = -Infinity

/** hunkyard notify, which Claude runs, reads the variable. */
async function noteActivity($: EngineInterface) {
  const now = await $.clock.now()
  if (now - activeAt < NOTED_EVERY_MS) return
  activeAt = now
  await $.env.set('HUNKYARD_USER_ACTIVE_AT', String(now))
}

export function addPresence(on: On) {
  on('prompt.edit', async ($, e, next) => {
    await noteActivity($)
    return next(e)
  })
  on('prompt.submit', async ($, e, next) => {
    if (e.origin?.kind === 'composer' || e.origin?.kind === 'bridge') await noteActivity($)
    return next(e)
  })
}

export function addNotifyInstructions(on: On) {
  on('prompt.compose', async ($, e, next) => {
    const composed = await next(e)
    if (!isOn('notify') || !hasWebhook() || !e.tools.includes('Bash')) return composed
    return { sections: [...composed.sections, { id: 'hunkyard-notify', text: instructions(optionNumber('notify.quiet-minutes')), scope: 'session' }] }
  })
}
