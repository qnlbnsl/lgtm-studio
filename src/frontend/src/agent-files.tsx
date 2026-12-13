// The agent files of the server on the website (stage 2, part 10, item s2-guard-web-files).
//
// One page shows one level: Settings → Agent files the global level, a repository's Settings its level, and Project
// Settings → Agent files a project's level. Each page holds the guardrail text, the document of each harness beside
// LGTM Studio's own keys of that harness, the skills with their files, the history of the level and the restart of the
// changed agents. The global page adds the secrets of tool servers by name and the text of each role. A repository's
// page and a project's page add the owner's approvals of the repository's own instruction file.
// The Setup of an agent's start opens from the agent actions of its thread.
import type { ComponentChildren } from 'preact';
import { useEffect, useId, useMemo, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentRole } from '@lgtm/api/agents';
import { Icon, ago, cx, go, useNow } from './lib';
import { HARNESSES, byId } from './data';
import * as act from './actions';
import { Dialog, Empty, registerDialog } from './ui';
import { captureSession, reason, type SessionScope } from './server/sync';
import { lastApproved, waitingRepositoryFiles } from './repository-file-approvals';
import {
  DOCUMENT_BYTES, DOCUMENT_HARNESSES, LevelMode, REPOSITORY_FILE_BYTES, ROLE_TEXT_BYTES, RepositoryFileDecision, SECRET_VALUE_BYTES,
  SKILLS, SKILL_BYTES, SKILL_FILES, SKILL_FILE_BYTES, SKILL_TEXT_BYTES, TEXT_BYTES,
  agentFilesOffered, agentSetup, approveRepositoryFile, byteLength, documentProblem, hex, levelAt, levelHistory, levelParts,
  lineDiff, notStarted, refuseRepositoryFile, refusedPath, removeSkill, removeToolSecret, restartChangedAgents, restoreRevision, saveDocument,
  saveRoleText, saveSkill, saveText, secretNameShaped, setToolSecret, skillBytes, skillNameShaped, skillPathShaped, staleSave, useLevel,
  useRepositoryFiles, useRoleTexts, useToolSecrets, utf8,
  type GetAgentSetupResponse, type Level, type LevelKey, type LevelRevision, type RepositoryFileApproval, type RoleText, type SkillFile,
} from './server/agent-files';
import type { DialogState, State } from './types';
import { t } from './texts';
import { inspectSkills, readSkillFiles, type SkillPackage } from './skill-import';
import { SkillsChat } from './skills-chat';
import './css/skill-import.css';

export { agentFilesOffered };

const DOCUMENT_TITLE: Record<string, () => string> = {
  claude: () => t('agent_files.document.claude'),
  codex: () => t('agent_files.document.codex'),
  antigravity: () => t('agent_files.document.antigravity'),
  cursor: () => t('agent_files.document.cursor'),
};
const documentTitle = (harness: string): string => DOCUMENT_TITLE[harness]?.() ?? HARNESSES[harness]?.name ?? harness;

const ROLE_NAME: Partial<Record<AgentRole, () => string>> = {
  [AgentRole.PROJECT_LEAD]: () => t('agent_files.role.project_lead'),
  [AgentRole.BUILDER]: () => t('agent_files.role.builder'),
  [AgentRole.TEST_WRITER]: () => t('agent_files.role.test_writer'),
  [AgentRole.REVIEWER]: () => t('agent_files.role.reviewer'),
  [AgentRole.TEAM_LEAD]: () => t('agent_files.role.team_lead'),
  [AgentRole.REPOSITORY_AGENT]: () => t('agent_files.role.repository_agent'),
};
const roleName = (role: AgentRole): string => ROLE_NAME[role]?.() ?? String(role);

/** The words of a mode: the level above is the global level for a repository and the repository for a project. */
function modeWords(key: LevelKey): { add: string; replace: string } {
  return key.projectId
    ? { add: t('agent_files.mode.add_to_repository'), replace: t('agent_files.mode.replace_repository') }
    : { add: t('agent_files.mode.add_to_global'), replace: t('agent_files.mode.replace_global') };
}
const isGlobal = (key: LevelKey) => !key.projectId && !key.repositoryId;
const domId = (text: string) => 'af-' + text.replace(/[^A-Za-z0-9_-]/g, '-');

function Part({ title, id, action, children }: { title: string; id?: string; action?: ComponentChildren; children?: ComponentChildren }) {
  return <section class="svc-section af-part" aria-labelledby={id ? id + '-h' : undefined} id={id}>
    <div class="section-head">
      <h2 id={id ? id + '-h' : undefined}>{title}</h2>
      <span class="grow" />
      {action}
    </div>
    {children}
  </section>;
}

/** The outcome of the last save of a part: "Saved", or why it was not saved. */
type Outcome = { tone: 'ok' | 'error'; text: string } | null;
function OutcomeLine({ outcome }: { outcome: Outcome }) {
  if (!outcome) return null;
  return <span class={outcome.tone === 'ok' ? 'success-text' : 'error-text'} role={outcome.tone === 'ok' ? 'status' : 'alert'}>{outcome.text}</span>;
}
/** Why the server refused a change, in the page's words. */
function refusal(e: unknown): string {
  if (staleSave(e)) return t('agent_files.not_saved_changed');
  const path = refusedPath(e);
  if (path) return t('agent_files.reserved', { path });
  return t('agent_files.not_saved', { reason: reason(e) });
}

/**
 * The draft of one part of a level. An edit starts a draft on the revision the page shows, and Save names that
 * revision. A save that the server refuses as stale moves the draft onto the newest revision, so a second Save is the
 * owner's deliberate choice.
 */
function useDraft<T>(saved: T, revision: bigint | undefined) {
  const [draft, setDraft] = useState<{ value: T; base: bigint } | null>(null);
  return {
    value: draft ? draft.value : saved,
    dirty: !!draft,
    base: draft?.base ?? revision ?? 0n,
    edit: (value: T) => setDraft((d) => ({ value, base: d?.base ?? revision ?? 0n })),
    rebase: () => setDraft((d) => d && { ...d, base: revision ?? 0n }),
    clear: () => setDraft(null),
  };
}

