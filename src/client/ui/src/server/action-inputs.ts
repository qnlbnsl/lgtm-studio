import type { DispatchInput } from '@lgtm/api/actions';

export type DispatchValues = Record<string, string | number | boolean>;

export function dispatchDefault(field: DispatchInput): string {
  const choice = field.defaultValue?.kind;
  switch (choice?.case) {
    case 'stringValue':
    case 'numberValue':
    case 'boolValue':
      return String(choice.value);
    default:
      return '';
  }
}

export function dispatchValues(fields: DispatchInput[], form: FormData): DispatchValues {
  const entries: [string, string | boolean | number][] = [];
  for (const { name, type, defaultValue } of fields) {
    const value = form.get(name);
    if (typeof value !== 'string') continue;
    if (value === '' && (!defaultValue || type === 'boolean' || type === 'number' || type === 'choice')) continue;
    entries.push([name, type === 'boolean' ? value === 'true' : type === 'number' ? Number(value) : value]);
  }
  return Object.fromEntries(entries);
}
