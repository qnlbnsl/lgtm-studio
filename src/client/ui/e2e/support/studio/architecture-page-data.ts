// The data of an exported Architecture page, in the shape that the viewer of the real server reads
// (src/server/internal/architecture/graph/page.go). A graph of the test server gives a PageInput,
// and pageData keeps out what the page must never hold: a path outside the repository, a private
// file, and the optional parts that the person did not choose.
//
// This file uses no file, no network and no Node API.
import {
  ArchitectureItemKind as Kind, ArchitectureLinkKind as LinkKind, ArchitectureStatus as Status,
  type ArchitectureExportContents,
} from '@lgtm/api/architecture';
import type { Change, Evidence, Finding, Flow, Work } from './architecture-graph.ts';

/** One item of a graph for a page. The root comes first, and a parent comes before its children. */
export interface PageNode {
  id: string; kind: Kind; parent: string; label: string; summary: string; path?: string | undefined; line?: number | undefined;
  method?: string | undefined; address?: string | undefined; status?: Status | undefined; process?: string | undefined;
  files?: number | undefined; notes?: string[] | undefined;
  /** The sentence in developer terms, and the kind of a definition, a store or an outside service. */
  technical?: string | undefined; detailKind?: string | undefined;
  /** The card's own change note, and the task that it belongs to. */
  changeNote?: string | undefined; changeTaskId?: string | undefined;
}
/** The single connections of one kind between two items. */
export interface PageLink { from: string; to: string; kind: LinkKind; count: number; crosses: boolean; inferred: boolean }
export interface PageInput {
  title: string; summary: string; revision: string; createdAt?: number | undefined;
  nodes: PageNode[]; links: PageLink[];
  tour: { itemId: string; title: string; note: string }[];
  flows: Flow[];
  screens: { itemId: string; label: string; route: string; path: string; walkthrough?: Flow | undefined }[];
  changes: Change[];
  /** The tasks that explain the recent changes, the task of the newest commit first. */
  work: Work[];
  /** The findings that the person did not dismiss. */
  findings: Finding[];
}

interface Step { i: number; l: string; n?: string; p?: string; x?: boolean; k?: string; e?: string[] }
/** The data of a page. The fields have the short names of page.go. */
export interface PageData {
  v: 2; title: string; summary?: string; revision: string; created?: string;
  contents: { flows: boolean; notes: boolean; recent: boolean; health: boolean };
  items: { id: string; k: string; p: number; l: string; s?: string; t?: string; d?: string; f?: string; n?: number; m?: string; a?: string; st?: string; pr?: string; fc?: number; no?: string[]; w?: number; cn?: string }[];
  links: [number, number, string, number, number, number][];
  tour: { i: number; t: string; n?: string }[];
  flows: { t: string; d?: string; steps: Step[] }[];
  screens: { i: number; l: string; r?: string; f?: string; w?: Step[] }[];
  /** A change and a card name their task by 1 more than its number in `work`. */
  changes: { i: number; f: string; c?: string; w?: number }[];
  work: { id: string; l: string; t?: string; a?: string; d?: string }[];
  findings: { v: number; t: string; d?: string; items?: number[]; e?: string[] }[];
}

/** A file whose name suggests keys, passwords or private settings, as the scan of the real runner treats it. */
const PRIVATE = /(^|\/)(\.env(\..*)?|.*\.(pem|key|p12|pfx)|id_(rsa|ed25519|ecdsa)(\.pub)?|\.netrc|\.npmrc|credentials(\.json)?|secrets?\.(json|ya?ml|toml))$/i;

/** A path that a page may hold: relative to the repository, inside it, and not private. Empty otherwise. */
export function safePath(path: string | undefined): string {
  const p = (path ?? '').trim();
  if (!p || p.startsWith('/') || p.startsWith('\\') || p.startsWith('~') || /^[A-Za-z]:/.test(p) || p.includes('..') || PRIVATE.test(p)) return '';
  return p;
}

