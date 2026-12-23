// The rule by which a web request meets the endpoint that answers it, as the test server applies it.
//
// It follows src/contracts/webaddress/webaddress.go, which the Go runner and the Go server share: an address is
// written in one form, a variable part matches anything, and a prefix that only one side knows still meets by name.
// This file uses no file, no network and no Node API.

export type Quality = 'exact' | 'pattern' | 'name' | 'none';

const VARIABLE = ':x';
const HOLE = /\$\{[^}]*\}|\{[^}/]*\}|:[A-Za-z_][A-Za-z0-9_]*|<[^>/]*>|\[[^\]/]*\]|%[sdv]|\*+/g;

/** Writes the path of a web request in one form: no scheme, host, query or trailing slash, and every variable as ":x". */
export function normalAddress(address: string): string {
  let out = address.trim();
  const scheme = out.indexOf('://');
  if (scheme >= 0) {
    const rest = out.slice(scheme + 3);
    const slash = rest.indexOf('/');
    out = slash >= 0 ? rest.slice(slash) : '/';
  }
  const query = out.search(/[?#]/);
  if (query >= 0) out = out.slice(0, query);
  out = out.replace(HOLE, VARIABLE);
  if (!out.startsWith('/')) out = '/' + out;
  while (out.includes('//')) out = out.replaceAll('//', '/');
  if (out.length > 1 && out.endsWith('/')) out = out.slice(0, -1);
  return out;
}

const segments = (address: string): string[] => { const normal = normalAddress(address); return normal === '/' ? [] : normal.slice(1).split('/'); };

/** The parts of the address of a request, without a leading variable that holds the server's address. */
export function requestSegments(address: string): string[] {
  const parts = segments(address);
  while (parts.length > 1 && parts[0] === VARIABLE) parts.shift();
  return parts;
}

export interface Route { method: string; segments: string[]; subtree: boolean }

export function route(method: string, address: string): Route {
  const parts = segments(address);
  return { method: method.toUpperCase(), segments: parts, subtree: address.endsWith('/') && parts.length > 0 };
}

const agree = (a: string, b: string): boolean => !a || !b || a.toUpperCase() === b.toUpperCase() || a.toUpperCase() === 'ANY' || b.toUpperCase() === 'ANY';

function match(a: string[], b: string[]): { ok: boolean; fixed: number; exact: boolean } {
  let fixed = 0, exact = true;
  for (let i = 0; i < a.length; i++) {
    if (a[i] === b[i] && a[i] !== VARIABLE) fixed++;
    else if (a[i] === VARIABLE || b[i] === VARIABLE) exact = false;
    else return { ok: false, fixed: 0, exact: false };
  }
  return { ok: true, fixed, exact };
}

/** Whether a request reaches a route, and how well. A caller keeps the route of the highest rank. */
export function score(method: string, parts: string[], to: Route): { quality: Quality; rank: number } {
  const none = { quality: 'none' as const, rank: -1 };
  if (!parts.length || !to.segments.length || !agree(to.method, method)) return none;
  const ranked = (quality: Exclude<Quality, 'none'>, fixed: number) =>
    ({ quality, rank: { exact: 3000, pattern: 2000, name: 1000 }[quality] + fixed * 2 + (to.method && to.method === method.toUpperCase() ? 1 : 0) });
  const other = to.segments;
  if (to.subtree && parts.length > other.length) {
    const found = match(parts.slice(0, other.length), other);
    return found.ok && found.fixed === other.length ? ranked('pattern', found.fixed) : none;
  }
  if (other.length === parts.length) {
    const found = match(parts, other);
    return found.ok && found.fixed > 0 ? ranked(found.exact ? 'exact' : 'pattern', found.fixed) : none;
  }
  const [long, short] = other.length > parts.length ? [other, parts] : [parts, other];
  const extra = long.length - short.length;
  if (extra <= 3 && short.length >= 2) {
    const found = match(long.slice(extra), short);
    if (found.ok && found.fixed >= 2) return ranked('name', found.fixed);
  }
  return none;
}
