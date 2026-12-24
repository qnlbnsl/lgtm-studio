// The Files tab's editor. It is CodeMirror 6, from third_party/codemirror (MIT License),
// loaded as one bundle. The editor uses the website's light and dark tokens.
import { useRef, useEffect } from 'preact/hooks';
import {
  EditorView, EditorState, Compartment, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter,
  drawSelection, highlightSpecialChars, history, defaultKeymap, historyKeymap,
  syntaxHighlighting, HighlightStyle, bracketMatching, indentOnInput, searchKeymap, highlightSelectionMatches,
  tags as t, javascript, markdown, css, json, yaml,
} from '../../../../third_party/codemirror/codemirror.bundle.js';
import { t as tx } from './texts';

const colours = HighlightStyle.define([
  { tag: [t.keyword, t.controlKeyword, t.definitionKeyword, t.moduleKeyword, t.operatorKeyword, t.modifier, t.self], color: 'var(--color-series-2)' },
  { tag: [t.string, t.special(t.string), t.regexp, t.monospace], color: 'var(--color-success)' },
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment], color: 'var(--color-faint)', fontStyle: 'italic' },
  { tag: [t.number, t.bool, t.null, t.atom, t.unit], color: 'var(--color-warn)' },
  { tag: [t.typeName, t.className, t.tagName, t.angleBracket, t.namespace], color: 'var(--color-accent)' },
  { tag: [t.propertyName, t.attributeName], color: 'var(--color-info)' },
  { tag: t.labelName, color: 'var(--color-series-3)' },
  { tag: t.separator, color: 'var(--color-muted)' },
  { tag: t.heading, color: 'var(--color-info)', fontWeight: 'var(--weight-strong)' },
  { tag: t.strong, fontWeight: 'var(--weight-strong)' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: [t.link, t.url], color: 'var(--color-accent)', textDecoration: 'underline' },
  { tag: [t.processingInstruction, t.meta], color: 'var(--color-faint)' },
  { tag: t.invalid, color: 'var(--color-error)' },
]);

// A YAML value without quotes is still a string, as in the editors people know, so it takes the string colour.
// Only YAML files get this rule, because the same tag is the body text of Markdown.
const yamlColours = HighlightStyle.define([
  { tag: t.content, color: 'var(--color-success)' },
]);