function useSave() {
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>(null);
  const run = async (scope: SessionScope | null, change: (scope: SessionScope) => Promise<unknown>, onStale?: () => void): Promise<boolean> => {
    if (!scope || busy) return false;
    setBusy(true); setOutcome(null);
    try {
      await change(scope);
      if (!scope.isCurrent()) return false;
      setOutcome({ tone: 'ok', text: t('agent_files.saved') });
      return true;
    } catch (e) {
      if (!scope.isCurrent()) return false;
      if (staleSave(e)) onStale?.();
      setOutcome({ tone: 'error', text: refusal(e) });
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { busy, outcome, run, setOutcome };
}

function ModeSelect({ levelKey, value, onChange, label, disabled }: { levelKey: LevelKey; value: LevelMode; onChange: (m: LevelMode) => void; label: string; disabled?: boolean }) {
  const words = modeWords(levelKey);
  return <select class="select" aria-label={label} value={String(value === LevelMode.REPLACE ? LevelMode.REPLACE : LevelMode.ADD)} disabled={disabled}
    onChange={(e) => onChange(Number(e.currentTarget.value) as LevelMode)}>
    <option value={String(LevelMode.ADD)}>{words.add}</option>
    <option value={String(LevelMode.REPLACE)}>{words.replace}</option>
  </select>;
}

// ---- the guardrail text ----------------------------------------------------------------------------
function TextPart({ scope, levelKey, level }: { scope: SessionScope | null; levelKey: LevelKey; level: Level }) {
  const global = isGlobal(levelKey);
  const saved = { text: level.text, mode: global ? LevelMode.UNSPECIFIED : level.textMode || LevelMode.ADD };
  const draft = useDraft(saved, level.revision);
  const save = useSave();
  const long = byteLength(draft.value.text) > TEXT_BYTES;
  const submit = async () => {
    const { text, mode } = draft.value;
    if (await save.run(scope, (sc) => saveText(sc, levelKey, draft.base, text, mode), draft.rebase)) draft.clear();
  };
  return <Part title={t('agent_files.guardrail_text')} id="af-text">
    <textarea id="af-text-input" class="textarea mono af-editor" rows={8} aria-label={t('agent_files.guardrail_text')} spellcheck={false}
      value={draft.value.text} onInput={(e) => { draft.edit({ ...draft.value, text: e.currentTarget.value }); save.setOutcome(null); }} />
    {long && <span class="svc-err">{t('agent_files.longer_than', { bytes: TEXT_BYTES.toLocaleString('en-GB') })}</span>}
    <div class="af-save">
      {!global && <ModeSelect levelKey={levelKey} label={t('agent_files.mode_of', { part: t('agent_files.guardrail_text') })} value={draft.value.mode}
        onChange={(mode) => { draft.edit({ ...draft.value, mode }); save.setOutcome(null); }} />}
      <button type="button" class="btn primary" disabled={!draft.dirty || long || save.busy} aria-busy={save.busy} onClick={submit}>{t('agent_files.save')}</button>
      <OutcomeLine outcome={save.outcome} />
    </div>
  </Part>;
}

// ---- the documents of the harnesses ----------------------------------------------------------------
function DocumentPart({ scope, levelKey, level, harness }: { scope: SessionScope | null; levelKey: LevelKey; level: Level; harness: string }) {
  const global = isGlobal(levelKey);
  const doc = level.documents.find((d) => d.harness === harness);
  const fixed = level.fixed.find((d) => d.harness === harness);
  const saved = { text: doc?.text ?? '', mode: global ? LevelMode.UNSPECIFIED : doc?.mode || LevelMode.ADD };
  const draft = useDraft(saved, level.revision);
  const save = useSave();
  const title = documentTitle(harness);
  const problem = documentProblem(harness, draft.value.text);
  const problemText = !problem ? '' : problem.kind === 'reserved' ? t('agent_files.reserved', { path: problem.path })
    : problem.kind === 'unsupported' ? t('agent_files.unsupported_antigravity', { path: problem.path })
    : problem.kind === 'long' ? t('agent_files.longer_than', { bytes: DOCUMENT_BYTES.toLocaleString('en-GB') }) : t('agent_files.not_a_json_object');
  const id = domId('doc-' + harness);
  const submit = async () => {
    const { text, mode } = draft.value;
    if (await save.run(scope, (sc) => saveDocument(sc, levelKey, draft.base, harness, text, mode), draft.rebase)) draft.clear();
  };
  return <Part title={title} id={id}>
    <div class="af-doc">
      <div class="af-doc-edit">
        <textarea class="textarea mono af-editor" rows={10} aria-label={title} spellcheck={false} value={draft.value.text}
          onInput={(e) => { draft.edit({ ...draft.value, text: e.currentTarget.value }); save.setOutcome(null); }} />
        {problemText && <span class="svc-err" role="alert">{problemText}</span>}
        <div class="af-save">
          {!global && <ModeSelect levelKey={levelKey} label={t('agent_files.mode_of', { part: title })} value={draft.value.mode}
            onChange={(mode) => { draft.edit({ ...draft.value, mode }); save.setOutcome(null); }} />}
          <button type="button" class="btn primary" disabled={!draft.dirty || !!problem || save.busy} aria-busy={save.busy} onClick={submit}>{t('agent_files.save')}</button>
          <OutcomeLine outcome={save.outcome} />
        </div>
      </div>
      <div class="af-doc-fixed" role="group" aria-label={t('agent_files.fixed_of', { part: title })}>
        <h3>{t('agent_files.lgtm_keys')}</h3>
        {fixed?.text ? <pre class="code af-pre">{fixed.text}</pre> : <span class="muted">{t('agent_files.none')}</span>}
      </div>
    </div>
  </Part>;
}

// ---- the skills ------------------------------------------------------------------------------------
// Null means all roles. A briefly empty selection never grants all agents a skill.
type Assignment = AgentRole[] | null;
function SkillRoles({ roles, onChange, disabled }: { roles: Assignment; onChange: (roles: Assignment) => void; disabled: boolean }) {
  const id = useId();
  return <fieldset class="af-skill-roles" disabled={disabled}>
    <legend>{t('agent_files.import.assign')}</legend>
    <small class="muted" style="flex-basis:100%">{t('agent_files.import.side_chats')}</small>
    <label class="check"><input type="checkbox" checked={roles === null} onChange={() => onChange(roles ? null : [])} />{t('agent_files.import.all')}</label>
    {Object.keys(ROLE_NAME).map(Number).map((role) => <label class="check" key={role}>
      <input type="checkbox" checked={!!roles?.includes(role)} aria-describedby={roles?.length === 0 ? id : undefined}
        onChange={(e) => onChange(e.currentTarget.checked ? [...(roles ?? []), role] : (roles ?? []).filter((r) => r !== role))} />
      {roleName(role)}
    </label>)}
    {roles?.length === 0 && <span id={id} class="svc-err">{t('agent_files.import.choose')}</span>}
  </fieldset>;
}

function SkillImport({ scope, levelKey, level }: { scope: SessionScope | null; levelKey: LevelKey; level: Level }) {
  const [packages, setPackages] = useState<SkillPackage[]>([]);
  const [chosen, setChosen] = useState<SkillPackage[]>([]);
  const [query, setQuery] = useState('');
  const [roles, setRoles] = useState<Assignment>(null);
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>(null);
  const available = SKILLS - level.skills.length;
  const exists = (item: SkillPackage) => level.skills.some((skill) => skill.name === item.name);
  const selected = chosen.filter((item) => !exists(item));
  const canUpload = !!scope && !busy && selected.length > 0 && selected.length <= available && roles?.length !== 0 && (!roles || level.supportsSkillRoles);
  const names = new Set<string>();
  const repeated = new Set<string>();
  for (const { name } of packages) {
    if (names.has(name)) repeated.add(name);
    names.add(name);
  }
  const reset = () => { setPackages([]); setChosen([]); setQuery(''); setRoles(null); setOutcome(null); };
  const load = async (input: HTMLInputElement) => {
    const files = Array.from(input.files ?? []);
    input.value = '';
    if (!files.length) return;
    reset();
    setBusy(true);
    try {
      const items = await inspectSkills(files);
      setPackages(items);
      if (!items.length) setOutcome({ tone: 'error', text: t('agent_files.import.missing') });
      else if (items.length === 1 && !items[0]!.problem && !exists(items[0]!)) setChosen(items);
    } finally { setBusy(false); }
  };
  const upload = async () => {
    if (!scope || !canUpload) return;
    setBusy(true);
    setOutcome(null);
    let revision = level.revision;
    let count = 0;
    try {
      // Advance only on a confirmed save. Another editor's concurrent change must stop the batch.
      for (const item of selected) {
        if (!scope.isCurrent()) return;
        const files = await readSkillFiles(item);
        if (!scope.isCurrent()) return;
        const next = await saveSkill(scope, levelKey, revision, item.name, item.text, files, roles ?? []);
        if (!scope.isCurrent()) return;
        if (!next || !next.skills.some((skill) => skill.name === item.name)) throw new Error(t('agent_files.import.no_reply'));
        revision = next.revision;
        count++;
        setChosen((prev) => prev.filter((x) => x !== item));
        setPackages((prev) => prev.filter((x) => x !== item));
      }
      setOutcome({ tone: 'ok', text: t('agent_files.import.saved', { count }) });
    } catch (e) {
      if (scope.isCurrent()) setOutcome({ tone: 'error', text: [count && t('agent_files.import.saved', { count }), refusal(e)].filter(Boolean).join(' ') });
    } finally { setBusy(false); }
  };
  return <div class="af-import" aria-busy={busy}>
    <p>{t('agent_files.import.help')}</p>
    <div class="af-save">
      <label class="btn">{t('agent_files.import.folder')}
        <input type="file" class="af-file-input" multiple ref={(el) => { if (el) el.webkitdirectory = true; }}
          disabled={busy} onChange={(e) => void load(e.currentTarget)} />
      </label>
      <label class="btn">{t('agent_files.import.file')}
        <input type="file" class="af-file-input" accept=".md" disabled={busy} onChange={(e) => void load(e.currentTarget)} />
      </label>
      {busy && !packages.length && <span role="status">{t('agent_files.import.reading')}</span>}
    </div>
    {packages.length > 0 && <>
      <p class="muted">{t('agent_files.import.review')}</p>
      {packages.length > 4 && <input class="input" type="search" value={query} placeholder={t('agent_files.import.search')}
        aria-label={t('agent_files.import.search')} onInput={(e) => setQuery(e.currentTarget.value)} />}
      <div class="af-packages">
        {packages.filter((item) => [item.name, item.path, item.description].some((s) => s.toLowerCase().includes(query.trim().toLowerCase()))).map((item) => {
          const name = item.name || item.path;
          const issue = item.problem || (exists(item) ? t('agent_files.import.conflict') : '');
          return <div key={item.path} class="af-package">
            <label class="check"><input type="checkbox" aria-label={t('agent_files.import.select', { name })}
              checked={selected.includes(item)} disabled={busy || !!issue}
              onChange={(e) => {
                const others = selected.filter((other) => other.name !== item.name);
                setChosen(e.currentTarget.checked ? [...others, item] : others);
              }} /><b>{name}</b></label>
            <small class="mono muted">{item.path}</small>
            {issue ? <span class="svc-err">{issue}</span> : <>
              {repeated.has(name) && <span class="warn-text">{t('agent_files.import.duplicates')}</span>}
              <p>{item.description}</p>
              <details>
                <summary>{t('agent_files.import.preview', { name })} · {t('agent_files.skill.count_files', { count: item.files.length })}</summary>
                <pre class="code af-pre">{item.text}</pre>
                <ul>{item.files.map(({ path, file }) => <li key={path}><code>{path}</code> · {t('agent_files.bytes', { bytes: file.size })}</li>)}</ul>
              </details>
            </>}
          </div>;
        })}
      </div>
      {level.supportsSkillRoles && <SkillRoles roles={roles} onChange={setRoles} disabled={busy} />}
      <div class="af-save">
        <button type="button" class="btn primary" disabled={!canUpload}
          onClick={upload}>{t('agent_files.import.save', { count: selected.length })}</button>
        <button type="button" class="btn" disabled={busy} onClick={reset}>{t('agent_files.import.close')}</button>
        <span class={selected.length > available ? 'svc-err' : 'muted'}>{t('agent_files.import.limit', { available, max: SKILLS })}</span>
      </div>
    </>}
    <OutcomeLine outcome={outcome} />
  </div>;
}

interface SkillDraft { name: string; text: string; files: SkillFile[]; roles: Assignment; rolesTouched?: boolean }
const skillTemplate = (name: string) => `---\nname: ${name}\ndescription: \n---\n`;

function SkillEditor({ scope, levelKey, level, skill, fresh, onDone }: {
  scope: SessionScope | null; levelKey: LevelKey; level: Level; skill: SkillDraft; fresh?: boolean; onDone?: () => void;
}) {
  const draft = useDraft<SkillDraft>(skill, level.revision);
  const save = useSave();
  // A text or file edit follows the current server assignment, including on a stale retry.
  const v = draft.value;
  const assigned = v.rolesTouched ? v.roles : skill.roles;
  const size = skillBytes(v.text, v.files);
  const badPath = v.files.find((f) => !skillPathShaped(f.path) || v.files.filter((g) => g.path === f.path).length > 1);
  const problem = byteLength(v.text) > SKILL_TEXT_BYTES ? t('agent_files.longer_than', { bytes: SKILL_TEXT_BYTES.toLocaleString('en-GB') })
    : v.files.length > SKILL_FILES ? t('agent_files.skill.too_many_files', { count: SKILL_FILES })
    : v.files.some((f) => f.content.length > SKILL_FILE_BYTES) ? t('agent_files.skill.file_too_large', { bytes: SKILL_FILE_BYTES.toLocaleString('en-GB') })
    : size > SKILL_BYTES ? t('agent_files.skill.too_large', { bytes: SKILL_BYTES.toLocaleString('en-GB') })
    : badPath ? t('agent_files.skill.bad_path', { path: badPath.path }) : '';
  const setFiles = (files: SkillFile[]) => { draft.edit({ ...v, files }); save.setOutcome(null); };
  const addFiles = async (list: FileList | null) => {
    if (!list) return;
    const added: SkillFile[] = [];
    for (const file of Array.from(list)) added.push({ path: file.name, content: new Uint8Array(await file.arrayBuffer()), program: false } as SkillFile);
    setFiles([...v.files.filter((f) => !added.some((a) => a.path === f.path)), ...added]);
  };
  const submit = async () => {
    if (await save.run(scope, (sc) => saveSkill(sc, levelKey, draft.base, v.name, v.text, v.files, assigned ?? [], !!v.rolesTouched && assigned === null), draft.rebase)) { draft.clear(); onDone?.(); }
  };
  const remove = () => act.confirm({
    title: t('agent_files.skill.remove_title', { name: v.name }), action: t('agent_files.skill.remove'),
    onConfirm: () => void save.run(scope, (sc) => removeSkill(sc, levelKey, level.revision, v.name)),
  });
  return <div class="af-skill-body" role="group" aria-label={t('agent_files.skill.label', { name: v.name })}>
    {level.supportsSkillRoles && <SkillRoles roles={assigned} disabled={save.busy} onChange={(roles) => { draft.edit({ ...v, roles, rolesTouched: true }); save.setOutcome(null); }} />}
    <label class="af-label" for={domId('skill-' + v.name)}>{t('agent_files.skill_editor.skill_md')}</label>
    <textarea id={domId('skill-' + v.name)} class="textarea mono af-editor" rows={8} spellcheck={false} value={v.text}
      onInput={(e) => { draft.edit({ ...v, text: e.currentTarget.value }); save.setOutcome(null); }} />
    <table class="table af-files" aria-label={t('agent_files.skill.files_of', { name: v.name })}>
      <thead><tr><th>{t('agent_files.skill.path')}</th><th>{t('agent_files.skill.size')}</th><th>{t('agent_files.skill.program')}</th><th /></tr></thead>
      <tbody>
        {v.files.map((f, i) => <tr key={i}>
          <td><input class="input mono" aria-label={t('agent_files.skill.path_of', { path: f.path })} value={f.path}
            onInput={(e) => setFiles(v.files.map((g, j) => j === i ? { ...g, path: e.currentTarget.value } as SkillFile : g))} /></td>
          <td class="muted">{t('agent_files.bytes', { bytes: f.content.length.toLocaleString('en-GB') })}</td>
          <td data-label={t('agent_files.skill.program')}><input type="checkbox" aria-label={t('agent_files.skill.program_of', { path: f.path })} checked={f.program}
            onChange={(e) => setFiles(v.files.map((g, j) => j === i ? { ...g, program: e.currentTarget.checked } as SkillFile : g))} /></td>
          <td><button type="button" class="icon-btn sm" aria-label={t('agent_files.skill.remove_file', { path: f.path })}
            onClick={() => setFiles(v.files.filter((_, j) => j !== i))}><Icon name="x" size={14} /></button></td>
        </tr>)}
        {!v.files.length && <tr><td colSpan={4} class="muted">{t('agent_files.skill.no_files')}</td></tr>}
      </tbody>
    </table>
    {problem && <span class="svc-err" role="alert">{problem}</span>}
    <div class="af-save">
      <label class="btn">
        <Icon name="paperclip" size={14} />{t('agent_files.skill.add_files')}
        <input type="file" multiple class="af-file-input" aria-label={t('agent_files.skill.add_files_to', { name: v.name })} onChange={(e) => { void addFiles(e.currentTarget.files); e.currentTarget.value = ''; }} />
      </label>
      <span class="grow" />
      <span class="muted">{t('agent_files.bytes', { bytes: size.toLocaleString('en-GB') })}</span>
      {!fresh && <button type="button" class="btn danger" disabled={save.busy} onClick={remove}>{t('agent_files.skill.remove')}</button>}
      {fresh && <button type="button" class="btn" onClick={onDone}>{t('agent_files.cancel')}</button>}
      <button type="button" class="btn primary" disabled={(!draft.dirty && !fresh) || assigned?.length === 0 || !!problem || save.busy} aria-busy={save.busy} onClick={submit}>{t('agent_files.save')}</button>
      <OutcomeLine outcome={save.outcome} />
    </div>
  </div>;
}

function SkillsPart({ scope, levelKey, level }: { scope: SessionScope | null; levelKey: LevelKey; level: Level }) {
  const [name, setName] = useState('');
  const [fresh, setFresh] = useState<string | null>(null);
  const taken = level.skills.some((x) => x.name === name);
  const why = !name ? '' : !skillNameShaped(name) ? t('agent_files.skill.name_shape') : taken ? t('agent_files.skill.name_taken') : '';
  const full = level.skills.length >= SKILLS;
  return <Part title={t('agent_files.skills')} id="af-skills">
    <p class="muted">{t('agent_files.import.how')}</p>
    {!level.supportsSkillRoles && <p class="muted">{t('agent_files.import.legacy')}</p>}
    <SkillImport scope={scope} levelKey={levelKey} level={level} />
    <div class="af-skills">
      {level.skills.map((x) => <details key={x.name} class="af-skill">
        <summary><b>{x.name}</b><span class="muted">{t('agent_files.skill.count_files', { count: x.files.length })}</span>
          <span class="muted">{x.roles.length ? x.roles.map(roleName).join(', ') : t('agent_files.import.all')}</span>
        </summary>
        <SkillEditor scope={scope} levelKey={levelKey} level={level} skill={{ name: x.name, text: x.text, files: x.files, roles: x.roles.length ? x.roles : null }} />
      </details>)}
      {!level.skills.length && !fresh && <span class="muted">{t('agent_files.none')}</span>}
      {fresh && <div class="af-skill af-fresh">
        <b>{fresh}</b>
        <SkillEditor scope={scope} levelKey={levelKey} level={level} skill={{ name: fresh, text: skillTemplate(fresh), files: [], roles: null }} fresh onDone={() => setFresh(null)} />
      </div>}
    </div>
    {!fresh && !full && <form class="af-save" onSubmit={(e) => { e.preventDefault(); if (name && !why) { setFresh(name); setName(''); } }}>
      <input class="input mono" aria-label={t('agent_files.skill.name')} placeholder={t('agent_files.skill.name')} value={name} onInput={(e) => setName(e.currentTarget.value)} />
      <button type="submit" class="btn" disabled={!name || !!why}><Icon name="plus" size={14} />{t('agent_files.skill.add')}</button>
      {why && <span class="svc-err">{why}</span>}
    </form>}
  </Part>;
}

// ---- the secrets of tool servers -------------------------------------------------------------------
function SecretsPart({ scope }: { scope: SessionScope | null }) {
  const { secrets } = useToolSecrets(scope);
  const now = useNow();
  const [name, setName] = useState('');
  const [value, setValue] = useState('');
  const save = useSave();
  const why = name && !secretNameShaped(name) ? t('agent_files.secret.name_shape')
    : byteLength(value) > SECRET_VALUE_BYTES ? t('agent_files.longer_than', { bytes: SECRET_VALUE_BYTES.toLocaleString('en-GB') }) : '';
  const add = async () => {
    if (!name || !value || why) return;
    const stored = name;
    if (await save.run(scope, (sc) => setToolSecret(sc, stored, value))) { setName(''); setValue(''); }
  };
  const remove = (secret: string) => act.confirm({
    title: t('agent_files.secret.remove_title', { name: secret }), action: t('agent_files.secret.remove'),
    onConfirm: () => void save.run(scope, (sc) => removeToolSecret(sc, secret)),
  });
  return <Part title={t('agent_files.secrets')} id="af-secrets">
    <ul class="svc-lines af-secrets" aria-label={t('agent_files.secrets')}>
      {secrets.map((x) => <li key={x.name}>
        <b class="mono">{x.name}</b>
        <span class="muted grow">{x.changedAt ? t('agent_files.changed_ago', { ago: ago(timestampMs(x.changedAt), now) }) : ''}</span>
        <button type="button" class="btn sm ghost" aria-label={t('agent_files.secret.remove_name', { name: x.name })} onClick={() => remove(x.name)}>{t('agent_files.secret.remove')}</button>
      </li>)}
      {!secrets.length && <li class="muted">{t('agent_files.none')}</li>}
    </ul>
    <form class="af-save" onSubmit={(e) => { e.preventDefault(); void add(); }}>
      <input class="input mono" aria-label={t('agent_files.secret.name')} placeholder={t('agent_files.secret.name')} value={name} autocomplete="off" spellcheck={false} onInput={(e) => setName(e.currentTarget.value)} />
      <input class="input mono" type="password" aria-label={t('agent_files.secret.value')} placeholder={t('agent_files.secret.value')} value={value} autocomplete="off" onInput={(e) => setValue(e.currentTarget.value)} />
      <button type="submit" class="btn" disabled={!name || !value || !!why || save.busy} aria-busy={save.busy}><Icon name="plus" size={14} />{t('agent_files.secret.add')}</button>
      {why && <span class="svc-err">{why}</span>}
      <OutcomeLine outcome={save.outcome} />
    </form>
  </Part>;
}

// ---- the texts of the roles ------------------------------------------------------------------------
function RoleEditor({ scope, role }: { scope: SessionScope | null; role: RoleText }) {
  const [draft, setDraft] = useState<string | null>(null);
  const save = useSave();
  const value = draft ?? role.text ?? role.shippedText;
  const long = byteLength(value) > ROLE_TEXT_BYTES;
  const name = roleName(role.role);
  return <details class="af-skill">
    <summary><b>{name}</b>{role.text !== undefined && <span class="badge info">{t('agent_files.role.changed')}</span>}</summary>
    <div class="af-skill-body">
      <textarea class="textarea mono af-editor" rows={8} aria-label={t('agent_files.role.text_of', { role: name })} spellcheck={false} value={value}
        onInput={(e) => { setDraft(e.currentTarget.value); save.setOutcome(null); }} />
      {long && <span class="svc-err">{t('agent_files.longer_than', { bytes: ROLE_TEXT_BYTES.toLocaleString('en-GB') })}</span>}
      <div class="af-save">
        <button type="button" class="btn" disabled={role.text === undefined || save.busy}
          onClick={async () => { if (await save.run(scope, (sc) => saveRoleText(sc, role.role, undefined))) setDraft(null); }}>{t('agent_files.role.restore_shipped')}</button>
        <button type="button" class="btn primary" disabled={draft === null || long || save.busy} aria-busy={save.busy}
          onClick={async () => { const text = value; if (await save.run(scope, (sc) => saveRoleText(sc, role.role, text))) setDraft(null); }}>{t('agent_files.save')}</button>
        <OutcomeLine outcome={save.outcome} />
      </div>
    </div>
  </details>;
}
function RolesPart({ scope }: { scope: SessionScope | null }) {
  const { roles } = useRoleTexts(scope);
  return <Part title={t('agent_files.roles')} id="af-roles">
    <div class="af-skills">
      {roles.map((r) => <RoleEditor key={r.role} scope={scope} role={r} />)}
      {!roles.length && <span class="muted">{t('agent_files.none')}</span>}
    </div>
  </Part>;
}

// ---- line differences ------------------------------------------------------------------------------
export function DiffView({ before, after, label }: { before: string; after: string; label: string }) {
  const lines = useMemo(() => lineDiff(before, after), [before, after]);
  return <pre class="code af-diff" aria-label={label} tabindex={0}>
    {lines.map((l, i) => <div key={i} class={cx('af-line', l.kind)} data-kind={l.kind}>{l.kind === 'add' ? '+ ' : l.kind === 'del' ? '- ' : '  '}{l.text}</div>)}
  </pre>;
}

// ---- the repository file ---------------------------------------------------------------------------
const DECISION_WORD: Partial<Record<RepositoryFileDecision, [() => string, string]>> = {
  [RepositoryFileDecision.WAITING]: [() => t('agent_files.repo_file.waiting'), 'warn'],
  [RepositoryFileDecision.APPROVED]: [() => t('agent_files.repo_file.approved'), 'success'],
  [RepositoryFileDecision.REFUSED]: [() => t('agent_files.repo_file.refused'), 'error'],
};

export function RepositoryFileApprovalRow({ scope, repositoryId, row, rows, walkthrough = false }: { scope: SessionScope | null; repositoryId: string; row: RepositoryFileApproval; rows: RepositoryFileApproval[]; walkthrough?: boolean }) {
  const now = useNow();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [fileOpen, setFileOpen] = useState(false);
  const word = DECISION_WORD[row.decision];
  const waiting = row.decision === RepositoryFileDecision.WAITING;
  const previous = waiting ? lastApproved(rows) : undefined;
  const decide = async (approve: boolean) => {
    if (!scope || busy) return;
    setBusy(true); setError('');
    try {
      await (approve ? approveRepositoryFile : refuseRepositoryFile)(scope, repositoryId, row.sha256);
    } catch (e) {
      if (scope.isCurrent()) setError(t('agent_files.not_saved', { reason: reason(e) }));
    } finally {
      setBusy(false);
    }
  };
  const short = hex(row.sha256).slice(0, 12);
  return <li class="af-approval" role="group" aria-label={t('agent_files.repo_file.row', { name: row.name, sha: short })} data-sha={hex(row.sha256)}>
    <div class="af-approval-head">
      <b>{row.name}</b>
      <span class="mono faint">{short}</span>
      {word && <span class={cx('badge', word[1])}>{word[0]()}</span>}
      <span class="muted grow">{row.seenAt ? t('agent_files.repo_file.seen_ago', { ago: ago(timestampMs(row.seenAt), now) }) : ''}</span>
      {walkthrough && <button type="button" class="btn sm" aria-expanded={fileOpen} onClick={() => setFileOpen(!fileOpen)}>{t('agent_files.repo_file.open')}</button>}
      {row.decision !== RepositoryFileDecision.APPROVED && <button type="button" class="btn sm primary" disabled={busy} onClick={() => decide(true)}>{t('agent_files.repo_file.approve')}</button>}
      {waiting && <button type="button" class="btn sm" disabled={busy} onClick={() => decide(false)}>{t('agent_files.repo_file.refuse')}</button>}
      {row.decision === RepositoryFileDecision.APPROVED && <button type="button" class="btn sm" disabled={busy} onClick={() => decide(false)}>{t('agent_files.repo_file.withdraw')}</button>}
    </div>
    {error && <span class="svc-err" role="alert">{error}</span>}
    {(!walkthrough || fileOpen) && <>
      <details open={waiting}>
        <summary class="muted">{t('agent_files.repo_file.text')}</summary>
        <pre class="code af-pre">{row.text}</pre>
      </details>
      {previous && <details open>
        <summary class="muted">{t('agent_files.repo_file.difference')}</summary>
        <DiffView before={previous.text} after={row.text} label={t('agent_files.repo_file.difference_of', { name: row.name })} />
      </details>}
    </>}
  </li>;
}

export function RepositoryFilePart({ repositoryId }: { repositoryId: string }) {
  const [scope] = useState(captureSession);
  const all = useRepositoryFiles(scope, [repositoryId]);
  const rows = all.get(repositoryId) ?? [];
  const order = (r: RepositoryFileApproval) => r.decision === RepositoryFileDecision.WAITING ? 0 : 1;
  const sorted = [...rows].sort((a, b) => order(a) - order(b) || (b.seenAt ? timestampMs(b.seenAt) : 0) - (a.seenAt ? timestampMs(a.seenAt) : 0));
  return <Part title={t('agent_files.repository_file')} id="af-repository-file">
    <ul class="af-approvals">
      {sorted.map((row) => <RepositoryFileApprovalRow key={hex(row.sha256)} scope={scope} repositoryId={repositoryId} row={row} rows={rows} />)}
      {!rows.length && <li class="muted">{t('agent_files.none')}</li>}
    </ul>
  </Part>;
}

export function WaitingRepositoryFiles({ repositoryId }: { repositoryId: string }) {
  const scope = captureSession();
  const rows = useRepositoryFiles(scope, [repositoryId], 2000).get(repositoryId) ?? [];
  const waiting = waitingRepositoryFiles(rows);
  if (!waiting.length) return null;
  return <div class="af-pending">
    {waiting.map((row) => <section key={hex(row.sha256)} role="group" aria-label={t('agent_files.repo_file.permission')}>
      <p><b>{t('agent_files.repo_file.permission')}</b></p>
      <p>{t('agent_files.repo_file.introduction', { name: row.name })}</p>
      <p>{t('agent_files.repo_file.explanation')}</p>
      <ul class="af-approvals">
        <RepositoryFileApprovalRow scope={scope} repositoryId={repositoryId} row={row} rows={rows} walkthrough />
      </ul>
    </section>)}
  </div>;
}

export interface RepositoryFileBellEntry {
  id: string;
  label: string;
  hint: string;
  repositoryId: string;
  repositoryName: string;
  row: RepositoryFileApproval;
  rows: RepositoryFileApproval[];
  seenAt: number;
  onSelect: () => void;
}

/** One entry on the bell and on Home for each repository file that waits for the owner's decision. */
export function useRepositoryFileBellEntries(s: State): RepositoryFileBellEntry[] {
  const now = useNow(30_000);
  const scope = agentFilesOffered() ? captureSession() : null;
  const ids = s.server.agentMode ? s.repos.map((r) => r.id) : [];
  const all = useRepositoryFiles(scope, ids);
  const entries: RepositoryFileBellEntry[] = [];
  for (const { id: repositoryId, name: repositoryName } of s.repos) {
    const rows = all.get(repositoryId) ?? [];
    for (const row of waitingRepositoryFiles(rows)) {
      const seenAt = row.seenAt ? timestampMs(row.seenAt) : 0;
      entries.push({
        id: 'repository-file:' + repositoryId + ':' + hex(row.sha256),
        label: t('agent_files.repo_file.permission'),
        hint: `${row.name} · ${repositoryName}` + (row.seenAt ? ' · ' + ago(seenAt, now) : ''),
        repositoryId, repositoryName, row, rows, seenAt,
        onSelect: () => go(`/r/${repositoryId}/settings`),
      });
    }
  }
  return entries;
}

// ---- the whole page --------------------------------------------------------------------------------
/** The page "Agent files" of one level. */
export function AgentFilesPage({ s, levelKey, repositoryId }: { s: State; levelKey: LevelKey; repositoryId?: string | undefined }) {
  const [scope] = useState(captureSession);
  const { level, ready } = useLevel(scope, levelKey);
  const global = isGlobal(levelKey);
  const changed = level?.changedAgents ?? 0;
  const [restarting, setRestarting] = useState(false);
  const restart = async () => {
    if (!scope || restarting) return;
    setRestarting(true);
    try {
      const marked = await restartChangedAgents(scope);
      if (scope.isCurrent()) act.toast(t('agent_files.restart.marked', { count: marked }));
    } catch (e) {
      if (scope.isCurrent()) act.toast(t('agent_files.not_saved', { reason: reason(e) }), 'error');
    } finally {
      setRestarting(false);
    }
  };
  const head = <div class="af-head">
    <h1 class="page-title">{t('agent_files.title')}</h1>
    <span class="grow" />
    <button type="button" class="btn" disabled={!level} onClick={() => document.getElementById('af-skills')?.scrollIntoView({ block: 'start' })}>
      {t('agent_files.skills')}
    </button>
    <button type="button" class="btn" disabled={!level} onClick={() => act.openDialog({ type: 'agent-files-history', levelKey })}>
      <Icon name="history" size={14} />{t('agent_files.history')}
    </button>
    <button type="button" class="btn" disabled={changed === 0 || restarting} aria-busy={restarting} onClick={restart}>
      <Icon name="refresh-cw" size={14} />{t('agent_files.restart.button')}<span class={cx('count', changed > 0 && 'warn')} aria-label={t('agent_files.restart.count', { count: changed })}>{changed}</span>
    </button>
  </div>;
  if (!level) return <div class="page af-page" aria-busy={!ready}>{head}<Empty title={ready ? t('agent_files.none') : t('agent_files.loading')} /></div>;
  return <div class="page af-page">
    {head}
    <TextPart key={'text:' + levelKey.projectId + levelKey.repositoryId} scope={scope} levelKey={levelKey} level={level} />
    {DOCUMENT_HARNESSES.map((h) => <DocumentPart key={h} scope={scope} levelKey={levelKey} level={level} harness={h} />)}
    <SkillsPart key={'skills:' + levelKey.projectId + levelKey.repositoryId} scope={scope} levelKey={levelKey} level={level} />
    <SkillsChat s={s} levelKey={levelKey} level={level} />
    {global && <SecretsPart scope={scope} />}
    {global && <RolesPart scope={scope} />}
    {repositoryId && <RepositoryFilePart repositoryId={repositoryId} />}
  </div>;
}

// ---- the history of a level ------------------------------------------------------------------------
function partLabel(key: string): string {
  if (key === 'text') return t('agent_files.guardrail_text');
  if (key.startsWith('document:')) return documentTitle(key.slice('document:'.length));
  if (key.startsWith('roles:')) return t('agent_files.import.assigned', { name: key.slice('roles:'.length) });
  if (key.startsWith('skill:')) { const rest = key.slice('skill:'.length); const slash = rest.indexOf('/'); return t('agent_files.scope.path_and_name', { path: rest.slice(0, slash), name: rest.slice(slash + 1) }); }
  return key;
}
function changedPart(key: string): string {
  if (key === 'text') return t('agent_files.guardrail_text');
  if (key.startsWith('document:')) return documentTitle(key.slice('document:'.length));
  if (key.startsWith('skill:')) return t('agent_files.skill.label', { name: key.slice('skill:'.length) });
  return key;
}
const sameBytes = (a: Uint8Array, b: Uint8Array) => a.length === b.length && a.every((x, i) => x === b[i]);

function Differences({ before, after }: { before: Level | undefined; after: Level | undefined }) {
  const a = levelParts(before); const b = levelParts(after);
  for (const skill of before?.skills ?? []) if (skill.roles.length) a.set('roles:' + skill.name, skill.roles.map(roleName).join(', '));
  for (const skill of after?.skills ?? []) if (skill.roles.length) b.set('roles:' + skill.name, skill.roles.map(roleName).join(', '));
  const keys = [...new Set([...a.keys(), ...b.keys()])].sort();
  const changed = keys.filter((k) => {
    const x = a.get(k); const y = b.get(k);
    if (typeof x === 'string' || typeof y === 'string') return (x ?? '') !== (y ?? '');
    return !x || !y || !sameBytes(x, y);
  });
  if (!changed.length) return <span class="muted">{t('agent_files.history.no_difference')}</span>;
  return <div class="af-diffs">
    {changed.map((k) => {
      const x = a.get(k); const y = b.get(k);
      const tx = x === undefined ? '' : typeof x === 'string' ? x : utf8(x);
      const ty = y === undefined ? '' : typeof y === 'string' ? y : utf8(y);
      return <div key={k} class="af-diff-part">
        <h3>{partLabel(k)}</h3>
        {tx === null || ty === null ? <span class="muted">{t('agent_files.history.binary_changed')}</span> : <DiffView before={tx} after={ty} label={t('agent_files.history.difference_of', { part: partLabel(k) })} />}
      </div>;
    })}
  </div>;
}

function HistoryDialog({ d }: { s: State; d: DialogState }) {
  const levelKey = d.levelKey as LevelKey;
  const [scope] = useState(captureSession);
  const { level } = useLevel(scope, levelKey);
  const now = useNow();
  const [list, setList] = useState<LevelRevision[] | null>(null);
  const [error, setError] = useState('');
  const [from, setFrom] = useState<bigint | null>(null);
  const [to, setTo] = useState<bigint | null>(null);
  const [pair, setPair] = useState<[Level | undefined, Level | undefined] | null>(null);
  const [busy, setBusy] = useState(false);
  const current = level?.revision;
  useEffect(() => {
    if (!scope) return;
    let live = true;
    levelHistory(scope, levelKey).then((revisions) => {
      if (!live) return;
      setList(revisions);
      setTo((x) => x ?? revisions[0]?.revision ?? null);
      setFrom((x) => x ?? revisions[1]?.revision ?? revisions[0]?.revision ?? null);
    }, (e) => { if (live) setError(reason(e)); });
    return () => { live = false; };
  }, [scope, current]);
  useEffect(() => {
    if (!scope || from === null || to === null) return;
    let live = true;
    Promise.all([levelAt(scope, levelKey, from), levelAt(scope, levelKey, to)]).then((p) => { if (live) setPair(p); }, (e) => { if (live) setError(reason(e)); });
    return () => { live = false; };
  }, [scope, from, to]);
  const restore = async (revision: bigint) => {
    if (!scope || current === undefined || busy) return;
    setBusy(true); setError('');
    try {
      await restoreRevision(scope, levelKey, current, revision);
      if (scope.isCurrent()) act.toast(t('agent_files.history.restored', { revision: String(revision) }));
    } catch (e) {
      if (scope.isCurrent()) setError(refusal(e));
    } finally {
      setBusy(false);
    }
  };
  const pick = (label: string, value: bigint | null, set: (v: bigint) => void) => <label class="row" style="gap:6px">
    <span class="muted">{label}</span>
    <select class="select" aria-label={label} value={value === null ? '' : String(value)} onChange={(e) => set(BigInt(e.currentTarget.value))}>
      {(list ?? []).map((r) => <option key={String(r.revision)} value={String(r.revision)}>{t('agent_files.history.revision', { revision: String(r.revision) })}</option>)}
    </select>
  </label>;
  return <Dialog title={t('agent_files.history')} size="wide" onClose={act.closeDialog} foot={<button type="button" class="btn" onClick={act.closeDialog}>{t('agent_files.done')}</button>}>
    {error && <p class="error-text" role="alert">{error}</p>}
    {!list ? <span class="muted" role="status">{t('agent_files.loading')}</span> : <>
      <ul class="af-revisions" aria-label={t('agent_files.history.revisions')}>
        {list.map((r) => <li key={String(r.revision)} role="group" aria-label={t('agent_files.history.revision', { revision: String(r.revision) })}>
          <b>{t('agent_files.history.revision', { revision: String(r.revision) })}</b>
          <span class="muted">{r.changedAt ? ago(timestampMs(r.changedAt), now) : ''}</span>
          <span class="grow af-changed">{r.changed.map(changedPart).join(', ')}</span>
          {r.revision === current ? <span class="badge">{t('agent_files.history.current')}</span>
            : <button type="button" class="btn sm" disabled={busy} onClick={() => restore(r.revision)}>{t('agent_files.history.restore')}</button>}
        </li>)}
      </ul>
      {list.length > 1 && <>
        <div class="row af-save">{pick(t('agent_files.history.from'), from, setFrom)}{pick(t('agent_files.history.to'), to, setTo)}</div>
        {pair && <Differences before={pair[0]} after={pair[1]} />}
      </>}
    </>}
  </Dialog>;
}
registerDialog('agent-files-history', HistoryDialog);

// ---- the Setup of an agent's start -----------------------------------------------------------------
function SetupDialog({ s, d }: { s: State; d: DialogState }) {
  const [scope] = useState(captureSession);
  const agent = byId(s.agents, d.agent as string);
  const [setup, setSetup] = useState<GetAgentSetupResponse | null>(null);
  const [error, setError] = useState<{ text: string; quiet: boolean } | null>(null);
  const now = useNow();
  useEffect(() => {
    if (!scope) return;
    let live = true;
    setSetup(null);
    setError(null);
    agentSetup(scope, d.agent as string).then((x) => { if (live) setSetup(x); },
      (e) => { if (live) setError(notStarted(e) ? { text: t('agent_files.setup.not_started'), quiet: true } : { text: reason(e), quiet: false }); });
    return () => { live = false; };
  }, [scope, d.agent, agent?.startedAt, agent?.state === 'starting', agent?.clientId]);
  const file = setup?.repositoryFile;
  const machine = setup && (byId(s.machines, setup.machineId)?.name || setup.machineId);
  const fileState = !file ? '' : file.given ? t('agent_files.setup.given')
    : file.size > BigInt(REPOSITORY_FILE_BYTES) ? t('agent_files.setup.not_given_too_large') : t('agent_files.setup.not_given_not_approved');
  const title = agent ? t('agent_files.setup.title_of', { name: agent.name }) : t('agent_files.setup.title');
  return <Dialog title={title} size="wide" onClose={act.closeDialog} foot={<button type="button" class="btn" onClick={act.closeDialog}>{t('agent_files.done')}</button>}>
    {error && <p class={error.quiet ? 'muted' : 'error-text'} role="status">{error.text}</p>}
    {!setup && !error && <span class="muted" role="status">{t('agent_files.loading')}</span>}
    {setup && <div class="af-setup">
      <div class="row" style="gap:8px;flex-wrap:wrap">
        {setup.changedSince && <span class="badge warn">{t('agent_files.setup.changed_since')}</span>}
        {setup.composedAt && <span class="muted">{t('agent_files.setup.composed_ago', { ago: ago(timestampMs(setup.composedAt), now) })}</span>}
      </div>
      <section aria-label={t('agent_files.setup.instructions')}>
        <h3>{t('agent_files.setup.instructions')}</h3>
        <pre class="code af-pre">{setup.instructions}</pre>
      </section>
      <section aria-label={t('agent_files.repository_file')}>
        <h3>{t('agent_files.repository_file')}</h3>
        {file ? <span>{t('agent_files.setup.file_line', { name: file.name, bytes: Number(file.size).toLocaleString('en-GB'), state: fileState })}</span>
          : <span class="muted">{t('agent_files.none')}</span>}
      </section>
      <section aria-label={t('agent_files.setup.files')}>
        <h3>{t('agent_files.setup.files')}</h3>
        {setup.filesSha256.length === 32 && machine && <div class="row" style="gap:8px;flex-wrap:wrap" role="status">
          <span class={setup.filesApplied ? 'success-text' : 'muted'}>
            {setup.filesApplied ? t('agent_files.setup.applied', { machine }) : t('agent_files.setup.unconfirmed', { machine })}
          </span>
          <code class="mono" title={hex(setup.filesSha256)}>{t('agent_files.setup.revision', { digest: hex(setup.filesSha256).slice(0, 12) })}</code>
        </div>}
        {setup.files.map((f) => <details key={f.path} open>
          <summary class="mono">{f.path}</summary>
          <pre class="code af-pre" aria-label={f.path}>{f.text}</pre>
        </details>)}
        {!setup.files.length && <span class="muted">{t('agent_files.none')}</span>}
      </section>
      <section aria-label={t('agent_files.lgtm_keys')}>
        <h3>{t('agent_files.lgtm_keys')}</h3>
        {setup.fixed.map((f) => <details key={f.path} open>
          <summary class="mono">{f.path}</summary>
          <pre class="code af-pre" aria-label={t('agent_files.fixed_of', { part: f.path })}>{f.text}</pre>
        </details>)}
        {!setup.fixed.length && <span class="muted">{t('agent_files.none')}</span>}
      </section>
    </div>}
  </Dialog>;
}
registerDialog('agent-setup', SetupDialog);

/** Opens the Setup of an agent's current start. */
export const openSetup = (agentId: string): void => act.openDialog({ type: 'agent-setup', agent: agentId });
