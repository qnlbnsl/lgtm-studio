// The agents and the steps of a workflow: which profile each agent has, where it works, and what it may do.
import { useEffect, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Empty } from '../../ui';
import { areas } from '../../model-policy';
import { Switch } from '../service';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { agentIcon, folderName, workName, type Edit } from './shared';

let known: wf.AgentAction[] = [];
/** The Studio tools and permissions, read once. */
export function useActions(): wf.AgentAction[] {
  const [actions, setActions] = useState(known);
  useEffect(() => { if (!known.length) wf.listAgentActions().then((list) => { known = list; setActions(list); }, () => {}); }, []);
  return actions;
}

export function AgentSelect({ draft, label, value, onChange, empty }: { draft: wf.Workflow; label: string; value: string; onChange: (id: string) => void; empty?: string }) {
  return <select class="input" aria-label={label} value={value} onChange={(e) => onChange(e.currentTarget.value)}>
    {empty !== undefined && <option value="">{empty}</option>}
    {value && !draft.agents.some((a) => a.id === value) && <option value={value}>{value}</option>}
    {draft.agents.map((a) => <option value={a.id} key={a.id}>{a.id}</option>)}
  </select>;
}

/** The actions that a step or a phase cannot do without. */
export function Requirements({ requires, readOnly, change }: { requires: wf.WorkflowRequirement[]; readOnly: boolean; change: (next: wf.WorkflowRequirement[]) => void }) {
  const actions = useActions();
  const names = [...new Set(actions.flatMap((a) => [a.tool, a.permission]).filter(Boolean))].sort();
  const update = (i: number, field: 'action' | 'target', value: string) => change(requires.map((r, n) => n === i ? Object.assign(wf.newRequirement(r.action), { target: r.target, [field]: value }) : r));
  if (readOnly) return requires.length ? <ul class="wfb-checks">{requires.map((r, i) => <li key={i}><code>{r.action}</code>{r.target && <> · <code>{r.target}</code></>}</li>)}</ul> : <p class="muted">{t('workflows.details.none')}</p>;
  return <div class="wfb-requires">{requires.map((r, i) => <div class="row" key={i}>
    <select class="input" aria-label={t('workflows.requires.action')} value={r.action} onChange={(e) => update(i, 'action', e.currentTarget.value)}>{[...new Set([r.action, ...names])].map((n) => <option key={n} value={n}>{n || t('workflows.requires.choose')}</option>)}</select>
    <input class="input" aria-label={t('workflows.requires.target')} placeholder={t('workflows.requires.target')} value={r.target} onInput={(e) => update(i, 'target', e.currentTarget.value)} />
    <button type="button" class="btn icon" aria-label={t('workflows.requires.remove', { action: r.action })} title={t('workflows.requires.remove', { action: r.action })} onClick={() => change(requires.filter((_, n) => n !== i))}><Icon name="x" size={14} /></button>
  </div>)}<button type="button" class="btn" onClick={() => change([...requires, wf.newRequirement('')])}><Icon name="plus" size={14} />{t('workflows.requires.add')}</button></div>;
}

function Checks({ none, label, options, chosen, readOnly, change }: { none?: string; label: string; options: [id: string, name: string][]; chosen: string[]; readOnly: boolean; change: (next: string[]) => void }) {
  if (readOnly) return <fieldset class="wfb-checks"><legend>{label}</legend><span>{chosen.map((id) => options.find((o) => o[0] === id)?.[1] ?? id).join(', ') || (none ?? t('workflows.agents.nobody'))}</span></fieldset>;
  return <fieldset class="wfb-checks"><legend>{label}</legend>{options.map(([id, name]) => <label key={id}><input type="checkbox" checked={chosen.includes(id)}
    onChange={(e) => change(e.currentTarget.checked ? [...chosen, id] : chosen.filter((x) => x !== id))} />{name}</label>)}{!options.length && <span class="muted">{none ?? t('workflows.agents.nobody')}</span>}</fieldset>;
}

const none = (id: string) => (list: string[]) => list.filter((x) => x !== id);
/** Takes a place out of a workflow with every reference to it. */
function dropAgent(d: wf.Workflow, id: string) {
  const without = none(id);
  d.agents = d.agents.filter((a) => a.id !== id);
  for (const a of d.agents) { a.starts = without(a.starts); a.delegatesTo = without(a.delegatesTo); a.resultsFrom = without(a.resultsFrom); }
}
/** Gives a place another identifier in every reference to it. */
function renameAgent(d: wf.Workflow, from: string, to: string) {
  const of = (list: string[]) => list.map((x) => x === from ? to : x);
  for (const a of d.agents) { if (a.id === from) a.id = to; a.starts = of(a.starts); a.delegatesTo = of(a.delegatesTo); a.resultsFrom = of(a.resultsFrom); }
  for (const p of d.phases) { if (p.agent === from) p.agent = to; for (const b of p.blocks) if (b.agent === from) b.agent = to; }
  for (const s of d.steps) if (s.agent === from) s.agent = to;
}

