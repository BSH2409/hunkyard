const CONTROL_SEQUENCES = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g
const TWO_COLUMNS =
  /\p{Emoji_Presentation}|\ufe0f|[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe6f\uff00-\uff60\uffe0-\uffe6\u{20000}-\u{3fffd}]/u
const graphemes = new Intl.Segmenter()

/** What internal/statusline leaves before the right edge at the least. */
const NARROWEST_GAP = 2

export function columnsOf(text: string): number {
  let columns = 0
  for (const { segment } of graphemes.segment(text.replace(CONTROL_SEQUENCES, ''))) columns += TWO_COLUMNS.test(segment) ? 2 : 1
  return columns
}

/** line with added at its end. What would not fit takes its room from the gap before the right edge. */
export function joined(line: string, added: string, columns: number): string {
  const missing = columnsOf(line) + columnsOf(added) - columns
  if (missing <= 0) return line + added
  const gap = (line.match(/ {3,}/g) ?? []).reduce((widest, other) => (other.length > widest.length ? other : widest), '')
  return gap.length - missing < NARROWEST_GAP ? line + added : line.replace(gap, gap.slice(missing)) + added
}
