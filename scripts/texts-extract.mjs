#!/usr/bin/env node
// Moves the screen texts of the website into one catalog, src/client/ui/src/texts/en.json.
//
// Use:
//   node scripts/texts-extract.mjs [--dry-run [--base <git revision>]] [--report <file.md>] [target ...]
//   node scripts/texts-extract.mjs --verify [--base <git revision>] [target ...]
//
// --base makes the run read each target as it stands in a revision of Git, instead of the disk.
// --report writes a Markdown report and, beside it, a TSV file with every string the run left and
// the catalog as the run leaves it.
//
// A target is a file under src/client/ui/src/, or a part of one: `file#first..last` takes the
// top-level declarations from the one named `first` to the one named `last`. Without a target,
// the script takes every file under src/client/ui/src/ except the excluded ones below.
//
// The script replaces each screen text with a call of `t(key, values)` from src/texts, and adds
// the text to the catalog. A text with values keeps its whole sentence in the catalog, with named
// placeholders. A key names the screen and the purpose of the text. Once a key exists, the catalog
// is the source of truth: a second run keeps every key and changes nothing that it converted.
//
// The script never guesses silently. A string that it cannot convert safely, or that it is not sure
// is a screen text, goes into the report with its file, line, text and reason. `--dry-run` writes
// nothing except the report. `--verify` checks the working tree for uncatalogued texts and catalog
// entries with edge whitespace. With `--base`, it re-plans the targets from that revision and checks
// that the files on disk are exactly the plan and that the catalog matches the original strings.
//
// Two environment variables help a person who changes the script. TEXTS_EXTRACT_DEBUG=1 stops at the
// first error inside a file instead of reporting it, and prints the fragments of a failed check in
// --verify. TEXTS_EXTRACT_EDITS=1 prints every replacement that the plan makes.
//
// The parser and the checker come from the TypeScript package of the website (tsc-rs, the port of
// TypeScript 7), through its programming interface `typescript/unstable/*`.
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const FRONTEND = join(ROOT, 'src/client/ui');
const SRC = join(FRONTEND, 'src');
const TEXTS = join(SRC, 'texts');
const CATALOG = join(TEXTS, 'en.json');

// ---- what the script leaves alone --------------------------------------------------------------

/** Files and folders under src/ whose strings are not screen texts, with the reason. */
const EXCLUDED = [
  ['data.ts', 'sample data'],
  ['files-data.ts', 'sample data'],
  ['icons.ts', 'icon drawings'],
  ['types.ts', 'types'],
  ['types/', 'types'],
  ['texts/', 'the catalog and its helper'],
];

/**
 * Names whose strings the server sends, or the website compares with what the server sends.
 * They stay in the code until the contract carries a code for each sentence.
 */
const PROTOCOL = [
  { file: 'server/agent-copy.ts', names: ['agentRefusals', 'notTaken', 'levelNotOffered'] },
  { file: 'server/attachments.ts', names: ['attachmentRefusals'] },
  { file: 'server/checkouts.ts', names: ['SENTENCES'] },
  { file: 'server/folders.ts', names: ['folderRefusals', 'folderWait'] },
  { file: 'server/requests.ts', names: ['requestRefusals'] },
];

/**
 * A person's decisions on strings that the script reports as unsure. A decision names the file
 * and either the variable that holds the string or the string itself. `move` converts it, and
 * `keep` leaves it in the code without a report line.
 */