const look = EditorView.theme({
  '&': { height: '100%', fontSize: 'var(--text-sm)', color: 'var(--color-text)', backgroundColor: 'var(--color-bg)' },
  '&.cm-focused': { outline: '2px solid var(--color-focus)', outlineOffset: '-2px' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.6', fontVariantLigatures: 'none' },
  '.cm-content': { padding: '8px 0 var(--space-6)', caretColor: 'var(--color-text)' },
  '.cm-line': { paddingRight: 'var(--space-6)' },
  '.cm-gutters': { backgroundColor: 'var(--color-bg)', color: 'var(--color-faint)', border: 'none' },
  '.cm-lineNumbers .cm-gutterElement': { minWidth: '40px', padding: '0 12px 0 8px' },
  '.cm-activeLine': { backgroundColor: 'var(--color-raised)' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--color-raised)', color: 'var(--color-muted)' },
  // The line that the address of the page names, until the cursor leaves it.
  '&.cm-linked-line .cm-activeLine': { backgroundColor: 'var(--color-info-soft)' },
  '&.cm-linked-line .cm-activeLineGutter': { backgroundColor: 'var(--color-info-soft)', color: 'var(--color-text)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--color-text)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': { backgroundColor: 'var(--color-selected)' },
  '.cm-selectionMatch': { backgroundColor: 'var(--color-info-soft)' },
  '&.cm-focused .cm-matchingBracket': { backgroundColor: 'var(--color-info-soft)', outline: '1px solid var(--color-line-strong)' },
  '.cm-panels': { backgroundColor: 'var(--color-sidebar)', color: 'var(--color-text)' },
  '.cm-panels.cm-panels-top': { borderBottom: '1px solid var(--color-line)' },
  '.cm-panels.cm-panels-bottom': { borderTop: '1px solid var(--color-line)' },
  '.cm-searchMatch': { backgroundColor: 'var(--color-warn-soft)', outline: '1px solid var(--color-warn-line)' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'var(--color-info-soft)' },
  '.cm-textfield': { font: 'inherit', fontSize: 'var(--text-sm)', border: '1px solid var(--color-line-strong)', borderRadius: 'var(--radius-sm)', background: 'var(--color-bg)', color: 'var(--color-text)', padding: '2px 6px' },
  '.cm-button': { font: 'inherit', fontSize: 'var(--text-sm)', backgroundImage: 'none', background: 'var(--color-raised)', border: '1px solid var(--color-line)', borderRadius: 'var(--radius-sm)', color: 'var(--color-text)' },
});

// The bundle's declarations are untyped, so these name the few members this file uses.
interface View { dom: HTMLElement; dispatch(spec: { effects?: unknown; selection?: { anchor: number } }): void; destroy(): void }
interface Slot { of(extension: unknown): unknown; reconfigure(extension: unknown): unknown }
interface ViewUpdate { docChanged: boolean; selectionSet: boolean; view: { dom: HTMLElement }; state: { doc: { toString(): string }; selection: { main: { head: number } } } }

/**
 * Where a line starts in a text, as the number of characters before it. Lines count from 1.
 * A line beyond the end gives the start of the last line, and no line gives -1.
 */
export function linePosition(doc: string, line: number): number {
  if (!Number.isInteger(line) || line < 1) return -1;
  let at = 0;
  for (let n = 1; n < line; n++) {
    const next = doc.indexOf('\n', at);
    if (next < 0) break;
    at = next + 1;
  }
  return at;
}

// The language, chosen by the file's extension. Other files are plain text.
function languageFor(path: string) {
  const ext = (path.match(/\.([a-z0-9]+)$/i)?.[1] || '').toLowerCase();
  if (['ts', 'tsx', 'mts', 'cts'].includes(ext)) return javascript({ typescript: true, jsx: ext === 'tsx' });
  if (['js', 'jsx', 'mjs', 'cjs'].includes(ext)) return javascript({ jsx: ext === 'jsx' });
  if (ext === 'md' || ext === 'mdx') return markdown();
  if (ext === 'css') return css();
  if (ext === 'json') return json();
  if (ext === 'yaml' || ext === 'yml') return [yaml(), syntaxHighlighting(yamlColours)];
  return [];
}

// One editor for one file. The parent gives it a `key` for each file, so opening another
// file starts a fresh editor with its own undo history.
export interface CodeEditorProps {
  doc: string; path: string; readOnly?: boolean; wrap?: boolean; scrollLabel?: string; onChange?: ((text: string) => void) | undefined; onSave?: (() => void) | undefined;
  /** A line from 1 to scroll to and mark when the file opens, and again when it changes. */
  line?: number | undefined;
}
export function CodeEditor({ doc, path, readOnly = false, wrap = false, scrollLabel, onChange, onSave, line = 0 }: CodeEditorProps) {
  const host = useRef<HTMLDivElement>(null); const view = useRef<View | null>(null);
  const calls = useRef<Pick<CodeEditorProps, 'onChange' | 'onSave'>>({}); calls.current = { onChange, onSave };
  const parts = useRef<{ lock: Slot; wrap: Slot } | null>(null); if (!parts.current) parts.current = { lock: new Compartment(), wrap: new Compartment() };
  const lockOf = (ro: boolean) => [EditorState.readOnly.of(ro), EditorView.editable.of(!ro)];
  // The place of the line that the address names, so that a move of the cursor ends its mark.
  const linked = useRef(-1);
  useEffect(() => {
    const p = parts.current!;
    const v = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc,
        extensions: [
          lineNumbers(), highlightActiveLineGutter(), highlightSpecialChars(), history(), drawSelection(),
          indentOnInput(), bracketMatching(), highlightActiveLine(), highlightSelectionMatches(),
          syntaxHighlighting(colours), look, languageFor(path),
          keymap.of([{ key: 'Mod-s', preventDefault: true, run: () => { calls.current.onSave?.(); return true; } },
            ...defaultKeymap, ...historyKeymap, ...searchKeymap]),
          p.lock.of(lockOf(readOnly)), p.wrap.of(wrap ? EditorView.lineWrapping : []),
          EditorView.contentAttributes.of({ 'aria-label': tx('editor.code_editor.contents_of_path', { path }) }),
          EditorView.updateListener.of((u: ViewUpdate) => {
            if (u.docChanged) calls.current.onChange?.(u.state.doc.toString());
            if (u.selectionSet && u.state.selection.main.head !== linked.current) u.view.dom.classList.remove('cm-linked-line');
          }),
        ],
      }),
    });
    view.current = v;
    if (scrollLabel) {
      const scroller = host.current?.querySelector('.cm-scroller');
      scroller?.setAttribute('tabindex', '0');
      scroller?.setAttribute('role', 'region');
      scroller?.setAttribute('aria-label', scrollLabel);
    }
    return () => { v.destroy(); view.current = null; };
  }, []);
  useEffect(() => {
    const v = view.current, at = linePosition(doc, line);
    if (!v) return;
    // An address that names no line any more marks nothing.
    if (at < 0) { linked.current = -1; v.dom.classList.remove('cm-linked-line'); return; }
    linked.current = at;
    v.dom.classList.add('cm-linked-line');
    v.dispatch({ selection: { anchor: at }, effects: EditorView.scrollIntoView(at, { y: 'center' }) });
  }, [line]);
  useEffect(() => { view.current?.dispatch({ effects: parts.current!.lock.reconfigure(lockOf(readOnly)) }); }, [readOnly]);
  useEffect(() => { view.current?.dispatch({ effects: parts.current!.wrap.reconfigure(wrap ? EditorView.lineWrapping : []) }); }, [wrap]);
  return <div class="fx-editor" ref={host} />;
}
