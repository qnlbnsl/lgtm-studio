import directOnly from '@lgtm/api/importpaths/direct-only.json' with { type: 'json' };

/** A preview file belongs to its scanner group. Sample area cards can contain several groups. */
export function cardHoldsPath(cardPath: string, path: string, file = false): boolean {
  if (!cardPath) return false;
  if (cardPath === path || path.startsWith(cardPath + '/')) return true;
  if (path === 'Root') return file && !cardPath.includes('/');
  return cardPath.startsWith(path + '/') && (!directOnly.includes(path) || cardPath.lastIndexOf('/') === path.length);
}
