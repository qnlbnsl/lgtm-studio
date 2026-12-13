// The preview reads only SKILL.md. A supporting file is read once its package is selected for upload.
import {
  SKILL_BYTES, SKILL_FILES, SKILL_FILE_BYTES, SKILL_TEXT_BYTES, skillNameShaped, skillPathShaped, utf8, type SkillFile,
} from './server/agent-files';
import { t } from './texts';

interface SourceFile { path: string; file: File }
export interface SkillPackage {
  path: string; name: string; description: string; text: string; files: SourceFile[]; problem: string;
}

// Read the top-level scalars used by Studio. Preserve the complete document for the harness,
// including nested metadata, fenced examples and the original line endings.
function skillMetadata(text: string) {
  if (text.includes('\0')) return null;
  const lines = text.replace(/^\uFEFF/, '').split(/\r?\n/);
  const end = lines.findIndex((line, i) => i > 0 && line.trimEnd() === '---');
  if (lines[0]?.trimEnd() !== '---' || end < 0) return null;
  const values = new Map<string, string>();
  for (let i = 1; i < end; i++) {
    const match = /^(name|description)\s*:\s*(.*)$/.exec(lines[i]!);
    if (!match) continue;
    const key = match[1]!;
    if (values.has(key)) return null;
    let value = match[2]!.trim();
    if (key === 'description' && (!value || /^[>|][+-]?(?:\s+#.*)?$/.test(value))) {
      const parts: string[] = [];
      while (i + 1 < end && /^(\s|$)/.test(lines[i + 1]!)) parts.push(lines[++i]!.trim());
      value = parts.join(value.startsWith('|') ? '\n' : ' ').trim();
    } else if (value.startsWith('#')) value = '';
    else value = value.replace(/^(["'])(.*)\1$/, '$2');
    values.set(key, value);
  }
  const name = values.get('name');
  const description = values.get('description');
  return name && description ? { name, description } : null;
}

function problemWith(files: SourceFile[], size: number) {
  if (files.length > SKILL_FILES) return t('agent_files.skill.too_many_files', { count: SKILL_FILES });
  const paths = new Set(['SKILL.md']);
  for (const { path, file } of files) {
    if (!skillPathShaped(path) || paths.has(path) || path.split('/').some((_, i, parts) => paths.has(parts.slice(0, i).join('/'))))
      return t('agent_files.skill.bad_path', { path });
    if (file.size > SKILL_FILE_BYTES) return t('agent_files.skill.file_too_large', { bytes: SKILL_FILE_BYTES.toLocaleString('en-GB') });
    size += file.size;
    paths.add(path);
  }
  return size > SKILL_BYTES ? t('agent_files.skill.too_large', { bytes: SKILL_BYTES.toLocaleString('en-GB') }) : '';
}

// A chosen folder may itself be hidden. When the selection is a repository, also discover
// the standard skill locations without scanning other hidden folders or dependencies.
function discoverable(path: string): boolean {
  const parts = path.split('/');
  return parts.every((part, i) => {
    if (['node_modules', '__pycache__', '.git', '.hg', '.svn', '.', '..'].includes(part)) return false;
    if (!part.startsWith('.')) return true;
    return i === 0 || (['.claude', '.codex', '.agents'].includes(part) && parts[i + 1] === 'skills');
  });
}

export async function inspectSkills(input: File[]): Promise<SkillPackage[]> {
  const sources = input.map((file) => ({ file, path: file.webkitRelativePath || file.name }))
    .filter(({ path }) => discoverable(path))
    .sort((a, b) => a.path < b.path ? -1 : a.path === b.path ? 0 : 1);
  const roots = new Map<string, SourceFile[]>();
  for (const { path, file } of sources) {
    if (file.name === 'SKILL.md') roots.set(path.slice(0, -file.name.length), []);
  }
  // The closest manifest owns a file, even if another skill contains that package.
  for (const { path, file } of sources) {
    const parts = path.split('/');
    parts.pop();
    for (;;) {
      const root = parts.length ? parts.join('/') + '/' : '';
      const files = roots.get(root);
      if (files) {
        const relative = path.slice(root.length);
        if (file.name !== 'SKILL.md' && !relative.split('/').some((part) => part.startsWith('.'))) files.push({ file, path: relative });
        break;
      }
      if (!parts.length) break;
      parts.pop();
    }
  }
  const packages: SkillPackage[] = [];
  for (const { file, path } of sources) {
    if (file.name !== 'SKILL.md') continue;
    const files = roots.get(path.slice(0, -file.name.length))!;
    const item: SkillPackage = { path, files, name: '', text: '', description: '', problem: '' };
    packages.push(item);
    if (file.size > SKILL_TEXT_BYTES) {
      item.problem = t('agent_files.longer_than', { bytes: SKILL_TEXT_BYTES.toLocaleString('en-GB') });
      continue;
    }
    try {
      item.text = utf8(new Uint8Array(await file.arrayBuffer())) ?? '';
      const meta = skillMetadata(item.text);
      if (!meta) item.problem = t('agent_files.import.metadata');
      else {
        Object.assign(item, meta);
        item.problem = skillNameShaped(meta.name) ? problemWith(files, file.size) : t('agent_files.skill.name_shape');
      }
    } catch { item.problem = t('agent_files.import.unreadable', { path }); }
  }
  return packages;
}

export async function readSkillFiles(item: SkillPackage): Promise<SkillFile[]> {
  return Promise.all(item.files.map(async ({ file, path }) => {
    const content = new Uint8Array(await file.arrayBuffer());
    // Browsers do not supply a trusted executable bit. It can be set in the skill editor.
    return { path, content, program: false } as SkillFile;
  }));
}