const DECISIONS = [
  { file: 'screens/create-repository.tsx', decision: 'keep', why: 'starter source files and Git ignore patterns', match: /^(?:\.env\n|ignore \+ '|'(?:module example\.com|package main|def main|<!doctype html))/ },
  { file: 'font-preferences.ts', text: 'JetBrains Mono', decision: 'keep', why: 'font family name' },
  { file: 'screens/browser.tsx', text: 'mono pv-port', decision: 'keep', why: 'stylesheet classes for the preview port input' },
  { file: 'screens/workflows/map.tsx', text: 'top left', decision: 'keep', why: 'transform origin' },
  { file: 'server/work-records.ts', decision: 'keep', why: 'procedure names stored with a replay', match: /^(MoveSprint|RankSprint|AddTask|SetPostAnswered|PurgePost|AgreeEndResult|ReopenEndResult|MoveProject|EndImport|DeleteTeam|DecideStatement|ApproveReviewRound|PauseProject|ResumeProject|ActOnStalledWork)$/ },
  { file: 'screens/harness-catalog.ts', within: 'SUPPORTED', decision: 'keep', why: 'literal launch commands from the harness registry', match: /^(agy acp --disable-telemetry --sandbox|cursor-agent acp|opencode acp|copilot --acp|kiro-cli acp --agent-engine=v3|grok agent stdio)$/ },
  { file: 'screens/harness-catalog.ts', within: 'SUPPORTED', decision: 'keep', why: 'licence identifiers in the harness registry', match: /^(Proprietary|Apache-2\.0)$/ },
  { file: 'harnesses.tsx', within: 'pinFacts', decision: 'keep', why: 'product name and licence identifiers of the pinned programs', match: /^(OpenCode|MIT \/ Unlicense)$/ },
  { file: 'answer-feedback.tsx', decision: 'keep', why: 'prefixes parsed from server replies', match: /^The owner (accepted your recommendation for|answered) "$/ },
  { file: 'brands.ts', decision: 'keep', why: 'vector path for a brand icon', match: /^M12 \.297c/ },
  { file: 'font-preferences.ts', decision: 'keep', why: 'font family names and the font fallback stack', match: /^(?:'JetBrains Mono', ui-monospace,|MesloLGS NF$|Fira Code$|Menlo$)/ },
  { file: 'screens/add-runner.tsx', decision: 'keep', why: 'local shell commands for joining a runner', match: /^(?:set -e; saved=|'mkdir -p ~)/ },
  { file: 'screens/addons-shared.tsx', decision: 'keep', why: 'vector paths of add-on icons', match: /^<path d="/ },
  { file: 'screens/architecture/blueprint.tsx', decision: 'keep', why: 'example repository file path', match: /^docs\/product\.md$/ },
  { file: 'screens/architecture/board/view.tsx', decision: 'keep', why: 'canvas transform', match: /^`translate\(/ },
  { file: 'screens/architecture/export-page.tsx', decision: 'keep', why: 'catalog keys passed to the text helper', match: /^architecture\.export\.(page|json)_title$/ },
  { file: 'screens/architecture/page.tsx', decision: 'keep', why: 'media query', match: /^\(max-width: 860px\)$/ },
  { file: 'screens/architecture/system-board.ts', decision: 'keep', why: 'identifiers for board cards', match: /^'(repository|libraries|service) ' \+ / },
  { file: 'screens/home/grid.tsx', decision: 'keep', why: 'drag transform and grid row span', match: /^(`translate\(|'span ' \+ Math.ceil)/ },
  { file: 'screens/home/panel.tsx', decision: 'keep', why: 'media query', match: /^\(max-width: 760px\)$/ },
  { file: 'screens/lead-voice.tsx', decision: 'keep', why: 'safe area spacing', match: /^calc\(var\(--space-4\) \+ env\(safe-area-inset-bottom\)\)$/ },
  { file: 'screens/super-chat-view.ts', decision: 'keep', why: 'route allowlists for page sharing', match: /^(home center conversation |screens screen file )/ },
  { file: 'screens/super-chat.tsx', decision: 'keep', why: 'terminal name validated against the server reply', match: /^ownerChatPrefix \+/ },
  { file: 'screens/terminal.tsx', decision: 'keep', why: 'prefix used to identify existing owner terminals', match: /^Super chat · $/ },
  { file: 'screens/workflows/map.tsx', decision: 'keep', why: 'canvas font specifications and vector path commands', match: /^`\$\{size\('--text-(xs|sm)'\)\}px |^`(M | L )\$\{/ },
  { file: 'server/chats.ts', decision: 'keep', why: 'procedure names for replay keys', match: /^(CreateChat|RenameChat|SetReadUp|ProposePromotion|AnswerPromotion)$/ },
  { file: 'screens/home/grid.tsx', decision: 'keep', why: 'keyboard event key values', match: /^(Arrow(Up|Down|Left|Right)|Home|End)$/ },
  { file: 'screens/models/matrix.tsx', decision: 'keep', why: 'keyboard event key values', match: /^(Arrow(Up|Down|Left|Right)|Home|End)$/ },
  { file: 'screens/models/model-menu.tsx', decision: 'keep', why: 'keyboard event key values', match: /^(Arrow(Up|Down|Left|Right)|Home|End)$/ },
  { file: 'screens/workflows/navigator.tsx', decision: 'keep', why: 'keyboard event key values', match: /^(Arrow(Up|Down|Left|Right)|Home|End)$/ },
  { file: 'screens/super-chat.tsx', within: 'launchCommand', decision: 'keep', why: 'shell arguments for launching or resuming a harness' },
  { file: 'screens/super-chat.tsx', within: 'withViewTool', decision: 'keep', why: 'shell arguments for launching or resuming a harness' },
  { file: 'server/agent-copy.ts', name: 'refused', decision: 'move', why: 'the website writes this sentence; it is compared only with what this file returns' },
  { file: 'server/agent-copy.ts', name: 'noAnswer', decision: 'move', why: 'the website writes this sentence; it is compared only with what this file returns' },
  { file: 'agent-files.tsx', within: 'skillTemplate', decision: 'keep', why: 'initial contents of a new skill file' },
  { file: 'dialogs.tsx', within: 'signIn', decision: 'keep', why: 'the command and prompt of the simulated terminal', match: /^(codex login|claude \/login|`you@)/ },
  { file: 'harnesses.tsx', decision: 'keep', why: 'shell commands assembled for the clipboard', match: /^(?:'unzip |'tar -xf |'curl --fail |'echo ")/ },
  { file: 'screens/harness-catalog.ts', decision: 'keep', why: 'shell commands assembled for the clipboard', match: /^`(?:npm install |curl --fail |echo "|unzip |tar --extract )/ },
  { file: 'server/runner-installer.ts', within: 'installCommand', decision: 'keep', why: 'shell command for the runner installer' },
  { file: 'server/workflows.ts', within: 'textOf', decision: 'keep', why: 'field names of a definition file, shown when two versions are compared' },
  { file: 'server/runner-installer.ts', within: 'enrollmentCommand', decision: 'keep', why: 'shell commands and flags for runner enrollment' },
  { file: 'signins.tsx', decision: 'keep', why: 'shell commands that start a harness sign-in', match: /^(?:claude setup-token|codex login --device-auth|agy acp --login --disable-telemetry|agent login)$/ },
  { file: 'screens/auth.tsx', text: "harness + '\\n' + id", decision: 'keep', why: 'a compound identifier for a model choice' },
  { file: 'screens/service.tsx', text: "harness + '\\n' + model", decision: 'keep', why: 'a compound identifier for a model choice' },
  { file: 'server/agent-actions.ts', text: 'Lgtm-Request-Key', decision: 'keep', why: 'the request key header' },
  { file: 'server/agent-thread.ts', text: 'AbortError', decision: 'keep', why: 'the DOM exception name' },
  { file: 'server/work-records.ts', text: 'CreatePost', decision: 'keep', why: 'the procedure name stored with a replay' },
  { file: 'server/work-records.ts', text: 'service:LGTM Studio', decision: 'keep', why: 'the synthetic author identifier' },
  { file: 'tool-output.tsx', text: 'File: ', decision: 'keep', why: 'the prefix the tool puts in an edit preview' },
  { file: 'screens/browser.tsx', decision: 'keep', why: 'iframe sandbox permission tokens', match: /^allow-scripts allow-/ },
  { file: 'screens/service.tsx', decision: 'keep', why: 'example Uniform Resource Locators for address inputs', match: /^https:\/\/(?:ntfy\.example\.com|lgtm\.home\.example)$/ },
  { file: 'lib.tsx', text: '.tabrow, .sidebar, .crumbs, .wf-nav, .view-tabs', decision: 'keep', why: 'a selector for rows that scroll sideways' },
  { file: 'ui.tsx', text: '.tabrow [data-tip]', decision: 'keep', why: 'a selector for tab tooltips' },
  { file: 'screens/git.tsx', decision: 'keep', why: 'the hunk header format of a unified diff', match: /^`@@ / },
  { file: 'screens/workflow.tsx', decision: 'keep', why: 'example test commands in the workflow fixture', match: /^(?:pnpm check|pnpm test --related|> pnpm build|`> \$\{cmd\}`)$/ },
  { file: 'screens/workflow.tsx', decision: 'keep', why: 'a stable end-result statement identifier', match: /^`E\$\{statement\.number\}`$/ },
  { file: 'screens/workflow.tsx', decision: 'keep', why: 'a simulated test failure line', match: /^`  ✕ / },
  { file: 'dialogs.tsx', decision: 'keep', why: 'stop words the switcher ignores when ranking search results', match: /^a an the of on in at / },
  { file: 'dialogs.tsx', within: 'KIND_WORDS', decision: 'keep', why: 'search categories used to rank results' },
  { file: 'editor.tsx', within: 'look', decision: 'keep', why: 'CodeMirror stylesheet values' },
  { file: 'actions.ts', decision: 'keep', why: 'sample sprint and stage identifiers stored in state', match: /^(?:Done|Define|Design)$/ },
  { file: 'define.ts', decision: 'keep', why: 'sample stage identifiers stored in state', match: /^(?:Design|Build|Plan)$/ },
  { file: 'screens/mission.tsx', decision: 'keep', why: 'sample stages used to choose the next view', match: /^(?:Design|Plan)$/ },
  { file: 'screens/mocks.tsx', text: 'Plan', decision: 'keep', why: 'the stage used when advancing the sample project' },
  { file: 'server/agent-records.ts', text: 'Define', decision: 'keep', why: 'the sample stage identifier used for a newly watched project' },
  { file: 'server/work-records.ts', within: 'SERVER_LANES', decision: 'keep', why: 'the lane identifiers that the board uses to sort and move sprints' },
  { file: 'server/work-records.ts', within: 'LANE_COLUMN', decision: 'keep', why: 'the existing board lane identifiers for the server enum' },
  { file: 'server/work-records.ts', within: 'PRIORITY_VALUE', decision: 'keep', why: 'the existing sort and stylesheet identifiers for the server enum' },
  { file: 'server/work-records.ts', text: 'Medium', decision: 'keep', why: 'the default priority identifier for a sprint' },
  { file: 'screens/service.tsx', decision: 'keep', why: 'effort and permission values stored in the sample configuration', match: /^(?:Medium|High|Full access)$/ },
  { file: 'screens/terminal.tsx', within: 'KEYS', decision: 'keep', why: 'the keyboard event keys sent to the terminal' },
  { file: 'screens/terminal.tsx', text: 'btn primary', decision: 'keep', why: 'button stylesheet classes' },
  { file: 'live/terminal.tsx', decision: 'keep', why: 'button stylesheet classes', match: /^btn (?:primary|sm)$/ },
  { file: 'terminal-launch.tsx', text: 'btn sm', decision: 'keep', why: 'the default button stylesheet classes' },
  { file: 'ui.tsx', name: 'sample', decision: 'keep', why: 'example output of the mock review tool' },
  { file: 'screens/start-import.tsx', within: 'LANGUAGE_OF', decision: 'keep', why: 'programming language names, the same in every language' },
  { file: 'screens/import-center/discover-map.tsx', text: 'Unexpected architecture graph', decision: 'keep', why: 'an internal error that discards a stale board; never shown' },
];

/** Attributes and component properties that a person reads or hears. */
const TEXT_ATTRS = new Set([
  'aria-label', 'aria-description', 'aria-roledescription', 'aria-valuetext', 'aria-placeholder',
  'title', 'placeholder', 'alt', 'label', 'data-tip', 'sub', 'hint', 'tip', 'heading', 'caption',
  'description', 'note', 'empty', 'summary', 'message',
]);
/** Object properties that hold a screen text. */
const TEXT_KEYS = new Set([
  'label', 'sub', 'title', 'hint', 'placeholder', 'tip', 'word', 'why', 'note', 'description', 'empty',
  'caption', 'heading', 'summary', 'error', 'message', 'text', 'reason', 'ariaLabel', 'aria-label',
]);
/** Object properties that never hold a screen text. */
const CODE_KEYS = new Set([
  'id', 'key', 'icon', 'tone', 'kind', 'type', 'class', 'className', 'style', 'to', 'href', 'path', 'route',
  'state', 'status', 'role', 'dot', 'lane', 'mode', 'harness', 'machine', 'repo', 'value', 'name',
]);
/** Calls whose string arguments are never screen texts. */
const CODE_CALLS = new Set([
  'cx', 'href', 'go', 'querySelector', 'querySelectorAll', 'getElementById', 'closest', 'matches',
  'addEventListener', 'removeEventListener', 'dispatchEvent', 'matchMedia', 'setAttribute', 'getAttribute',
  'removeAttribute', 'hasAttribute', 'getItem', 'setItem', 'removeItem', 'postMessage', 'getModifierState',
  'add', 'remove', 'toggle', 'contains', 'has', 'get', 'set', 'delete', 'startsWith', 'endsWith', 'split',
  'replace', 'replaceAll', 'padStart', 'padEnd', 'join', 'request', 'busy', 'run', 'persist', 'Icon', 'useMedia',
]);
/** These properties take stylesheet values. */
const CSS_KEYS = new Set(['flex', 'gridTemplateColumns', 'gridTemplateRows', 'width', 'height', 'padding', 'margin', 'border', 'borderBottom', 'borderTop', 'outline']);
/** Elements that sit inside a line of text. */
const INLINE = new Set(['b', 'strong', 'i', 'em', 'span', 'small', 'mark', 's', 'u', 'sub', 'sup', 'abbr', 'q', 'a', 'time', 'code', 'kbd', 'samp']);
/** Elements whose content is a literal, such as a command or an address, and stays in the code. */
const LITERAL_TAGS = new Set(['code', 'kbd', 'samp', 'pre']);
/** A declaration name that says its strings are texts, such as STATE_WORD or leadNoteText. */
const TEXT_NAME = /word|label|text|title|copy|note|message|hint|caption|tip|status|sentence|reason|error|failure|step|heading|summary|placeholder|empty|desc/i;
/** True for an identifier such as STATE_WORD; a quoted key such as '.cm-textfield' is no evidence. */
const textName = (name) => /^[A-Za-z_$][\w$]*$/.test(name || '') && TEXT_NAME.test(name);

// ---- the command line ---------------------------------------------------------------------------

const args = process.argv.slice(2);
const flag = (name) => { const i = args.indexOf(name); if (i < 0) return false; args.splice(i, 1); return true; };
const option = (name) => { const i = args.indexOf(name); if (i < 0) return undefined; const v = args[i + 1]; args.splice(i, 2); return v; };
const dryRun = flag('--dry-run');
const verify = flag('--verify');
const baseGiven = option('--base');
const reportPath = option('--report');
if (args.some((a) => a.startsWith('--'))) fail(`Unknown option ${args.find((a) => a.startsWith('--'))}.`);
if (baseGiven && !verify && !dryRun) fail('--base reads the files from a revision, so it needs --verify or --dry-run.');

function fail(message) { console.error(`texts-extract: ${message}`); process.exit(2); }

/** A target: a file under src/, with an optional range of top-level declarations. */
function parseTarget(arg) {
  const [path, range] = arg.split('#');
  const abs = resolve(process.cwd(), path);
  const file = existsSync(abs) ? abs : resolve(ROOT, path);
  if (!file.startsWith(SRC + '/')) fail(`${arg} is not under src/client/ui/src/.`);
  if (!existsSync(file)) fail(`${arg} does not exist.`);
  let from, to;
  if (range) { [from, to] = range.split('..'); if (!from || !to) fail(`${arg}: write the range as file#first..last.`); }
  return { file, rel: relative(SRC, file), from, to };
}

// Git gets no input: the sandbox of Codex refuses the shutdown(2) of a pipe for it (issue 2716).
const GIT_STDIO = ['ignore', 'pipe', 'inherit'];

function allTargets() {
  const out = execFileSync('git', ['ls-files', '--', 'src'], { cwd: FRONTEND, encoding: 'utf8', stdio: GIT_STDIO });
  return out.split('\n').filter((f) => /\.(ts|tsx)$/.test(f) && !f.endsWith('.d.ts'))
    .map((f) => join(FRONTEND, f)).filter((f) => existsSync(f))
    .map((file) => ({ file, rel: relative(SRC, file) }));
}
const excludedReason = (rel) => EXCLUDED.find(([p]) => (p.endsWith('/') ? rel.startsWith(p) : rel === p))?.[1];

const explicit = args.length > 0;
const targets = (explicit ? args.map(parseTarget) : allTargets()).sort((a, b) => a.rel.localeCompare(b.rel));
const skippedFiles = [];
const work = targets.filter((tg) => { const why = excludedReason(tg.rel); if (why) skippedFiles.push([tg.rel, why]); return !why; });

// ---- the compiler -------------------------------------------------------------------------------

const requireTs = createRequire(join(FRONTEND, 'package.json'));
const load = (spec) => import(pathToFileURL(requireTs.resolve(spec)).href);
const { API } = await load('typescript/unstable/sync');
const { SyntaxKind: K } = await load('typescript/unstable/ast');
const { serverFS } = await load('typescript/unstable/fs');
const { TypeFlags: F } = await load('typescript/unstable/sync');

/** The base revision of each file in --verify, which the compiler reads instead of the disk. */
const overrides = new Map();
if (baseGiven) {
  for (const tg of work) {
    const path = relative(ROOT, tg.file);
    try { overrides.set(tg.file, execFileSync('git', ['show', `${baseGiven}:${path}`], { cwd: ROOT, encoding: 'utf8', maxBuffer: 1 << 26, stdio: GIT_STDIO })); }
    catch { fail(`${path} is not in revision ${baseGiven}.`); }
  }
}
const useOS = serverFS.useOS;
const api = new API({
  cwd: FRONTEND,
  fs: {
    directoryExists: useOS, fileExists: useOS, getAccessibleEntries: useOS, realpath: useOS, stat: useOS,
    writeFile: serverFS.noop, removeFile: serverFS.noop,
    readFile: (f) => (overrides.has(f) ? overrides.get(f) : useOS),
  },
});
const config = join(FRONTEND, 'tsconfig.json');
const project = api.createSnapshot({ openProjects: [config] }).getConfiguredProject(config);
const checker = project.checker;

// ---- the catalog --------------------------------------------------------------------------------

const catalog = existsSync(CATALOG) ? JSON.parse(readFileSync(CATALOG, 'utf8')) : {};
const catalogBefore = JSON.stringify(catalog);
const catalogOnDisk = structuredClone(catalog);
/** Keys given out in this run, so two new texts never share a key by accident. */
const taken = new Set(Object.keys(catalog));
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
function sortKeys(object) { return Object.fromEntries(Object.entries(object).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))); }

/**
 * The key of a text. An existing key with the same text in the same scope is reused. Otherwise the
 * proposed key is used, with a number added when it already holds another text.
 */
function keyFor(proposed, value) {
  const scope = proposed.slice(0, proposed.lastIndexOf('.') + 1);
  if (taken.has(proposed) && same(catalog[proposed], value)) return proposed;
  for (const k of taken) if (k.startsWith(scope) && k.slice(scope.length).indexOf('.') < 0 && same(catalog[k], value)) return k;
  let key = proposed;
  for (let n = 2; taken.has(key); n++) key = `${proposed}_${n}`;
  taken.add(key);
  catalog[key] = value;
  return key;
}

const snake = (name) => name.replace(/([a-z0-9])([A-Z])/g, '$1_$2').replace(/[^A-Za-z0-9]+/g, '_').replace(/^_+|_+$/g, '').toLowerCase();
function slug(text) {
  const words = text.replace(/<\/?\w+>/g, ' ').replace(/\{(\w+)\}/g, ' $1 ').toLowerCase().match(/[a-z0-9]+/g) || [];
  const once = words.filter((w, i) => w !== words[i - 1]);
  return once.slice(0, 6).join('_').slice(0, 48).replace(/_+$/, '') || 'text';
}
const area = (rel) => rel.replace(/\.(tsx?)$/, '').replace(/^screens\//, '').split('/').map(snake).join('.');

// ---- the shape of a string ----------------------------------------------------------------------

/**
 * What a string looks like, for the strings whose position does not say whether they are texts.
 * sentence and phrase are texts; word and title (a capitalised word, or a name in title case) are
 * texts only with other evidence; lower is a lower-case phrase; ident, code, path and none are not texts.
 */
function shape(s) {
  const x = s.trim();
  if (!/\p{L}/u.test(x)) return 'none';
  const spaced = /\s/.test(x);
  if (!spaced && /^(https?:|\/|\.\.?\/|~\/|#)/.test(x)) return 'path';
  if (!spaced && /\//.test(x) && !/\p{Lu}/u.test(x)) return 'path';
  if (!spaced && !/\p{Ll}/u.test(x) && /[\d_.\-]/.test(x)) return 'code';
  if (!spaced && /^[a-z][a-z0-9]*([-_.:][a-z0-9]+)*$/.test(x)) return 'ident';
  if (!spaced && /^[a-z]+[A-Z][A-Za-z0-9]*$/.test(x)) return 'ident';
  if (spaced && /[.!?…:]["”’')]?$/.test(x)) return 'sentence';
  if (/…$/.test(x)) return 'phrase';
  const words = x.split(/\s+/);
  if (words.length > 1 && /^\p{Lu}/u.test(x) && words.slice(1).some((w) => /^\p{Ll}+[,;]?$/u.test(w))) return 'phrase';
  if (words.length > 1 && /^\p{Lu}/u.test(x)) return 'title';
  if (words.length === 1 && /^\p{Lu}\p{Ll}/u.test(x)) return 'word';
  if (words.length === 1 && /^\p{Lu}+$/u.test(x)) return 'code';
  if (words.length > 1) return 'lower';
  return 'ident';
}
const TEXT_SHAPES = new Set(['sentence', 'phrase']);
const HINTED_SHAPES = new Set(['word', 'title']);
const CODE_SHAPES = new Set(['ident', 'code', 'path', 'none']);

// ---- the report ---------------------------------------------------------------------------------

/** One line of the report: the strings the script did not convert, and why. */
const report = [];
/** Strings that the script leaves in the code because they are not texts; counted, listed in the TSV file. */
const kept = [];
const stats = new Map(); // file -> { sites, entries }
/** Every catalog key that a converted text uses; one key may serve several texts of one scope. */
const usedKeys = new Set();
const statOf = (rel) => { if (!stats.has(rel)) stats.set(rel, { sites: 0, entries: 0 }); return stats.get(rel); };

// ---- one file -----------------------------------------------------------------------------------

const SEM_JSX = 'jsx';
const SEM_TEMPLATE = 'template';
const plans = [];

for (const tg of work) {
  try { plans.push(planFile(tg)); }
  catch (error) {
    if (process.env.TEXTS_EXTRACT_DEBUG) throw error;
    // One file that the script cannot read must not stop the others. Its texts stay where they are.
    report.push({ file: tg.rel, line: 0, text: '', reason: `the script failed on this file: ${error.message}`, kind: 'error' });
    stats.delete(tg.rel);
  }
}

function planFile(tg) {
  const sf = project.program.getSourceFile(tg.file);
  if (!sf) fail(`${tg.rel} is not part of the website's program.`);
  const text = sf.text;
  const lineStarts = [0]; for (let i = 0; i < text.length; i++) if (text.charCodeAt(i) === 10) lineStarts.push(i + 1);
  const line = (pos) => { let lo = 0, hi = lineStarts.length - 1; while (lo < hi) { const mid = (lo + hi + 1) >> 1; if (lineStarts[mid] <= pos) lo = mid; else hi = mid - 1; } return lo + 1; };
  const edits = [];
  const moves = [];
  const fileArea = area(tg.rel);
  const protocolNames = new Set(PROTOCOL.filter((p) => p.file === tg.rel).flatMap((p) => p.names));
  const decisions = DECISIONS.filter((d) => d.file === tg.rel);

  const start = (n) => (n.kind === K.JsxText ? n.pos : n.getStart(sf));
  const src = (n) => text.slice(start(n), n.end);
  const strip = (n) => { while (n && (n.kind === K.ParenthesizedExpression || n.kind === K.NonNullExpression)) n = n.expression; return n; };
  const isStr = (n) => n && (n.kind === K.StringLiteral || n.kind === K.NoSubstitutionTemplateLiteral);
  const say = (n, s, reason, kind = 'unsure') => report.push({ file: tg.rel, line: line(start(n)), text: s, reason, kind });
  const keep = (n, s, reason) => kept.push({ file: tg.rel, line: line(start(n)), text: s, reason });

  // The local name of the helper. A file that already imports it keeps its name; a file that binds t itself uses tx.
  const helperImport = sf.statements.find((st) => st.kind === K.ImportDeclaration && /(^|\/)texts(\/index(\.ts)?)?$/.test(st.moduleSpecifier.text));
  // A binding named t matters only when its scope holds words that the script may convert.
  let ownT = false;
  (function names(x) {
    const named = ((x.kind === K.VariableDeclaration || x.kind === K.Parameter || x.kind === K.BindingElement) && x.name?.kind === K.Identifier && x.name.text === 't') || ((x.kind === K.FunctionDeclaration || x.kind === K.ClassDeclaration) && x.name?.text === 't');
    if (named) {
      let scope = x.parent;
      while (scope && ![K.Block, K.SourceFile, K.ArrowFunction, K.FunctionExpression, K.FunctionDeclaration, K.MethodDeclaration, K.CaseClause, K.ModuleBlock].includes(scope.kind)) scope = scope.parent;
      if (x.kind === K.FunctionDeclaration || x.kind === K.ClassDeclaration) scope = x.parent;
      (function words(y) { if (ownT) return; if ((y.kind === K.JsxText && /\p{L}/u.test(cook(text.slice(y.pos, y.end)))) || ((isStr(y) || y.kind === K.TemplateHead) && !CODE_SHAPES.has(shape(y.text)))) ownT = true; else y.forEachChild(words); })(scope || sf);
    }
    x.forEachChild(names);
  })(sf);
  const fromImport = helperImport?.importClause?.namedBindings?.elements?.find((e) => (e.propertyName || e.name).text === 't')?.name.text;
  // An import named t, such as `tags as t`, covers the whole file.
  if (sf.statements.some((st) => st.kind === K.ImportDeclaration && st !== helperImport && importNames(st).includes('t'))) ownT = true;
  const callName = fromImport || (ownT ? 'tx' : 't');

  // Names compared with another value. A text they hold may be a sentence that the server sends.
  const compared = new Set();
  (function scan(n) {
    if (n.kind === K.BinaryExpression && isEquality(n.operatorToken.kind)) for (const side of [n.left, n.right]) { const s = strip(side); if (s.kind === K.Identifier) compared.add(s.text); }
    if (n.kind === K.CallExpression && n.expression.kind === K.PropertyAccessExpression && ['includes', 'indexOf'].includes(n.expression.name.text)) {
      let r = strip(n.expression.expression); while (r && (r.kind === K.ElementAccessExpression || r.kind === K.PropertyAccessExpression)) r = strip(r.expression);
      if (r?.kind === K.Identifier) compared.add(r.text);
      for (const a of n.arguments) if (strip(a).kind === K.Identifier) compared.add(strip(a).text);
    }
    n.forEachChild(scan);
  })(sf);

  // The top-level statements in the range of the target.
  const statements = [...sf.statements];
  let first = 0, last = statements.length - 1;
  if (tg.from) {
    const named = (s, name) => declaredNames(s).includes(name);
    first = statements.findIndex((s) => named(s, tg.from)); last = statements.findIndex((s) => named(s, tg.to));
    if (first < 0 || last < 0 || last < first) fail(`${tg.rel}: no declarations ${tg.from} to ${tg.to}.`);
  }

  // ---- positions ----

  function visit(n) {
    if (!n) return;
    if (keepByDecision(n)) return;
    switch (n.kind) {
      case K.ImportDeclaration: case K.ExportDeclaration: case K.ImportEqualsDeclaration:
      case K.TypeAliasDeclaration: case K.InterfaceDeclaration: case K.EnumDeclaration:
        return;
      case K.JsxElement: case K.JsxSelfClosingElement: case K.JsxFragment:
        return visitJsx(n);
      case K.StringLiteral: case K.NoSubstitutionTemplateLiteral: case K.TemplateExpression:
        return unsureText(n);
      case K.TaggedTemplateExpression: case K.RegularExpressionLiteral:
        return;
      case K.BinaryExpression: {
        const op = n.operatorToken.kind;
        if (isEquality(op)) { compare(n.left); compare(n.right); return; }
        if (op === K.PlusToken && isConcat(n)) return unsureText(n);
        break;
      }
      case K.CaseClause: compare(n.expression); n.statements.forEach(visit); return;
      case K.ElementAccessExpression: visit(n.expression); nonText(n.argumentExpression); return;
      case K.CallExpression: {
        const callee = calleeName(n);
        if (callee === callName) return;
        if (n.expression.kind === K.PropertyAccessExpression && strip(n.expression.expression).kind === K.Identifier && strip(n.expression.expression).text === 'console') {
          for (const a of n.arguments) if (isStr(a)) keep(a, a.text, 'log line'); return;
        }
        if (callee === 'plural') return textExpr(n);
        if (callee === 'includes' || callee === 'indexOf') { visit(n.expression); n.arguments.forEach(compare); return; }
        if (CODE_CALLS.has(callee)) { visit(n.expression); n.arguments.forEach(nonText); return; }
        break;
      }
      case K.NewExpression: {
        if (/Error$/.test(calleeName(n))) { for (const a of n.arguments || []) errorText(a); return; }
        break;
      }
      case K.PropertyAssignment: {
        const key = propName(n.name);
        if (n.name.kind === K.ComputedPropertyName) visit(n.name.expression);
        if (TEXT_KEYS.has(key)) return textExpr(n.initializer);
        if (CODE_KEYS.has(key) || CSS_KEYS.has(key)) return nonText(n.initializer);
        return visit(n.initializer);
      }
      case K.VariableDeclaration: {
        const name = n.name.kind === K.Identifier ? n.name.text : '';
        if (protocolNames.has(name)) return protocol(n.initializer);
        const init = strip(n.initializer);
        if (init && (init.kind === K.ObjectLiteralExpression || init.kind === K.ArrayLiteralExpression) && stringGroup(init, name)) return;
        return visit(n.initializer);
      }
      case K.ObjectLiteralExpression: case K.ArrayLiteralExpression:
        if (stringGroup(n, declName(n))) return;
        break;
      default:
        if (n.kind >= K.FirstTypeNode && n.kind <= K.LastTypeNode) return;
    }
    n.forEachChild(child => { visit(child); });
  }

  /** A position whose strings are never texts. Functions and elements inside it are still visited. */
  function nonText(n) {
    if (!n) return;
    const s = strip(n);
    if (isStr(s)) return keep(s, s.text, 'not a text by position');
    if (s.kind === K.TemplateExpression) return keep(s, src(s), 'not a text by position');
    if (s.kind === K.ConditionalExpression) { visit(s.condition); nonText(s.whenTrue); nonText(s.whenFalse); return; }
    if (s.kind === K.BinaryExpression && !isEquality(s.operatorToken.kind)) { nonText(s.left); nonText(s.right); return; }
    if (s.kind === K.AsExpression) return nonText(s.expression);
    if (s.kind === K.JsxExpression) return nonText(s.expression);
    visit(s);
  }

  /** An operand of a comparison. A sentence there is a sentence that some other value is checked against. */
  function compare(n) {
    const s = strip(n);
    if (keepByDecision(s)) return;
    if (isStr(s)) { if (TEXT_SHAPES.has(shape(s.text))) say(s, s.text, 'compared with another value; it may be a sentence that the server sends'); else keep(s, s.text, 'compared value'); return; }
    visit(n);
  }

  function errorText(n) {
    const s = strip(n);
    if (keepByDecision(s)) return;
    if (isStr(s) || s.kind === K.TemplateExpression) { const v = isStr(s) ? s.text : src(s); if (!CODE_SHAPES.has(shape(literalOf(s)))) say(s, v, 'error message; it reaches a screen only if a caller shows it'); else keep(s, v, 'error code'); return; }
    visit(n);
  }

  function protocol(n) {
    (function walk(x) {
      if (isStr(x)) say(x, x.text, 'server sentence: the website compares it with what the server sends', 'protocol');
      else if (x.kind === K.CallExpression && calleeName(x) === callName && isStr(x.arguments[0])) {
        const value = catalog[x.arguments[0].text];
        if (typeof value === 'string') say(x, value, 'server sentence: the website compares it with what the server sends', 'protocol');
      } else x.forEachChild(walk);
    })(n);
  }

  /** Strings whose position does not say whether they are texts: their shape and their name decide. */
  function unsureText(n) {
    const lit = literalOf(n);
    const sh = shape(lit);
    const name = declName(n);
    const decision = decide(n, name)?.decision;
    if (!isStr(n) && decision !== 'move') {
      const parts = templatePieces(n);
      if (parts.ok && !hasLetters(parts.list)) return keep(n, src(n), 'values joined by spacing or punctuation');
    }
    if (CODE_SHAPES.has(sh) && decision !== 'move') return keep(n, isStr(n) ? n.text : src(n), `not a text by shape (${sh})`);
    if (name && compared.has(name) && decision !== 'move' && isDirectInit(n)) return say(n, isStr(n) ? n.text : src(n), 'compared with another value; it may be a sentence that the server sends');
    if (decision === 'move' || TEXT_SHAPES.has(sh) || (HINTED_SHAPES.has(sh) && textName(name))) return textExpr(n, { decided: true });
    say(n, isStr(n) ? n.text : src(n), {
      word: 'a capitalised word outside a text position', title: 'a name in title case outside a text position', lower: 'lower-case words outside a text position',
    }[sh] || `unsure (${sh})`);
  }

  function decide(n, name) {
    const s = isStr(n) ? n.text : src(n);
    return decisions.find((d) =>
      (!d.within || snake(d.within) === scopeName(n)) &&
      (!d.name || d.name === name) &&
      (d.text === undefined || d.text === s) &&
      (!d.match || d.match.test(s)),
    );
  }
  const isDirectInit = (n) => { const p = n.parent; return p && p.kind === K.VariableDeclaration && strip(p.initializer) === n; };
  function keepByDecision(n) {
    if (!isStr(n) && n.kind !== K.TemplateExpression && n.kind !== K.BinaryExpression) return false;
    const d = decide(n, declName(n));
    if (d?.decision !== 'keep') return false;
    keep(n, isStr(n) ? n.text : src(n), d.why);
    return true;
  }

  /** An object of strings, such as a map from a state to its word, or an array of strings. */
  function stringGroup(node, name) {
    const entries = [];
    if (node.kind === K.ObjectLiteralExpression) {
      if (node.properties.length < 2) return false;
      for (const p of node.properties) {
        // An object with a property named like `label` or `icon` is a record, not a map of texts.
        if (p.kind !== K.PropertyAssignment || (p.name.kind !== K.ComputedPropertyName &&
            (TEXT_KEYS.has(propName(p.name)) || CODE_KEYS.has(propName(p.name)) || CSS_KEYS.has(propName(p.name))))) return false;
        const init = strip(p.initializer);
        if (isStr(init)) entries.push({ node: init, member: propName(p.name), prop: p });
        else if (init.kind === K.ArrayLiteralExpression && init.elements.length > 0 && init.elements.every((e) => isStr(e))) init.elements.forEach((e) => entries.push({ node: e, member: propName(p.name), prop: p, tuple: true }));
        else return false;
      }
    } else {
      if (node.elements.length < 1 || !node.elements.every((e) => isStr(e))) return false;
      node.elements.forEach((e) => entries.push({ node: e, member: null }));
    }
    for (const p of node.properties || []) if (p.name.kind === K.ComputedPropertyName) visit(p.name.expression);
    const shapes = entries.map((e) => shape(e.node.text));
    const hinted = textName(name);
    const evidence = shapes.some((s) => TEXT_SHAPES.has(s)) && !shapes.some((s) => s === 'ident' || s === 'lower');
    const scope = groupScope(node, name);
    const perMember = new Map();
    entries.forEach((e) => { if (e.member) perMember.set(e.member, (perMember.get(e.member) || 0) + 1); });
    entries.forEach((e, i) => {
      const s = shapes[i];
      if (keepByDecision(e.node)) return;
      const decision = decide(e.node, null)?.decision;
      if (CODE_SHAPES.has(s) && decision !== 'move') return keep(e.node, e.node.text, `not a text by shape (${s})`);
      const textual = decision === 'move' || TEXT_SHAPES.has(s) || (HINTED_SHAPES.has(s) && (hinted || evidence));
      if (!textual) return say(e.node, e.node.text, s === 'lower' ? 'lower-case words in a group of strings' : 'a capitalised word in a group of strings without other texts');
      const purpose = e.member ? snake(e.member) + (perMember.get(e.member) > 1 ? '_' + slug(e.node.text) : '') : slug(e.node.text);
      message({ pieces: [{ k: 'text', s: e.node.text }], from: e.node, to: e.node, sem: SEM_TEMPLATE, keyBase: `${scope}.${purpose}`, site: e.node });
    });
    return true;
  }

  // ---- texts in a text position ----

  /** An expression whose value is shown as text. */
  function textExpr(n, opts = {}) {
    if (!n) return;
    const s = strip(n);
    if (keepByDecision(s)) return;
    switch (s.kind) {
      case K.StringLiteral: case K.NoSubstitutionTemplateLiteral: {
        if (s.text === '') return;
        const sh = shape(s.text);
        if (!opts.decided && sh === 'none') return keep(s, s.text, 'no letters');
        if (!opts.decided && (sh === 'code' || sh === 'path')) return say(s, s.text, `a ${sh} in a text position`);
        if (s.parent?.kind === K.JsxAttribute && /&/.test(s.text)) return say(s, s.text, 'an attribute with an HTML entity');
        if (s.parent?.kind === K.AsExpression) return say(s, s.text, 'a text under a type assertion');
        return message({ pieces: [{ k: 'text', s: s.kind === K.StringLiteral && s.parent?.kind === K.JsxAttribute ? text.slice(s.getStart(sf) + 1, s.end - 1) : s.text }], from: s, to: s, sem: SEM_TEMPLATE, jsxAttr: s.parent?.kind === K.JsxAttribute, site: s });
      }
      case K.TemplateExpression: case K.BinaryExpression: {
        if (s.kind === K.BinaryExpression) {
          const op = s.operatorToken.kind;
          if (op === K.AmpersandAmpersandToken) { visit(s.left); return textExpr(s.right, opts); }
          if (op === K.BarBarToken || op === K.QuestionQuestionToken) { textExpr(s.left, opts); return textExpr(s.right, opts); }
          if (op !== K.PlusToken || !isConcat(s)) return visit(s);
        }
        const pieces = templatePieces(s);
        if (!pieces.ok) return say(s, src(s), pieces.reason);
        if (!hasLetters(pieces.list) && !opts.decided) return keep(s, src(s), 'no letters');
        return message({ pieces: pieces.list, from: s, to: s, sem: SEM_TEMPLATE, site: s });
      }
      case K.ConditionalExpression: visit(s.condition); textExpr(s.whenTrue, opts); textExpr(s.whenFalse, opts); return;
      case K.CallExpression: {
        if (calleeName(s) === 'plural') {
          const p = pluralCall(s, SEM_TEMPLATE);
          if (!p.ok) return say(s, src(s), p.reason);
          return message({ pieces: [p.piece], from: s, to: s, sem: SEM_TEMPLATE, site: s });
        }
        return visit(s);
      }
      case K.JsxElement: case K.JsxSelfClosingElement: case K.JsxFragment: return visitJsx(s);
      default: return visit(s);
    }
  }

  /** The pieces of a template literal or a string concatenation, with template semantics. */
  function templatePieces(n) {
    const list = [];
    const add = (x) => {
      const s = strip(x);
      if (isStr(s)) { list.push({ k: 'text', s: s.text }); return true; }
      if (s.kind === K.TemplateExpression) {
        list.push({ k: 'text', s: s.head.text });
        for (const span of s.templateSpans) { if (!add(span.expression)) return false; list.push({ k: 'text', s: span.literal.text }); }
        return true;
      }
      if (s.kind === K.BinaryExpression && s.operatorToken.kind === K.PlusToken && isConcat(s)) return add(s.left) && add(s.right);
      if (s.kind === K.CallExpression && calleeName(s) === 'plural') { const p = pluralCall(s, SEM_TEMPLATE); if (!p.ok) return fail2(p.reason); list.push(p.piece); return true; }
      if (s.kind === K.ConditionalExpression || (s.kind === K.BinaryExpression && [K.BarBarToken, K.QuestionQuestionToken, K.AmpersandAmpersandToken].includes(s.operatorToken.kind))) {
        if (!containsString(s)) { list.push(valPiece(s, SEM_TEMPLATE)); return true; }
        const c = condPiece(s, SEM_TEMPLATE); if (!c.ok) return fail2(c.reason); list.push(c.piece); return true;
      }
      if (containsJsx(s)) return fail2('an element inside a template');
      list.push(valPiece(s, SEM_TEMPLATE));
      return true;
    };
    let why = 'a piece that the script cannot read';
    const fail2 = (r) => { why = r; return false; };
    if (n.kind === K.BinaryExpression) {
      const ops = concatOperands(n);
      if (!isStr(strip(ops[0])) && !isStr(strip(ops[1])) && strip(ops[0]).kind !== K.TemplateExpression && strip(ops[1]).kind !== K.TemplateExpression) return { ok: false, reason: 'a concatenation that starts with values, which may add numbers' };
    }
    return add(n) ? { ok: true, list: merge(list) } : { ok: false, reason: why };
  }

  /** `plural(n, 'one', 'many')` from lib: the number, a space and the word in its form. */
  function pluralCall(n, sem) {
    const [count, one, many] = n.arguments;
    if (!count || !isStr(strip(one)) || (many && !isStr(strip(many)))) return { ok: false, reason: 'a plural whose word is not written in the call' };
    const word1 = strip(one).text, word2 = many ? strip(many).text : word1 + 's';
    const value = valPiece(count, SEM_TEMPLATE);
    void sem;
    return { ok: true, piece: { k: 'plural', count: value.code, node: n, a: [{ k: 'count' }, { k: 'text', s: ' ' + word1 }], b: [{ k: 'count' }, { k: 'text', s: ' ' + word2 }] } };
  }

  /** A conditional piece of a text: `c ? a : b`, `a && b`, `a || b` or `a ?? b`, or a plural `n === 1 ? a : b`. */
  function condPiece(n, sem) {
    const s = strip(n);
    if (s.kind === K.ConditionalExpression) {
      const a = branchPieces(s.whenTrue, sem), b = branchPieces(s.whenFalse, sem);
      if (!a || !b) return { ok: false, reason: 'a conditional piece with a branch that the script cannot read' };
      const c = strip(s.condition);
      if (c.kind === K.BinaryExpression && [K.EqualsEqualsEqualsToken, K.ExclamationEqualsEqualsToken].includes(c.operatorToken.kind)) {
        const [x, one] = strip(c.right).kind === K.NumericLiteral ? [c.left, strip(c.right)] : [c.right, strip(c.left)];
        if (one.kind === K.NumericLiteral && one.text === '1' && isNumber(x)) {
          const eq = c.operatorToken.kind === K.EqualsEqualsEqualsToken;
          const count = src(strip(x));
          const mark = (list) => list.map((p) => (p.k === 'val' && p.code === count ? { k: 'count' } : p));
          return { ok: true, piece: { k: 'plural', count, node: s, a: mark(eq ? a : b), b: mark(eq ? b : a) } };
        }
      }
      return { ok: true, piece: { k: 'cond', test: src(s.condition), testNode: s.condition, a, b } };
    }
    const op = s.operatorToken.kind;
    if (op === K.AmpersandAmpersandToken) {
      if (sem !== SEM_JSX) return { ok: false, reason: 'a piece `a && b` inside a template, which shows false as text' };
      if (!rendersNothingWhenFalsy(s.left)) return { ok: false, reason: 'a piece `a && b` whose falsy value JSX shows, such as 0 or an empty string' };
      const a = branchPieces(s.right, sem);
      if (!a) return { ok: false, reason: 'a conditional piece with a branch that the script cannot read' };
      return { ok: true, piece: { k: 'cond', test: src(s.left), testNode: s.left, a, b: [] } };
    }
    if (!isPure(s.left)) return { ok: false, reason: 'a fallback `a || b` whose first value is not a plain name' };
    const b = branchPieces(s.right, sem);
    if (!b) return { ok: false, reason: 'a conditional piece with a branch that the script cannot read' };
    const test = op === K.QuestionQuestionToken ? `${src(s.left)} != null` : src(s.left);
    return { ok: true, piece: { k: 'cond', test, testNode: s.left, a: [valPiece(s.left, sem)], b } };
  }

  /** The pieces of one branch of a conditional piece, or null when it holds something else. */
  function branchPieces(n, sem) {
    const s = strip(n);
    if (!s) return [];
    if (s.kind === K.NullKeyword || s.kind === K.FalseKeyword || (s.kind === K.Identifier && s.text === 'undefined')) return [];
    if (isStr(s)) return s.text === '' ? [] : [{ k: 'text', s: s.text }];
    if (s.kind === K.TemplateExpression || (s.kind === K.BinaryExpression && s.operatorToken.kind === K.PlusToken && isConcat(s))) { const p = templatePieces(s); return p.ok ? p.list : null; }
    if (s.kind === K.JsxFragment) return inlineChildren(s.children);
    if (s.kind === K.JsxElement || s.kind === K.JsxSelfClosingElement) { const p = inlineElement(s); return p ? [p] : null; }
    if (s.kind === K.ConditionalExpression || s.kind === K.BinaryExpression && [K.BarBarToken, K.QuestionQuestionToken, K.AmpersandAmpersandToken].includes(s.operatorToken.kind)) return containsString(s) || containsJsx(s) ? null : [valPiece(s, sem)];
    if (containsJsx(s) || (s.kind === K.CallExpression && calleeName(s) === callName)) return null;
    return [valPiece(s, sem)];
  }

  /** A value of a text. A template turns any value into a string, so a value that may not be a string or a number is wrapped in String(). */
  function valPiece(n, sem) {
    const s = strip(n);
    let code = src(s);
    if (sem === SEM_TEMPLATE && !isStringOrNumber(s)) code = `String(${code})`;
    return { k: 'val', code, node: s };
  }

  // ---- JSX ----

  function visitJsx(n) {
    if (n.kind === K.JsxElement && isLiteralElement(n.openingElement)) {
      attributes(n.openingElement);
      for (const c of n.children) { if (c.kind === K.JsxText) { if (cook(text.slice(c.pos, c.end))) keep(c, cook(text.slice(c.pos, c.end)), 'a literal in monospace'); } else if (c.kind === K.JsxExpression) visit(c.expression); else visitJsx(c); }
      return;
    }
    if (n.kind === K.JsxElement) { attributes(n.openingElement); children(n.children); return; }
    if (n.kind === K.JsxSelfClosingElement) { attributes(n); return; }
    children(n.children);
  }

  function attributes(opening) {
    for (const a of opening.attributes.properties) {
      if (a.kind === K.JsxSpreadAttribute) { visit(a.expression); continue; }
      const name = a.name.kind === K.JsxNamespacedName ? `${a.name.namespace.text}:${a.name.name.text}` : a.name.text;
      if (!a.initializer) continue;
      const value = a.initializer.kind === K.JsxExpression ? a.initializer.expression : a.initializer;
      if (TEXT_ATTRS.has(name)) textExpr(value); else nonText(value);
    }
  }

  /** One child of an element, as a piece of a line of text, or a block that ends the line. */
  function item(c) {
    if (c.kind === K.JsxText) {
      const raw = text.slice(c.pos, c.end);
      const cooked = cook(raw);
      if (cooked === '') return { type: 'ws', node: c };
      if (/[&\t  -​　]/.test(raw)) return { type: 'bad', node: c, reason: 'JSX text with an HTML entity, a tab or an unusual space' };
      return { type: 'text', node: c, pieces: [{ k: 'text', s: cooked }] };
    }
    if (c.kind === K.JsxExpression) {
      const e = c.expression && strip(c.expression);
      if (!e) return { type: 'block', node: c };
      if (isStr(e)) return { type: 'expr', node: c, expr: e, pieces: e.text === '' ? [] : [{ k: 'text', s: e.text }] };
      if (e.kind === K.TemplateExpression || (e.kind === K.BinaryExpression && e.operatorToken.kind === K.PlusToken && isConcat(e))) {
        const p = templatePieces(e); return p.ok ? { type: 'expr', node: c, expr: e, pieces: p.list } : { type: 'bad', node: c, reason: p.reason };
      }
      if (e.kind === K.CallExpression && calleeName(e) === 'plural') { const p = pluralCall(e, SEM_JSX); return p.ok ? { type: 'expr', node: c, expr: e, pieces: [p.piece] } : { type: 'bad', node: c, reason: p.reason }; }
      if (e.kind === K.CallExpression && calleeName(e) === callName) return { type: 'block', node: c };
      if (e.kind === K.ConditionalExpression || (e.kind === K.BinaryExpression && [K.BarBarToken, K.QuestionQuestionToken, K.AmpersandAmpersandToken].includes(e.operatorToken.kind))) {
        if (!containsString(e) && !containsJsx(e)) return { type: 'expr', node: c, expr: e, pieces: [valPiece(e, SEM_JSX)] };
        const p = condPiece(e, SEM_JSX);
        return p.ok ? { type: 'expr', node: c, expr: e, pieces: [p.piece], cond: true } : { type: 'block', node: c, expr: e };
      }
      if (containsJsx(e)) return { type: 'block', node: c, expr: e };
      return { type: 'expr', node: c, expr: e, pieces: [valPiece(e, SEM_JSX)] };
    }
    const p = inlineElement(c);
    return p ? { type: 'inline', node: c, pieces: [p] } : { type: 'block', node: c };
  }

  /** An inline element as a piece: a tag around words of the text, or a whole value such as an address. */
  function inlineElement(n) {
    if (n.kind === K.JsxFragment) return null;
    const opening = n.kind === K.JsxElement ? n.openingElement : n;
    const tag = opening.tagName.kind === K.Identifier ? opening.tagName.text : '';
    if (!INLINE.has(tag)) return null;
    if (n.kind === K.JsxSelfClosingElement) return { k: 'slot', code: src(n), node: n, name: tag };
    const literal = isLiteralElement(opening);
    const inner = inlineChildren(n.children);
    if (!inner) return null;
    if (literal || !hasLetters(inner)) {
      const only = inner.length === 1 && inner[0].k === 'val' ? inner[0].node : null;
      return { k: 'slot', code: src(n), node: n, name: only ? nameOf(only) : literal ? 'code' : tag };
    }
    if (inner.some((p) => p.k === 'cond' || p.k === 'plural')) return null;
    return { k: 'tag', tag, open: src(opening), close: `</${tag}>`, pieces: inner, node: n };
  }

  /** The children of an inline element or a fragment as pieces, or null when one is a block. */
  function inlineChildren(list) {
    const out = [];
    for (const c of list) {
      const it = item(c);
      if (it.type === 'ws') continue;
      if (it.type === 'block' || it.type === 'bad') return null;
      out.push(...it.pieces);
    }
    return merge(out);
  }

  function children(list) {
    const items = list.map(item);
    const runs = [];
    let run = [];
    for (const it of items) {
      if (it.type === 'block' || it.type === 'bad') { if (run.length) runs.push(run); runs.push(it); run = []; }
      else run.push(it);
    }
    if (run.length) runs.push(run);
    // A sentence that a component splits in two cannot be converted in halves.
    const split = new Set();
    runs.forEach((r, i) => {
      if (!Array.isArray(r) && r.type === 'block' && Array.isArray(runs[i - 1]) && Array.isArray(runs[i + 1])) {
        const before = lastText(runs[i - 1]), after = firstText(runs[i + 1]);
        if (/\p{L}/u.test(before) && /\p{L}/u.test(after) && /\s$/.test(before) && /^\s*[\p{Ll},.;:)]/u.test(after)) { split.add(runs[i - 1]); split.add(runs[i + 1]); }
      }
    });
    for (const r of runs) {
      if (!Array.isArray(r)) {
        if (r.type === 'bad') say(r.node, src(r.node), r.reason);
        else if (r.expr) textExpr(r.expr);
        else if (r.node.kind !== K.JsxExpression) visitJsx(r.node);
        continue;
      }
      if (split.has(r)) { say(r.find((x) => x.type !== 'ws').node, r.map((x) => src(x.node)).join(''), 'a sentence split around a component'); continue; }
      lineRun(r);
    }
  }

  /** One line of children between blocks. */
  function lineRun(r) {
    let a = 0, b = r.length - 1;
    while (a <= b && r[a].type === 'ws') a++;
    while (b >= a && r[b].type === 'ws') b--;
    if (a > b) return;
    const its = r.slice(a, b + 1);
    const pieces = its.flatMap((x) => x.type === 'ws' ? [] : x.pieces);
    if (!hasLetters(pieces, true)) return its.forEach(visitItem);
    if (its.length === 1 && its[0].type === 'expr') return textExpr(its[0].expr);
    if (its.length === 1 && its[0].type === 'inline') return visitItem(its[0]);
    const topText = its.some((x) => (x.type === 'text' || (x.type === 'expr' && !x.cond)) && x.pieces.some((p) => p.k === 'text' && /[\p{L}\p{N}]/u.test(p.s)));
    // Pieces without words between them are separate texts, unless a piece leans on its neighbour with a space.
    // A space or a separator such as " · " between two pieces joins them into one line of text.
    const real = its.filter((x) => x.type !== 'ws');
    const leaning = real.some((x, i) => i > 0 && i < real.length - 1 && (x.type === 'text' || x.type === 'expr') && x.pieces.length && x.pieces.every((p) => p.k === 'text' && !/\p{L}/u.test(p.s)))
      // Joined pieces must still make one text; with two separate choices they stay apart.
      && new Set(pieces.filter((p) => p.k === 'cond').map((p) => p.test)).size <= 1;
    if (!topText && !leaning) return its.forEach((x) => (x.type === 'expr' ? textExpr(x.expr) : visitItem(x)));
    // Split where one sentence ends and the next begins, so whole sentences stay apart.
    const segments = [[]];
    its.forEach((x, i) => {
      const seg = segments[segments.length - 1];
      if (seg.length && x.type !== 'ws' && endsSentence(seg) && startsSentence(x)) segments.push([x]);
      else seg.push(x);
      void i;
    });
    for (const seg of segments) {
      const real = seg.filter((x) => x.type !== 'ws');
      if (real.length === 1 && real[0].type === 'expr') { textExpr(real[0].expr); continue; }
      if (real.length === 1 && real[0].type === 'inline') { visitItem(real[0]); continue; }
      const list = merge(seg.flatMap((x) => (x.type === 'ws' ? [] : x.pieces)));
      if (!hasLetters(list, true)) { real.forEach(visitItem); continue; }
      const firstNode = seg.find((x) => x.type !== 'ws').node, lastNode = [...seg].reverse().find((x) => x.type !== 'ws').node;
      message({ pieces: list, from: firstNode, to: lastNode, sem: SEM_JSX, jsxChild: true, site: firstNode });
    }
  }

  function visitItem(x) {
    if (x.type === 'expr') return textExpr(x.expr);
    if (x.type === 'inline') return visitJsx(x.node);
  }

  const textOf = (pieces, end) => {
    const flat = [];
    const walk = (ps) => ps.forEach((p) => { if (p.k === 'text') flat.push(p.s); else if (p.k === 'tag') walk(p.pieces); else if (p.k === 'cond' || p.k === 'plural') flat.push(end ? (p.a.length ? textOf(p.a, true) : '.') : (p.a.length ? textOf(p.a, false) : ' X')); else flat.push('\u0001'); });
    walk(pieces);
    return flat.join('');
  };
  const lastText = (r) => textOf(r.filter((x) => x.type !== 'ws').flatMap((x) => x.pieces), true);
  const firstText = (r) => textOf(r.filter((x) => x.type !== 'ws').flatMap((x) => x.pieces), false);
  const endsSentence = (seg) => /[.!?…:]["”’')]?\s*$/.test(textOf(seg.filter((x) => x.type !== 'ws').flatMap((x) => x.pieces), true));
  const startsSentence = (x) => {
    const branches = x.pieces.length === 1 && (x.pieces[0].k === 'cond' || x.pieces[0].k === 'plural') ? [x.pieces[0].a, x.pieces[0].b].filter((b) => b.length) : [x.pieces];
    return branches.every((b) => /^\s*[\p{Lu}\p{N}"“‘(\u0001]/u.test(textOf(b, false)));
  };

  // ---- a message ----

  /**
   * Converts pieces into one entry of the catalog, or two when a conditional piece chooses between
   * two whole sentences, and replaces the source from `from` to `to` with the call of the helper.
   */
  function message({ pieces, from, to, sem, jsxChild = false, jsxAttr = false, keyBase, site }) {
    // A text that is the whole value of a top-level constant takes the constant's name.
    if (!keyBase && isDirectInit(site) && isTopLevel(site) && site.parent.name.kind === K.Identifier) keyBase = `${fileArea}.${snake(site.parent.name.text)}`;
    void sem;
    const where = src(from) === src(to) ? src(from) : text.slice(start(from), to.end);
    const conds = pieces.filter((p) => p.k === 'cond');
    const plurals = pieces.filter((p) => p.k === 'plural');
    const counts = new Set([...plurals, ...conds.flatMap((c) => [...c.a, ...c.b]).filter((q) => q.k === 'plural')].map((q) => q.count));
    // Conditional pieces on the same test are one choice between two whole texts.
    if (new Set(conds.map((c) => c.test)).size > 1 || counts.size > 1) return say(site, where, 'too many conditional pieces in one text');
    // A plural may sit in a branch of the conditional. A conditional inside a conditional, or inside a tag, may not.
    const inTag = (ps) => ps.some((q) => q.k === 'tag' && (q.pieces.some((r) => r.k === 'cond' || r.k === 'plural') || inTag(q.pieces)));
    const deep = conds.some((c) => [...c.a, ...c.b].some((q) => q.k === 'cond' || (q.k === 'plural' && [...q.a, ...q.b].some((r) => r.k === 'cond' || r.k === 'plural')))) || plurals.some((q) => [...q.a, ...q.b].some((r) => r.k === 'cond' || r.k === 'plural'));
    if (deep || inTag(pieces) || conds.some((c) => inTag(c.a) || inTag(c.b))) return say(site, where, 'a conditional piece inside another piece');
    // A value of a converted text stays in the code, so a text inside it is reported.
    (function values(ps) { for (const q of ps) {
      if (q.k === 'val' || q.k === 'slot') (function lit(x) {
        // Class names, link relations and other code inside a value are not texts.
        if (x.kind === K.JsxAttribute && !TEXT_ATTRS.has(x.name.text)) return;
        if (x.kind === K.CallExpression && CODE_CALLS.has(calleeName(x))) return;
        if (x.kind === K.JsxText) { if (cook(text.slice(x.pos, x.end))) keep(x, cook(text.slice(x.pos, x.end)), q.k === 'slot' ? 'a literal in monospace' : 'a literal inside a value'); return; }
        if (isStr(x)) { if (!isCompared(x) && !CODE_SHAPES.has(shape(x.text))) say(x, x.text, 'a text inside a value of a converted text; it stays in the code'); return; }
        x.forEachChild(lit);
      })(q.node);
      if (q.k === 'tag') values(q.pieces);
      if (q.k === 'cond' || q.k === 'plural') { values(q.a); values(q.b); }
    } })(pieces);
    const plain = pieces.length === 1 && pieces[0].k === 'text';
    if (!plain && allTexts(pieces).some((s) => /[{}<>]/.test(s))) return say(site, where, 'braces or angle brackets in a text with values');
    if (hidesHelper(site)) return say(site, where, `a local name ${callName} hides the helper`);

    // Names of the placeholders, the same for every variant.
    const names = new Map(); const used = new Set(['count']);
    const nameFor = (p) => {
      const id = p.k === 'tag' ? `tag:${names.size}:${p.open}` : p.code;
      if (names.has(id)) return names.get(id);
      let base = p.k === 'tag' ? p.tag : p.k === 'slot' ? p.name : nameOf(p.node);
      base = snake(base) || 'value';
      let n = base; for (let i = 2; used.has(n); i++) n = `${base}_${i}`;
      used.add(n); names.set(id, n); return n;
    };
    const values = new Map();
    const render = (ps) => ps.map((p) => {
      if (p.k === 'text') return p.s;
      if (p.k === 'count') return '{count}';
      if (p.k === 'val') { const n = nameFor(p); values.set(n, p.code); return `{${n}}`; }
      if (p.k === 'slot') { const n = nameFor(p); values.set(n, p.code); return `{${n}}`; }
      if (p.k === 'tag') { const n = nameFor(p); values.set(n, `(children) => ${p.open}{children}${p.close}`); return `<${n}>${render(p.pieces)}</${n}>`; }
      throw new Error(`piece ${p.k}`);
    }).join('');

    const variant = (choice) => {
      values.clear();
      const pick = (ps) => ps.flatMap((p) => (p.k === 'cond' ? (choice ? p.a : p.b) : [p]));
      const ps = pick(pieces);
      const pl = ps.find((p) => p.k === 'plural');
      let value, count;
      if (pl) {
        const form = (side) => ps.flatMap((p) => (p.k === 'plural' ? p[side] : [p]));
        value = { one: render(form('a')), other: render(form('b')) };
        count = pl.count;
      } else value = render(ps);
      return { value, count, values: new Map(values) };
    };
    const variants = conds.length ? [variant(true), variant(false)] : [variant(true)];

    const scopeKey = keyBase ? null : `${fileArea}.${scopeName(site)}`;
    const calls = variants.map((v) => {
      const shown = typeof v.value === 'string' ? v.value : v.value.other;
      if (!/\p{L}/u.test(shown.replace(/\{\w+\}/g, ''))) return null;
      const key = keyFor(keyBase && variants.length === 1 ? keyBase : `${keyBase || scopeKey}${keyBase && variants.length > 1 ? '_' + slug(shown) : keyBase ? '' : '.' + slug(shown)}`, v.value);
      const entries = [...v.values.entries()].map(([k, c]) => (k === c ? k : `${k}: ${c}`));
      if (v.count !== undefined) entries.unshift(`count: ${v.count}`);
      return { key, call: entries.length ? `${callName}('${key}', { ${entries.join(', ')} })` : `${callName}('${key}')`, value: v.value };
    });
    if (calls.some((c) => !c)) {
      // A variant without words, such as the empty branch of `a && b`, shows only its values.
      const empty = variants.findIndex((v, i) => !calls[i]);
      const v = variants[empty];
      const valuesOnly = [...v.values.values()];
      const shownBare = (typeof v.value === 'string' ? v.value : v.value.other).replace(/\{\w+\}/g, '');
      if (calls.every((c) => !c)) return keep(site, where, 'no letters');
      if (valuesOnly.length > 1) return say(site, where, 'a variant of a text without words but with several values');
      if (shownBare.trim()) return say(site, where, 'a variant of a text with signs but without words, such as an ellipsis');
      calls[empty] = { call: valuesOnly[0] ?? (jsxChild ? 'null' : "''"), value: null, key: null };
    }
    let code = calls.length === 2 ? `${paren(conds[0].testNode, conds[0].test)} ? ${calls[0].call} : ${calls[1].call}` : calls[0].call;
    let a = start(from), b = to.end;
    if (jsxChild || jsxAttr) {
      code = `{${code}}`;
      if (jsxChild && from.kind === K.JsxText) { const lead = text.slice(from.pos, from.end).match(/^\s*/)[0]; if (lead.includes('\n')) a += lead.length; }
      if (jsxChild && to.kind === K.JsxText) { const trail = text.slice(to.pos, to.end).match(/\s*$/)[0]; if (trail.includes('\n')) b -= trail.length; }
    }
    if (process.env.TEXTS_EXTRACT_EDITS) console.error(`edit ${tg.rel}:${line(a)} ${JSON.stringify(text.slice(a, b)).slice(0, 160)} -> ${code.slice(0, 160)}`);
    edits.push({ start: a, end: b, code });
    const entries = calls.filter((c) => c.key);
    moves.push({ line: line(start(site)), from: a, to: b, code, keys: entries.map((c) => c.key), values: entries.map((c) => c.value) });
    const st = statOf(tg.rel); st.sites++; st.entries += entries.length; for (const c of entries) usedKeys.add(c.key);
  }

  function paren(node, code) {
    const s = strip(node);
    return s && [K.Identifier, K.PropertyAccessExpression, K.CallExpression, K.ElementAccessExpression, K.PrefixUnaryExpression].includes(s.kind) && node === s ? code : `(${code})`;
  }

  function isLiteralElement(opening) {
    const tag = opening.tagName.kind === K.Identifier ? opening.tagName.text : '';
    const cls = opening.attributes.properties.find((a) => a.kind === K.JsxAttribute && a.name.text === 'class' && a.initializer && isStr(a.initializer));
    return LITERAL_TAGS.has(tag) || Boolean(cls && /\bmono\b/.test(cls.initializer.text));
  }

  // ---- the names of things ----

  function scopeName(n) {
    let top = n; while (top.parent && top.parent.kind !== K.SourceFile) top = top.parent;
    const names = declaredNames(top);
    return snake(names[0] || 'module');
  }
  function groupScope(node, name) {
    const top = scopeName(node);
    const own = snake(name || '');
    return `${fileArea}.${own && own !== top ? (isTopLevel(node) ? own : `${top}.${own}`) : top}`;
  }
  function isTopLevel(node) {
    let p = node.parent; while (p && p.kind !== K.VariableStatement && p.kind !== K.SourceFile) p = p.parent;
    return p?.kind === K.VariableStatement && p.parent?.kind === K.SourceFile;
  }
  function declName(n) {
    for (let p = n.parent; p && p.kind !== K.SourceFile; p = p.parent) {
      if ((p.kind === K.VariableDeclaration || p.kind === K.FunctionDeclaration || p.kind === K.PropertyAssignment || p.kind === K.MethodDeclaration || p.kind === K.PropertyDeclaration) && p.name) return propName(p.name);
    }
    return '';
  }
  function nameOf(node) {
    const bare = strip(node);
    if (bare.kind === K.CallExpression && bare.expression.kind === K.Identifier && !['String', 'Number'].includes(bare.expression.text)) return bare.expression.text;
    let code = src(node).replace(/^String\((.*)\)$/s, '$1');
    code = code.replace(/\[[^\]]*\]/g, '').replace(/\.(toLowerCase|toUpperCase|toLocaleLowerCase|trim|toString|toFixed)\(\)/g, '').replace(/!/g, '');
    const ids = code.match(/[A-Za-z_$][\w$]*/g)?.filter((x) => !['String', 'Number', 'length', 'size', 'current', 'value', 'true', 'false', 'null', 'undefined', 'as', 'string', 'number'].includes(x)) || [];
    return ids.length ? ids[ids.length - 1] : 'value';
  }
  const propName = (name) => (name.kind === K.ComputedPropertyName ? (strip(name.expression).kind === K.PropertyAccessExpression ? strip(name.expression).name.text : src(name.expression)) : name.text ?? src(name));

  // ---- facts about nodes ----

  function hidesHelper(n) {
    for (let p = n.parent; p; p = p.parent) {
      const own = [];
      if (p.parameters) p.parameters.forEach((x) => own.push(...bindingNames(x.name)));
      const statementsOf = p.kind === K.SourceFile || p.kind === K.Block || p.kind === K.ModuleBlock || p.kind === K.CaseClause || p.kind === K.DefaultClause ? p.statements : null;
      if (statementsOf) for (const s of statementsOf) if (s.kind !== K.ImportDeclaration || p.kind !== K.SourceFile) own.push(...declaredNames(s));
      if (p.kind === K.SourceFile) for (const s of p.statements) if (s.kind === K.ImportDeclaration && !/texts['"]$/.test(s.moduleSpecifier.getText(sf))) own.push(...importNames(s));
      if (own.includes(callName)) return true;
    }
    return false;
  }

  function isNumber(n) { return everyType(n, (f) => (f & F.NumberLike) !== 0); }
  function isStringOrNumber(n) { return everyType(n, (f) => (f & (F.StringLike | F.NumberLike | F.BigIntLike)) !== 0); }
  function rendersNothingWhenFalsy(n) { return everyType(n, (f) => (f & (F.StringLike | F.NumberLike | F.BigIntLike | F.Any | F.Unknown)) === 0); }
  function everyType(n, test) {
    const type = checker.getTypeAtLocation(strip(n));
    if (!type || type.flags & (F.Any | F.Unknown)) return test(type ? type.flags : F.Any);
    const parts = type.flags & F.Union ? type.getTypes() : [type];
    return parts.every((p) => test(p.flags));
  }
  function isPure(n) {
    const s = strip(n);
    if (s.kind === K.Identifier || s.kind === K.ThisKeyword) return true;
    if (s.kind === K.PropertyAccessExpression) return isPure(s.expression);
    if (s.kind === K.ElementAccessExpression) return isPure(s.expression) && (isPure(s.argumentExpression) || [K.NumericLiteral, K.StringLiteral].includes(strip(s.argumentExpression).kind));
    return false;
  }
  function containsJsx(n) { let found = false; (function w(x) { if (found) return; if ([K.JsxElement, K.JsxSelfClosingElement, K.JsxFragment].includes(x.kind)) { found = true; return; } x.forEachChild(w); })(n); return found; }
  function containsString(n) { return stringsIn(n).length > 0; }
  function stringsIn(n) { const out = []; (function w(x) { if (isStr(x) && x.text !== '' && !isCompared(x)) out.push(x); else if (x.kind === K.TemplateExpression) out.push(x.head, ...x.templateSpans.map((s) => s.literal)); x.forEachChild(w); })(n); return out.filter((x) => x.text !== undefined && x.text !== ''); }
  function isCompared(x) { const p = x.parent; return p && ((p.kind === K.BinaryExpression && isEquality(p.operatorToken.kind)) || p.kind === K.CaseClause || p.kind === K.ElementAccessExpression); }
  /** The literal words of a string, a template or a concatenation, with x for each value. It has no side effects. */
  function literalOf(n) {
    const s = strip(n);
    if (isStr(s)) return s.text;
    if (s.kind === K.TemplateExpression) return [s.head.text, ...s.templateSpans.map((sp) => literalOf(sp.expression) + sp.literal.text)].join('');
    if (s.kind === K.BinaryExpression && s.operatorToken.kind === K.PlusToken) return literalOf(s.left) + literalOf(s.right);
    if (s.kind === K.ConditionalExpression) return literalOf(s.whenTrue);
    return 'x';
  }
  function calleeName(n) { const e = strip(n.expression); return e.kind === K.Identifier ? e.text : e.kind === K.PropertyAccessExpression ? e.name.text : ''; }

  for (let i = first; i <= last; i++) visit(statements[i]);
  statOf(tg.rel);
  return { tg, sf, text, edits, moves, callName, hasImport: Boolean(helperImport) };
}

// ---- helpers that need no file ------------------------------------------------------------------

function isEquality(op) { return [K.EqualsEqualsEqualsToken, K.ExclamationEqualsEqualsToken, K.EqualsEqualsToken, K.ExclamationEqualsToken].includes(op); }
function concatOperands(n) { const out = []; (function w(x) { if (x.kind === K.BinaryExpression && x.operatorToken.kind === K.PlusToken) { w(x.left); w(x.right); } else out.push(x); })(n); return out; }
function isConcat(n) {
  const ops = concatOperands(n);
  return ops.some((o) => { let s = o; while (s.kind === K.ParenthesizedExpression) s = s.expression; return s.kind === K.StringLiteral || s.kind === K.NoSubstitutionTemplateLiteral || s.kind === K.TemplateExpression; });
}
function declaredNames(s) {
  if (!s) return [];
  if (s.kind === K.ExportDeclaration || s.kind === K.ExportAssignment) return s.kind === K.ExportAssignment ? ['default'] : [];
  if (s.kind === K.VariableStatement) return s.declarationList.declarations.flatMap((d) => bindingNames(d.name));
  if ((s.kind === K.FunctionDeclaration || s.kind === K.ClassDeclaration || s.kind === K.EnumDeclaration || s.kind === K.InterfaceDeclaration || s.kind === K.TypeAliasDeclaration) && s.name) return [s.name.text];
  if (s.kind === K.ExportAssignment) return ['default'];
  return [];
}
function bindingNames(name) {
  if (!name) return [];
  if (name.kind === K.Identifier) return [name.text];
  if (name.kind === K.ObjectBindingPattern || name.kind === K.ArrayBindingPattern) return name.elements.flatMap((e) => (e.kind === K.BindingElement ? bindingNames(e.name) : []));
  return [];
}
function importNames(s) {
  const c = s.importClause; if (!c) return [];
  const out = c.name ? [c.name.text] : [];
  const b = c.namedBindings;
  if (b?.kind === K.NamespaceImport) out.push(b.name.text);
  if (b?.kind === K.NamedImports) b.elements.forEach((e) => out.push(e.name.text));
  return out;
}

/** JSX text as the compiler shows it: lines trimmed at their inner ends, empty lines dropped, the rest joined with a space. */
function cook(raw) {
  const lines = raw.split(/\r\n|\n|\r/);
  let lastNonEmpty = 0; // as in Babel and TypeScript: a line of spaces alone keeps its spaces
  lines.forEach((l, i) => { if (/[^ \t]/.test(l)) lastNonEmpty = i; });
  let out = '';
  lines.forEach((l, i) => {
    let s = l;
    if (i !== 0) s = s.replace(/^[ \t]+/, '');
    if (i !== lines.length - 1) s = s.replace(/[ \t]+$/, '');
    if (s) { if (i !== lastNonEmpty) s += ' '; out += s; }
  });
  return out;
}
function merge(list) { const out = []; for (const p of list) { if (p.k === 'text' && out.length && out[out.length - 1].k === 'text') out[out.length - 1] = { k: 'text', s: out[out.length - 1].s + p.s }; else if (!(p.k === 'text' && p.s === '')) out.push(p); } return out; }
function allTexts(pieces) { const out = []; (function w(ps) { for (const p of ps) { if (p.k === 'text') out.push(p.s); if (p.k === 'tag') w(p.pieces); if (p.k === 'cond' || p.k === 'plural') { w(p.a); w(p.b); } } })(pieces); return out; }
function hasLetters(pieces, deep = true) { return allTexts(deep ? pieces : pieces.filter((p) => p.k === 'text')).some((s) => /\p{L}/u.test(s)); }

// ---- writing, verifying and reporting ----------------------------------------------------------

function applyEdits(text, edits) {
  const sorted = [...edits].sort((a, b) => a.start - b.start);
  for (let i = 1; i < sorted.length; i++) if (sorted[i].start < sorted[i - 1].end) throw new Error(`two edits overlap at ${sorted[i].start}`);
  let out = '', at = 0;
  for (const e of sorted) { out += text.slice(at, e.start) + e.code; at = e.end; }
  return out + text.slice(at);
}

function withImport(plan, body) {
  if (!plan.edits.length || plan.hasImport) return body;
  const rel = relative(dirname(plan.tg.file), TEXTS).replace(/\\/g, '/');
  const spec = rel.startsWith('.') ? rel : `./${rel}`;
  const imports = plan.sf.statements.filter((s) => s.kind === K.ImportDeclaration);
  const line = plan.callName === 't' ? `import { t } from '${spec}';` : `import { t as ${plan.callName} } from '${spec}';`;
  if (!imports.length) return `${line}\n${body}`;
  // The import goes after the last import of the original text; the edits never touch the imports.
  const lastEnd = imports[imports.length - 1].end;
  const shift = plan.edits.filter((e) => e.end <= lastEnd).reduce((d, e) => d + e.code.length - (e.end - e.start), 0);
  const at = lastEnd + shift;
  return `${body.slice(0, at)}\n${line}${body.slice(at)}`;
}

const outputs = plans.map((plan) => ({ plan, next: withImport(plan, applyEdits(plan.text, plan.edits)) }));

if (verify && baseGiven) {
  let problems = 0, fragments = 0, messages = 0;
  const problem = (m) => { problems++; console.error(`verify: ${m}`); };
  const disk = JSON.parse(readFileSync(CATALOG, 'utf8'));
  for (const { plan, next } of outputs) {
    const now = readFileSync(plan.tg.file, 'utf8');
    if (now !== next) {
      const a = now.split('\n'), b = next.split('\n');
      const at = a.findIndex((l, i) => l !== b[i]);
      problem(`${plan.tg.rel} differs from the plan at line ${at + 1}:\n  disk: ${a[at]}\n  plan: ${b[at]}`);
    }
    for (const mv of plan.moves) {
      messages++;
      mv.keys.forEach((k, i) => { if (!same(disk[k], mv.values[i])) problem(`${plan.tg.rel}:${mv.line}: the catalog holds ${JSON.stringify(disk[k])} under ${k}, the plan ${JSON.stringify(mv.values[i])}`); });
      // Independently of the plan's pieces, every string literal in the replaced source must stand in the catalog.
      const frags = fragmentsIn(plan, mv);
      const variants = mv.values.flatMap((v) => (typeof v === 'string' ? [v] : [v.one, v.other]));
      const bare = variants.map((v) => v.replace(/\{\w+\}|<\/?\w+>/g, '\u0000'));
      for (const f of frags.filter((x) => /\S/.test(x.s))) {
        fragments++;
        if (!bare.some((v) => v.includes(f.s))) problem(`${plan.tg.rel}:${mv.line}: ${JSON.stringify(f.s)} is not in the catalog entry ${mv.keys.join(', ')}`);
      }
      for (const v of bare) for (const segment of v.split('\u0000')) if (segment && !composed(segment, frags)) problem(`${plan.tg.rel}:${mv.line}: the catalog text ${JSON.stringify(segment)} of ${mv.keys.join(', ')} is not made of the source's strings${process.env.TEXTS_EXTRACT_DEBUG ? " " + JSON.stringify(frags) : ""}`);
      // Every placeholder has a value in the call, and every value is used.
      mv.values.forEach((v, i) => {
        const names = new Set([...(typeof v === 'string' ? v : v.one + v.other).matchAll(/\{(\w+)\}|<(\w+)>/g)].map((m) => m[1] || m[2]));
        const call = mv.code.split(new RegExp(`\\b${plan.callName}\\(`)).slice(1).find((c) => c.startsWith(`'${mv.keys[i]}'`)) || '';
        const given = new Set(topLevelNames(call));
        for (const n of names) if (!given.has(n)) problem(`${plan.tg.rel}:${mv.line}: ${mv.keys[i]} has {${n}} but the call gives no value`);
        // A plural entry takes `count` to choose its form, even when the text shows the number under another name.
        if (typeof v !== 'string') names.add('count');
        for (const n of given) if (!names.has(n)) problem(`${plan.tg.rel}:${mv.line}: the call of ${mv.keys[i]} gives ${n}, which the text does not use`);
      });
    }
  }
  console.log(`verify: ${outputs.length} files, ${messages} converted texts, ${fragments} source strings checked against the catalog, ${problems} problems`);
  process.exit(problems ? 1 : 0);
}

if (verify) {
  const pending = report.filter((row) => row.kind !== 'protocol');
  for (const row of pending) console.error(`verify: ${row.file}:${row.line}: ${row.reason}: ${JSON.stringify(row.text)}`);
  const whitespace = Object.entries(catalogOnDisk).filter(([, value]) =>
    (typeof value === 'string' ? [value] : Object.values(value)).some((text) => text !== text.trim()),
  );
  for (const [key] of whitespace) console.error(`verify: ${key}: text has leading or trailing whitespace`);
  const conversions = [...stats.values()].reduce((total, stat) => total + stat.sites, 0);
  const problems = conversions + pending.length + whitespace.length;
  console.log(`verify: ${outputs.length} files, ${conversions} pending conversions, ${pending.length} unexplained strings, ${whitespace.length} entries with edge whitespace`);
  process.exit(problems ? 1 : 0);
}

/**
 * The property names at the top level of the object in a call such as `t('key', { a, b: f({ c: 1 }) })`.
 * It counts brackets and skips quoted strings. A comma or an apostrophe in JSX text inside a value can
 * confuse it; the result is then a reported problem, never a silent pass.
 */
function topLevelNames(call) {
  const open = call.indexOf('{');
  if (open < 0) return [];
  const names = [];
  let depth = 0, quote = '', token = '', expectName = true;
  for (let i = open; i < call.length; i++) {
    const ch = call[i];
    if (quote) { if (ch === '\\') i++; else if (ch === quote) quote = ''; continue; }
    if (ch === "'" || ch === '"' || ch === '`') { quote = ch; continue; }
    if ('{(['.includes(ch)) { depth++; if (depth === 1) { expectName = true; token = ''; } continue; }
    if ('})]'.includes(ch)) { if (depth === 1 && expectName && token) names.push(token); depth--; if (depth === 0) break; continue; }
    if (depth !== 1) continue;
    if (expectName && /[\w$]/.test(ch)) { token += ch; continue; }
    if (expectName && ch === ':') { if (token) names.push(token); expectName = false; token = ''; continue; }
    if (ch === ',') { if (expectName && token) names.push(token); expectName = true; token = ''; continue; }
  }
  return names;
}

/** The string literals and JSX text of the replaced source, except values that stay in the code. */
function fragmentsIn(plan, mv) {
  const out = [];
  const sf = plan.sf, text = plan.text;
  (function walk(n, optional = false) {
    if (n.end <= mv.from || n.pos >= mv.to) return;
    const push = (s) => out.push({ s, optional });
    const st = n.kind === K.JsxText ? n.pos : n.getStart(sf);
    // JSX text at the ends of a replaced line keeps its line break outside the replacement.
    const inside = n.kind === K.JsxText ? st < mv.to && n.end > mv.from : st >= mv.from && n.end <= mv.to;
    const literal = n.kind === K.StringLiteral || n.kind === K.NoSubstitutionTemplateLiteral || n.kind === K.TemplateExpression;
    if (inside && n.kind !== K.JsxText && !literal && mv.code.includes(text.slice(st, n.end)) && text.slice(st, n.end).length > 2) return;
    if (inside) {
      if (n.kind === K.StringLiteral) { push(n.parent?.kind === K.JsxAttribute ? text.slice(st + 1, n.end - 1) : n.text); return; }
      if (n.kind === K.NoSubstitutionTemplateLiteral || n.kind === K.TemplateHead || n.kind === K.TemplateMiddle || n.kind === K.TemplateTail) { push(n.text); return; }
      if (n.kind === K.JsxText) { push(jsxTextAsShown(text.slice(n.pos, n.end))); return; }
      if (n.kind === K.CallExpression && n.expression.kind === K.Identifier && n.expression.text === 'plural') {
        const [, one, many] = n.arguments; out.push({ s: ' ' + one.text, optional: true }, { s: ' ' + (many ? many.text : one.text + 's'), optional: true }); return;
      }
      if (n.kind === K.BinaryExpression && isEquality(n.operatorToken.kind)) return;
    }
    const branchy = n.kind === K.ConditionalExpression || (n.kind === K.BinaryExpression && [K.AmpersandAmpersandToken, K.BarBarToken, K.QuestionQuestionToken].includes(n.operatorToken.kind));
    n.forEachChild((c) => walk(c, optional || (branchy && inside && c !== n.condition && c !== n.operatorToken)));
  })(sf);
  return out.filter((f) => f.s !== '');
}
/**
 * The text that a JSX text child shows, written a second time and apart from cook(), so that a mistake
 * in one is caught by the other. It follows cleanJSXElementLiteralChild in Babel line by line.
 */
function jsxTextAsShown(value) {
  const lines = value.split(/\r\n|\n|\r/);
  let lastNonEmptyLine = 0;
  for (let i = 0; i < lines.length; i++) if (/[^ \t]/.exec(lines[i])) lastNonEmptyLine = i;
  let str = '';
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const isFirstLine = i === 0, isLastLine = i === lines.length - 1, isLastNonEmptyLine = i === lastNonEmptyLine;
    let trimmedLine = line.replace(/\t/g, ' ');
    if (!isFirstLine) trimmedLine = trimmedLine.replace(/^[ ]+/, '');
    if (!isLastLine) trimmedLine = trimmedLine.replace(/[ ]+$/, '');
    if (trimmedLine) { if (!isLastNonEmptyLine) trimmedLine += ' '; str += trimmedLine; }
  }
  return str;
}

/**
 * True when the segment is a run of fragments joined in their source order. Only a fragment in a
 * branch of a conditional, which the other variant of a text shows, may be left out inside the run.
 */
function composed(segment, frags) {
  const match = (j, k) => {
    if (k === segment.length) return true;
    if (j >= frags.length) return false;
    const f = frags[j];
    if (segment.startsWith(f.s, k) && match(j + 1, k + f.s.length)) return true;
    return f.optional && match(j + 1, k);
  };
  for (let i = 0; i < frags.length; i++) if (match(i, 0)) return true;
  return false;
}

let changedFiles = 0;
if (!dryRun) {
  for (const { plan, next } of outputs) if (next !== plan.text) { writeFileSync(plan.tg.file, next); changedFiles++; }
  const after = JSON.stringify(catalog);
  if (after !== catalogBefore || !existsSync(CATALOG)) writeFileSync(CATALOG, JSON.stringify(catalog, null, 2) + '\n');
  if (!changedFiles && after === catalogBefore) console.log('texts-extract: no change.');
}

const totals = [...stats.values()].reduce((a, s) => ({ sites: a.sites + s.sites, entries: a.entries + s.entries }), { sites: 0, entries: 0 });
const reasons = new Map(); for (const r of report) reasons.set(r.reason, (reasons.get(r.reason) || 0) + 1);
const keptReasons = new Map(); for (const r of kept) keptReasons.set(r.reason.replace(/ \(.*\)$/, ''), (keptReasons.get(r.reason.replace(/ \(.*\)$/, '')) || 0) + 1);
console.log(`texts-extract: ${dryRun ? 'would convert' : 'converted'} ${totals.sites} texts into ${usedKeys.size} catalog entries in ${[...stats.values()].filter((s) => s.sites).length} files; ${dryRun ? 'would change' : 'changed'} ${dryRun ? outputs.filter((o) => o.next !== o.plan.text).length : changedFiles} files; reported ${report.length} strings; left ${kept.length} strings that are not texts.`);

if (reportPath) {
  const md = [];
  const esc = (s) => String(s).replace(/\|/g, '\\|').replace(/\n/g, ' ').slice(0, 160);
  md.push('# Report of the texts extraction', '');
  md.push(`The run ${dryRun ? 'planned' : 'made'} ${totals.sites} conversions into ${usedKeys.size} catalog entries, reported ${report.length} strings for a person, and left ${kept.length} strings that are not texts.`, '');
  md.push('## Texts per file', '', '| File | Converted texts | Catalog entries | Reported |', '| --- | ---: | ---: | ---: |');
  const files = [...new Set([...stats.keys(), ...report.map((r) => r.file)])].sort();
  for (const f of files) md.push(`| ${f} | ${stats.get(f)?.sites || 0} | ${stats.get(f)?.entries || 0} | ${report.filter((r) => r.file === f).length} |`);
  md.push('', '## Reported strings by reason', '', '| Reason | Count |', '| --- | ---: |');
  for (const [r, n] of [...reasons].sort((a, b) => b[1] - a[1])) md.push(`| ${esc(r)} | ${n} |`);
  md.push('', '## Strings left in the code because they are not texts', '', '| Reason | Count |', '| --- | ---: |');
  for (const [r, n] of [...keptReasons].sort((a, b) => b[1] - a[1])) md.push(`| ${esc(r)} | ${n} |`);
  if (skippedFiles.length) { md.push('', '## Files left out', '', '| File | Reason |', '| --- | --- |'); for (const [f, r] of skippedFiles) md.push(`| ${f} | ${r} |`); }
  md.push('', '## Every reported string', '', '| File | Line | Reason | Text |', '| --- | ---: | --- | --- |');
  for (const r of [...report].sort((a, b) => a.file.localeCompare(b.file) || a.line - b.line)) md.push(`| ${r.file} | ${r.line} | ${esc(r.reason)} | \`${esc(r.text).replace(/`/g, "'")}\` |`);
  writeFileSync(reportPath, md.join('\n') + '\n');
  const tsv = ['file\tline\tkind\treason\ttext', ...report.map((r) => `${r.file}\t${r.line}\t${r.kind}\t${r.reason}\t${JSON.stringify(r.text)}`), ...kept.map((r) => `${r.file}\t${r.line}\tkept\t${r.reason}\t${JSON.stringify(r.text)}`)];
  writeFileSync(reportPath.replace(/\.md$/, '') + '.tsv', tsv.join('\n') + '\n');
  // The catalog as the run leaves it, so that a person can read what a dry run would move.
  writeFileSync(reportPath.replace(/\.md$/, '') + '.catalog.json', JSON.stringify(sortKeys(catalog), null, 2) + '\n');
}
api.close?.();
process.exit(0);