/** The typed identifier stays in the field while the draft is checked, and becomes the agent's on leaving it. */
function AgentIdentifier({ value, rename }: { value: string; rename: (next: string) => boolean }) {
  const [text, setText] = useState(value);
  useEffect(() => setText(value), [value]);
  return <input class="input" aria-label={t('workflows.agents.id')} value={text} onInput={(e) => setText(e.currentTarget.value)}
    onBlur={() => { const next = wf.idFrom(text); if (next === value || !rename(next)) setText(value); }} />;
}

export function WorkflowAgents({ draft, profiles, edit, readOnly }: { draft: wf.Workflow; profiles: wf.DefinitionEntry[]; edit: Edit; readOnly: boolean }) {
  // One profile per identifier: the repository's comes before the global one and the shipped one.
  const byId = new Map([...profiles].sort((a, b) => a.ref!.scope - b.ref!.scope).map((e) => [e.ref!.id, e]));
  const approvable: [string, string][] = [...draft.phases.map((p): [string, string] => [p.id, p.name]), ...draft.steps.filter((x) => x.decision).map((x): [string, string] => [x.id, x.name])];
  const set = (id: string, change: (a: wf.WorkflowAgent) => void) => edit((d) => change(d.agents.find((a) => a.id === id)!));
  return <div class="wfb-pane wfb-agents">
    <div class="wfb-section-head"><h2>{t('workflows.editor.agents')}</h2><label class="row wfb-limit"><span>{t('workflows.agents.run_limit')}</span>{readOnly ? <span>{draft.agentLimit || t('workflows.agents.default_limit')}</span> : <input class="input num" type="number" min={0} max={1000} placeholder={t('workflows.agents.default_limit')} value={draft.agentLimit || ''} onInput={(e) => { const n = Number(e.currentTarget.value) || 0; edit((d) => { d.agentLimit = n; }); }} />}</label></div>
    {draft.agents.map((a, index) => { const others = draft.agents.filter((x) => x.id !== draft.agents[0]!.id).map((x): [string, string] => [x.id, x.id]); const all = draft.agents.filter((x) => x.id !== a.id).map((x): [string, string] => [x.id, x.id]);
      const field = (label: string, value: string, control: preact.JSX.Element) => <label class="field"><span>{label}</span>{readOnly ? <span>{value}</span> : control}</label>;
      return <section class="wfb-agent" key={index} aria-label={a.id}>
        <header><Icon name={agentIcon(draft, a.id)} size={16} />{readOnly ? <h3>{a.id}</h3> : <AgentIdentifier value={a.id} rename={(next) => { if (!next || draft.agents.some((x) => x.id === next)) return false; edit((d) => renameAgent(d, a.id, next)); return true; }} />}
          {index === 0 && <span class="badge">{t('workflows.agents.first')}</span>}<span class="grow" />
          {!readOnly && draft.agents.length > 1 && <button type="button" class="btn icon" aria-label={t('workflows.agents.remove', { name: a.id })} title={t('workflows.agents.remove', { name: a.id })} onClick={() => edit((d) => dropAgent(d, a.id))}><Icon name="trash-2" size={14} /></button>}</header>
        <div class="wfb-agent-fields">
          {field(t('workflows.agents.profile'), byId.get(a.profile)?.name ?? a.profile, <select class="input" value={a.profile} onChange={(e) => { const v = e.currentTarget.value; set(a.id, (x) => { x.profile = v; }); }}>{!byId.has(a.profile) && <option value={a.profile}>{a.profile}</option>}{[...byId.values()].map((e) => <option key={e.ref!.id} value={e.ref!.id}>{e.name}</option>)}</select>)}
          {field(t('workflows.agents.folder'), folderName(a.folder), <select class="input" value={a.folder} onChange={(e) => { const v = Number(e.currentTarget.value); set(a.id, (x) => { x.folder = v; }); }}>{[wf.AgentFolder.OWN, wf.AgentFolder.LEAD, wf.AgentFolder.LEAD_READ_ONLY, wf.AgentFolder.NONE].map((v) => <option key={v} value={v}>{folderName(v)}</option>)}</select>)}
          {field(t('workflows.agents.work'), workName(a.work), <select class="input" value={a.work} onChange={(e) => { const v = Number(e.currentTarget.value); set(a.id, (x) => { x.work = v; }); }}>{[wf.AgentWork.BUILD, wf.AgentWork.TESTS, wf.AgentWork.REVIEW].map((v) => <option key={v} value={v}>{workName(v)}</option>)}</select>)}
          {field(t('workflows.agents.area'), areas[a.workArea] ?? '', <select class="input" value={a.workArea} onChange={(e) => { const v = Number(e.currentTarget.value); set(a.id, (x) => { x.workArea = v; }); }}>{Object.entries(areas).filter(([v, name]) => Number(v) !== 0 && name).map(([v, name]) => <option key={v} value={v}>{name}</option>)}</select>)}
          {field(t('workflows.agents.limit'), a.limit ? String(a.limit) : t('workflows.agents.default_limit'), <input class="input num" type="number" min={0} max={1000} placeholder={t('workflows.agents.default_limit')} value={a.limit || ''} onInput={(e) => { const n = Number(e.currentTarget.value) || 0; set(a.id, (x) => { x.limit = n; }); }} />)}
        </div>
        <div class="wfb-agent-rights">
          <Checks label={t('workflows.agents.starts')} options={others} chosen={a.starts} readOnly={readOnly} change={(next) => set(a.id, (x) => { x.starts = next; })} />
          <Checks label={t('workflows.agents.delegates')} options={all} chosen={a.delegatesTo} readOnly={readOnly} change={(next) => set(a.id, (x) => { x.delegatesTo = next; })} />
          <Checks label={t('workflows.agents.results')} options={all} chosen={a.resultsFrom} readOnly={readOnly} change={(next) => set(a.id, (x) => { x.resultsFrom = next; })} />
          <Checks none={t('workflows.agents.nothing')} label={t('workflows.agents.approves')} options={approvable} chosen={a.approves} readOnly={readOnly} change={(next) => set(a.id, (x) => { x.approves = next; })} />
        </div>
      </section>; })}
    {!readOnly && <button type="button" class="btn" disabled={draft.agents.length >= 32 || !byId.size} onClick={() => edit((d) => { d.agents.push(wf.newAgent(d, byId.has('builder') ? 'builder' : [...byId.keys()][0]!)); })}><Icon name="plus" size={14} />{t('workflows.agents.add')}</button>}
  </div>;
}

