import { useMemo } from 'preact/hooks';
import { lineDiff } from '../server/agent-files';
import type { WireStatement } from '../server/work-records';
import { t } from '../texts';
import { Rich } from '../ui';

export function RequirementText({ text }: { text: string }) {
  return <div class="mc-prose"><Rich mode="inert" text={text} /></div>;
}

// Only the generated kickoff prompt is an instruction to the lead. Keep a
// custom goal visible even when the project also has import deliverables.
export function GoalText({ text, deliverables }: { text: string; deliverables?: string[] | undefined }) {
  const kickoff = deliverables?.length && text.startsWith('The owner approved the import project. Continue the import conversation here as the import lead.');
  return <div class="mc-goal">
    {kickoff ? <>
      <ul class="mc-scope">{deliverables.map((item, index) => <li key={index}>{item}</li>)}</ul>
      <details class="mc-disclosure">
        <summary>{t('board.end_result.instructions')}</summary>
        <RequirementText text={text} />
      </details>
    </> : <RequirementText text={text} />}
  </div>;
}

// Mirror the server's explicit amendment syntax and numbered application
// order. A dropped or pending proposal never becomes another proposal's base.
const replaces = /^Amend statement ([1-9]\d*):\s*(?=\S)/i;
export function amendmentOf(x: WireStatement, statements: WireStatement[]) {
  const match = x.proposed && replaces.exec(x.text.trim());
  if (!match) return;
  const target = Number(match[1]);
  const after = x.text.trim().slice(match[0].length);
  let base: WireStatement | undefined;
  for (const item of statements) {
    if (item.pending || item.removed || item.exclusion || item.droppedByOwner || item.number === x.number) continue;
    if (item.number === target && item.number < x.number) base = item;
    else if (base && item.proposed && (x.pending || item.number < x.number) &&
      Number(replaces.exec(item.text.trim())?.[1]) === target) base = item;
  }
  return { target, after, base: base?.number,
    before: base && (base.number === target ? base.text : base.text.trim().replace(replaces, '')) };
}

type Amendment = NonNullable<ReturnType<typeof amendmentOf>>;

// Older import proposals start with the original goal and bury the actual changes in a
// checklist. Summarize only positive requirements present in the changed lines. Unrecognized
// changes still appear verbatim in the comparison.
function previewChecks(changed: string[]): string | undefined {
  const checks: string[] = [];
  for (const line of changed) {
    if (/^Every recorded state finishes loading in a Studio saved preview\b/i.test(line)) checks.push('open every saved state in Studio');
    else if (/^The click audit follows every tab\b/i.test(line)) checks.push('check every tab and its controls');
    else if (/^Every demo control.*fixed.*listed.*click path.*result/i.test(line)) checks.push('show proof for each repaired control');
    else if (/^The localhost page check.*final committed pages/i.test(line)) checks.push('rerun the local page check on the final commit');
  }
  if (checks.length < 2) return;
  const text = checks.slice(0, -1).join(', ') + (checks.length > 2 ? ',' : '') + ' and ' + checks.at(-1) + '.';
  return text[0]!.toUpperCase() + text.slice(1);
}

const sentences = (text: string) => text.split(/\r?\n|(?<=[.!?])\s+/).map(line => line.trim().replace(/^[-*]\s+/, '')).filter(Boolean);
const retryWords = /^(?:this allows|allow|authorize) (?:one more|another) (?:fix[- ]and[- ]review|repair and review) round\b/i;

export function proposalSummary(x: WireStatement, amendment: Amendment | undefined) {
  const body = amendment?.after ?? x.text.trim();
  const original = new Set(sentences(amendment?.before ?? ''));
  const changed = sentences(body).filter(line => !original.has(line));
  const retry = !!amendment && changed.some(line => retryWords.test(line));
  const headline = /^Change:\s*([^\n]+)/i.exec(body)?.[1];
  const first = changed.find(line => !retryWords.test(line) && !/^All checks of statement \d+ still apply/i.test(line));
  const detail = headline || (amendment && previewChecks(changed)) || first || (retry ? 'Retry the agreed checks.' : body);
  const brief = detail.length <= 210 ? detail : detail.slice(0, 210).replace(/\s+\S*$/, '') + '…';
  // Keep a permission to substitute a state visible even in a short summary.
  const condition = changed.find(line => !brief.includes(line) && /\b(?:may|can|is|be) (?:redefined|replaced|omitted|skipped|dropped)\b/i.test(line));
  return { brief, condition, retry };
}

// Keep the source order like a unified diff. For a replaced line, emphasize the changed
// words within it, retaining the complete original and proposed lines on separate rows.
function ChangedLine({ line, other }: { line: string; other: string | undefined }) {
  if (other === undefined) return <>{line}</>;
  const words = line.split(/(\s+)/);
  const prior = other.split(/(\s+)/);
  let start = 0, end = 0;
  const limit = Math.min(words.length, prior.length);
  while (start < limit && words[start] === prior[start]) start++;
  while (end < limit - start && words.at(-1 - end) === prior.at(-1 - end)) end++;
  if (!(start || end)) return <>{line}</>;
  return <>{words.slice(0, start).join('')}<mark>{words.slice(start, words.length - end).join('')}</mark>{words.slice(words.length - end).join('')}</>;
}

export function WordingDiff({ amendment }: { amendment: Amendment }) {
  const { before, after, base, target } = amendment;
  const rows = useMemo(() => before === undefined ? [] : lineDiff(before.replace(/\r\n?/g, '\n'), after.replace(/\r\n?/g, '\n')), [before, after]);
  if (before === undefined || base === undefined) return <p class="muted">{t('board.end_result.missing_original', { number: target })}</p>;
  const added = rows.filter(row => row.kind === 'add').length;
  const removed = rows.filter(row => row.kind === 'del').length;
  return <details class="mc-comparison">
    <summary>{t('board.end_result.compared', { number: base })} <span class="num">+{added} −{removed}</span></summary>
    <ol>{rows.map(({ kind, text }, i) => {
      const neighbor = kind === 'del' && rows[i + 1]?.kind === 'add' ? rows[i + 1]
        : kind === 'add' && rows[i - 1]?.kind === 'del' ? rows[i - 1] : undefined;
      return <li key={i} class={kind}>
        <b>{kind === 'add' ? '+' : kind === 'del' ? '−' : ' '}</b>
        <span><ChangedLine line={text} other={neighbor?.text} /></span>
      </li>;
    })}</ol>
  </details>;
}
