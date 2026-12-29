import type { On } from 'claude-code'

import { hasWebhook, isOn } from './switches'

const INSTRUCTIONS = `# Messages to the user's chat

The user can be away from this session, and has set up a chat that reaches them. Send one message there when your work stops until they act (a question, an approval, a login), or when a long task has finished or failed. Send it right before you ask or end your turn, once for each matter. Do not send progress updates, or anything after a quick exchange: they are reading along then.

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

export function addNotifyInstructions(on: On) {
  on('prompt.compose', async ($, e, next) => {
    const composed = await next(e)
    if (!isOn('notify') || !hasWebhook() || !e.tools.includes('Bash')) return composed
    return { sections: [...composed.sections, { id: 'hunkyard-notify', text: INSTRUCTIONS, scope: 'session' }] }
  })
}
