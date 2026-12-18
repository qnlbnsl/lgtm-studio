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

// Compare wording, not inferred changes to scope. For instance, a single
// summary can replace a long list of checks that the owner still requires.
function Lines({ kind, lines }: { kind: 'add' | 'del' | 'same'; lines: string[] }) {
  if (!lines.length) return null;
  const label = kind === 'add' ? t('board.end_result.added') : kind === 'del' ? t('board.end_result.deleted') : t('board.end_result.same');
  const sign = kind === 'add' ? '+' : kind === 'del' ? '−' : '=';
  const small = kind !== 'same' && lines.length <= 2 && lines.join('').length <= 220;
  const contents = <ul>{lines.map((line, i) => <li key={i}>{line || ' '}</li>)}</ul>;
  const heading = <><b aria-hidden="true">{sign}</b>{label} <span class="num">{lines.length}</span></>;
  return <div class={'mc-lines ' + kind}>
    {small ? <><div class="mc-change-label">{heading}</div>{contents}</> :
      <details>
        <summary>{heading}
          {kind !== 'same' && <span class="mc-peek">{lines.find(line => !!line.trim())}</span>}
        </summary>
        {contents}
      </details>}
  </div>;
}

export function WordingDiff({ amendment }: { amendment: Amendment }) {
  const { before, after, base, target } = amendment;
  const rows = useMemo(() => before === undefined ? [] : lineDiff(before.replace(/\r\n?/g, '\n'), after.replace(/\r\n?/g, '\n')), [before, after]);
  if (before === undefined || base === undefined) return <p class="muted">{t('board.end_result.missing_original', { number: target })}</p>;
  const ofKind = (kind: 'add' | 'del' | 'same') => rows.filter(r => r.kind === kind).map(r => r.text);
  return <div class="mc-comparison">
    <span class="mc-label">{t('board.end_result.compared', { number: base })}</span>
    <Lines kind="del" lines={ofKind('del')} />
    <Lines kind="add" lines={ofKind('add')} />
    <Lines kind="same" lines={ofKind('same')} />
  </div>;
}
