/**
 * A sprint's or a task's label in a text: the repository's letters, the project's code and a number, as in LS-A01-12.
 * A repository's letters may hold digits, as the allocator takes them from the repository's name. A project's code
 * is letters and two digits, or ZZZ for the internal project that holds the repository's agent (issue 1627).
 */
export const LABEL_IN_TEXT = /\b([A-Z0-9]{2,}-(?:[A-Z]+\d{2}|ZZZ)-\d+)\b/g;

/** The labels that a text names, in order. */
export function labelsIn(text: string): string[] {
  return Array.from(text.matchAll(LABEL_IN_TEXT), (m) => m[1]!);
}