const word = (name: string | undefined) => (name ?? '').toLowerCase();

// The one rule of the sentences of a task, as exportSentence of the real server applies it
// (src/server/internal/architecture/graph/export_words.go): a sentence that holds a path of the
// computer, a link, a long span of code, or anything that looks like a pasted line of source or of a
// chat is left out whole.
const LEAKS: RegExp[] = [
  /~\/|\/home\/|\/Users\/|\/root\/|\$HOME\b|%USERPROFILE%/,
  /(^|[\s("'[=,:;])\/[A-Za-z0-9._~-]/,
  /(^|[^A-Za-z0-9])[a-z]:[\\/]|\\\\[A-Za-z0-9]/i,
  /\bfile:\S|\b[a-z][a-z0-9+.-]*:\/\//i,
  /```|~~~/,
  /^\s*(func|def|class|import|from|package|const|let|var|return|public|private|static|async|fn|use|#include|#!)\b/,
  /:=|=>|===?|!==?|&&|\|\|/,
  /[A-Za-z_][\w.]*\([^)]*\)\s*[{;]/,
  /[;{}]\s*$/,
  /<\/?[A-Za-z][\w-]*(\s[^>]*)?\/?>/,
  /^\s*[$#>]\s/,
  /(^|[.!?]\s+)(user|human|assistant|claude|codex|owner|ai|system|me|you|q|a)\s*:\s/i,
  /^\s*\[?\d{1,2}:\d{2}(:\d{2})?\]?\s/,
  /^\s*\[\d{4}-\d{2}-\d{2}/,
];

/** A sentence of a task that an export may hold, or the empty string. */
export function exportSentence(text: string): string {
  const s = text.trim();
  if (!s || LEAKS.some((re) => re.test(s))) return '';
  for (const m of s.matchAll(/`([^`]*)`/g)) if (m[1]!.length > 40 || !/^[A-Za-z0-9_.\-/:#]+$/.test(m[1]!)) return '';
  return s;
}

/** The data of a page with the parts that the person chose. */
export function pageData(input: PageInput, contents: ArchitectureExportContents | undefined): PageData {
  const data: PageData = {
    v: 2, title: input.title, revision: input.revision.slice(0, 12) || 'unknown',
    contents: { flows: false, notes: false, recent: false, health: false },
    items: [], links: [], tour: [], flows: [], screens: [], changes: [], work: [], findings: [],
  };
  if (input.summary) data.summary = input.summary;
  if (input.createdAt) data.created = new Date(input.createdAt).toISOString().slice(0, 10);

  const number = new Map<string, number>();
  const parentOf = new Map<string, string>();
  for (const node of input.nodes) {
    parentOf.set(node.id, node.parent);
    // A file or a definition without a path that the page may hold stays out, and so does everything inside it.
    const path = safePath(node.path);
    if ((node.kind === Kind.FILE || node.kind === Kind.SYMBOL) && !path) continue;
    const parent = node.parent ? number.get(node.parent) : -1;
    if (parent === undefined) continue;
    const item: PageData['items'][number] = { id: node.id, k: word(Kind[node.kind]), p: parent, l: node.label };
    if (node.summary) item.s = node.summary;
    if (node.technical) item.t = node.technical;
    if (node.detailKind && (node.kind === Kind.SYMBOL || node.kind === Kind.STORE || node.kind === Kind.EXTERNAL)) item.d = node.detailKind;
    if (path) { item.f = path; if (node.line) item.n = node.line; }
    if (node.method) item.m = node.method;
    if (node.address) item.a = node.address;
    if (node.status && node.status !== Status.SHIPPED) item.st = word(Status[node.status]);
    if (node.process) item.pr = node.process;
    if (node.files) item.fc = node.files;
    if (contents?.notes && node.notes?.length) { item.no = [...node.notes]; data.contents.notes = true; }
    number.set(node.id, data.items.length);
    data.items.push(item);
  }
  // An item that the page leaves out, such as a definition of a private file, stands for its nearest ancestor on the page.
  const numberOf = (id: string): number => {
    for (let at: string | undefined = id; at; at = parentOf.get(at)) { const n = number.get(at); if (n !== undefined) return n; }
    return -1;
  };
  for (const link of input.links) {
    const from = numberOf(link.from), to = numberOf(link.to);
    if (from < 0 || to < 0 || from === to) continue;
    data.links.push([from, to, word(LinkKind[link.kind]), link.count, link.crosses ? 1 : 0, link.inferred ? 1 : 0]);
  }
  const evidence = (list: Evidence[]) => list.flatMap((e) => { const p = safePath(e.path); return p ? [e.line ? `${p}:${e.line}` : p] : []; });
  const steps = (flow: Flow): Step[] => flow.steps.map((s) => {
    const step: Step = { i: numberOf(s.itemId), l: s.label };
    if (s.note) step.n = s.note;
    if (s.process) step.p = s.process;
    if (s.crossesProcess) step.x = true;
    if (s.linkKind) step.k = word(LinkKind[s.linkKind]);
    const e = evidence(s.evidence);
    if (e.length) step.e = e;
    return step;
  });

  for (const stop of input.tour) data.tour.push({ i: numberOf(stop.itemId), t: stop.title, ...(stop.note && { n: stop.note }) });
  if (contents?.flows) {
    for (const flow of input.flows) data.flows.push({ t: flow.title, ...(flow.description && { d: flow.description }), steps: steps(flow) });
    data.contents.flows = data.flows.length > 0;
  }
  for (const screen of input.screens) {
    const at = numberOf(screen.itemId);
    if (at < 0) continue;
    const out: PageData['screens'][number] = { i: at, l: screen.label };
    if (screen.route) out.r = screen.route;
    if (safePath(screen.path)) out.f = safePath(screen.path);
    if (contents?.flows && screen.walkthrough?.steps.length) { out.w = steps(screen.walkthrough); data.contents.flows = true; }
    data.screens.push(out);
  }
  if (contents?.recentWork) {
    // A task is written only when a change that the page holds names it, in the order of the work.
    const kept = input.changes.filter((change) => safePath(change.path));
    const task = new Map<string, number>();
    for (const w of input.work) {
      if (!kept.some((change) => change.taskId === w.taskId)) continue;
      const out: PageData['work'][number] = { id: w.taskId, l: w.label };
      const [title, asked, done] = [exportSentence(w.title), exportSentence(w.asked), exportSentence(w.done)];
      if (title) out.t = title;
      if (asked) out.a = asked;
      if (done) out.d = done;
      data.work.push(out);
      task.set(w.taskId, data.work.length);
    }
    for (const change of kept) {
      const w = task.get(change.taskId);
      data.changes.push({ i: change.itemId ? numberOf(change.itemId) : -1, f: safePath(change.path), ...(change.change && { c: change.change }), ...(w && { w }) });
    }
    for (const node of input.nodes) {
      const at = number.get(node.id), w = node.changeTaskId ? task.get(node.changeTaskId) : undefined;
      if (at === undefined || !w) continue;
      data.items[at]!.w = w;
      const note = exportSentence(node.changeNote ?? '');
      if (note) data.items[at]!.cn = note;
    }
    data.contents.recent = data.changes.length > 0;
  }
  if (contents?.health) {
    for (const finding of input.findings) {
      const items = finding.itemIds.map(numberOf).filter((n) => n >= 0);
      const e = evidence(finding.evidence);
      data.findings.push({ v: finding.severity, t: finding.title, ...(finding.detail && { d: finding.detail }), ...(items.length && { items }), ...(e.length && { e }) });
    }
    data.contents.health = data.findings.length > 0;
  }
  return data;
}
