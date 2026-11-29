// The screen texts of the website, read from one catalog.
//
// Every text that a person reads on a screen, or hears from a screen reader, has a key in
// en.json. A key names its screen and its purpose, such as `auth.login.sign_in`.
// The catalog is bundled at build time, and a key that is not in it fails the type check.
//
// The catalog has two shapes of entry:
// - A string is one text. Named placeholders are written as `{name}`.
// - An object with the members `one` and `other` is a text with a number. The value `count`
//   picks the form with `Intl.PluralRules`, and `{count}` shows the number.
// A pair of tags, such as `<b>…</b>`, marks the words that a value wraps in an element, so a
// sentence with a bold word stays one whole sentence in the catalog.
//
// The website has one language. There is no language setting and no detection.
import type { ComponentChildren } from 'preact';
import en from './en.json' with { type: 'json' };

type Catalog = typeof en;
/** A key of the catalog. */
export type TextKey = keyof Catalog;
/** A key whose entry has a singular and a plural form. */
type CountKey = { [K in TextKey]: Catalog[K] extends string ? never : K }[TextKey];
/** A key whose entry is one string. */
type OneKey = Exclude<TextKey, CountKey>;

/** A value that a placeholder shows as text. Null, undefined and booleans show nothing, as in JSX. */
type Plain = string | number | bigint | boolean | null | undefined;
/** A value that a placeholder shows as an element, or a function that wraps the words between a pair of tags. */
type Rich = ComponentChildren | ((children: ComponentChildren) => ComponentChildren);

export function t(key: OneKey, values?: Record<string, Plain>): string;
export function t(key: CountKey, values: Record<string, Plain> & { count: number }): string;
export function t(key: OneKey, values: Record<string, Rich>): ComponentChildren;
export function t(key: CountKey, values: Record<string, Rich> & { count: number }): ComponentChildren;
export function t(key: TextKey, values?: Record<string, Rich>): ComponentChildren {
  const entry = en[key] as string | Record<string, string>;
  const text = typeof entry === 'string' ? entry : entry[forms.select(Number(values?.count))] ?? entry.other!;
  if (!values) return text;
  const parts = fill(text, values);
  return parts.length === 1 && typeof parts[0] === 'string' ? parts[0] : parts.length === 0 ? '' : parts;
}

const forms = new Intl.PluralRules('en');
const marks = /\{(\w+)\}|<(\w+)>|<\/(\w+)>/g;

/** Fills the placeholders and the tags of a text, and joins neighbouring strings. */
function fill(text: string, values: Record<string, Rich>): ComponentChildren[] {
  const stack: { name: string; parts: ComponentChildren[] }[] = [{ name: '', parts: [] }];
  const add = (part: ComponentChildren) => {
    const parts = stack[stack.length - 1]!.parts;
    if (typeof part === 'string' && typeof parts[parts.length - 1] === 'string') parts[parts.length - 1] += part;
    else if (part !== '') parts.push(part);
  };
  let at = 0;
  for (const match of text.matchAll(marks)) {
    add(text.slice(at, match.index));
    at = match.index + match[0].length;
    const [whole, name, open, close] = match;
    if (name !== undefined && name in values) add(shown(values[name] as ComponentChildren));
    else if (open !== undefined && typeof values[open] === 'function') stack.push({ name: open, parts: [] });
    else if (close !== undefined && stack.length > 1 && stack[stack.length - 1]!.name === close) {
      const inner = stack.pop()!.parts;
      add((values[close] as (children: ComponentChildren) => ComponentChildren)(inner.length === 1 ? inner[0] : inner));
    } else add(whole);
  }
  add(text.slice(at));
  return stack[0]!.parts;
}

/** A value as JSX shows it inside text. */
function shown(value: ComponentChildren): ComponentChildren {
  if (value == null || typeof value === 'boolean') return '';
  if (typeof value === 'number' || typeof value === 'bigint') return String(value);
  return value;
}
