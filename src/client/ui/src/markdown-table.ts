// Split Markdown rows without treating a pipe inside inline code or an escaped
// pipe as a column boundary. A missing outer pipe is valid on either side.
export function tableCells(line: string): string[] | undefined {
  if (!line.includes('|')) return;
  const cells: string[] = [];
  let cell = '';
  let separator = false;
  const row = line.trim();
  for (let i = 0; i < row.length; i++) {
    const ch = row[i]!;
    if (ch === '\\' && row[i + 1] === '|') {
      cell += '|';
      i++;
    } else if (ch === '`') {
      const end = row.indexOf('`', i + 1);
      if (end < 0) cell += ch;
      else {
        cell += row.slice(i, end + 1).replaceAll('\\|', '|');
        i = end;
      }
    } else if (ch === '|') {
      separator = true;
      if (i !== 0) cells.push(cell.trim());
      cell = '';
    } else cell += ch;
  }
  if (!separator) return;
  if (cell) cells.push(cell.trim());
  return cells.length ? cells : undefined;
}

export function tableHeader(line: string, next?: string) {
  if (!next?.includes('|') || !next.includes('-')) return;
  const rules = tableCells(next);
  if (!rules?.every(rule => /^:?-+:?$/.test(rule))) return;
  const labels = tableCells(line);
  if (!labels || labels.length !== rules.length) return;
  const align = rules.map(rule => rule.endsWith(':') ? (rule.startsWith(':') ? 'center' : 'right') : 'left');
  return { labels, align };
}