export function WorkflowSteps({ draft, edit, readOnly }: { draft: wf.Workflow; edit: Edit; readOnly: boolean }) {
  const set = (id: string, change: (x: wf.WorkflowStep) => void) => edit((d) => change(d.steps.find((x) => x.id === id)!));
  return <div class="wfb-pane wfb-steps-pane">
    <div class="wfb-section-head"><h2>{t('workflows.editor.steps')}</h2></div>
    {!draft.steps.length && <Empty title={t('workflows.steps.none')} />}
    {draft.steps.map((step, index) => <section class="wfb-agent" key={step.id} aria-label={step.name}>
      <header><span class="badge num">{index + 1}</span>{readOnly ? <h3>{step.name}</h3> : <input class="input" aria-label={t('workflows.steps.name')} value={step.name} onInput={(e) => { const v = e.currentTarget.value; set(step.id, (x) => { x.name = v; }); }} />}<span class="grow" />
        {!readOnly && <button type="button" class="btn icon" aria-label={t('workflows.steps.remove', { name: step.name })} title={t('workflows.steps.remove', { name: step.name })} onClick={() => edit((d) => { d.steps = d.steps.filter((x) => x.id !== step.id); for (const x of d.steps) x.after = none(step.id)(x.after); for (const a of d.agents) a.approves = none(step.id)(a.approves); })}><Icon name="trash-2" size={14} /></button>}</header>
      <div class="wfb-agent-fields">
        <label class="field"><span>{t('workflows.steps.agent')}</span>{readOnly ? <span>{step.agent || t('workflows.moves.owner')}</span> : <AgentSelect draft={draft} label={t('workflows.steps.agent')} value={step.agent} {...(step.decision ? { empty: t('workflows.moves.owner') } : {})} onChange={(id) => set(step.id, (x) => { x.agent = id; })} />}</label>
        <label class="field"><span>{t('workflows.steps.attempts')}</span>{readOnly ? <span>{step.maxAttempts || 3}</span> : <input class="input num" type="number" min={1} max={20} value={step.maxAttempts || 3} onInput={(e) => { const n = Number(e.currentTarget.value) || 0; set(step.id, (x) => { x.maxAttempts = n; }); }} />}</label>
        <div class="field"><span>{t('workflows.steps.decision')}</span>{readOnly ? <span>{step.decision ? t('workflows.common.yes') : t('workflows.common.no')}</span> : <Switch label={t('workflows.steps.decision')} on={step.decision} onChange={(on) => set(step.id, (x) => { x.decision = on; if (!on && !x.agent) x.agent = draft.agents[0]?.id ?? ''; })} />}</div>
      </div>
      <label class="field"><span>{t('workflows.agents.instructions')}</span>{readOnly ? <p class="wfb-step-text">{step.instructions}</p> : <textarea class="input" rows={4} value={step.instructions} onInput={(e) => { const v = e.currentTarget.value; set(step.id, (x) => { x.instructions = v; }); }} />}</label>
      <div class="wfb-agent-rights">
        <Checks label={t('workflows.steps.after')} options={draft.steps.filter((x) => x.id !== step.id).map((x): [string, string] => [x.id, x.name])} chosen={step.after} readOnly={readOnly} change={(next) => set(step.id, (x) => { x.after = next; })} />
        <div class="field"><span>{t('workflows.requires.title')}</span><Requirements requires={step.requires} readOnly={readOnly} change={(next) => set(step.id, (x) => { x.requires = next; })} /></div>
      </div>
    </section>)}
    {!readOnly && <button type="button" class="btn" disabled={draft.steps.length >= 32} onClick={() => edit((d) => { d.steps.push(wf.newStep(d, t('workflows.steps.new'))); })}><Icon name="plus" size={14} />{t('workflows.steps.add')}</button>}
  </div>;
}
