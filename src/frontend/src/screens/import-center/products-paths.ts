// Tracked paths in the text of a product, and which cards of the map they reach. Nothing here imports the website.

/** A tracked path inside a sentence: at least one folder, no spaces, written with or without code marks. */
const PATH = /(?<![\w./@-])(?:\.{0,2}\/)?[\w@.-]+(?:\/[\w@.-]+)+\/?(?![\w@-])/g;

/** The tracked paths that a sentence names, each once, in order. A web address is not a path. */
export function pathsOf(text: string): string[] {
  const found: string[] = [];
  for (const match of text.replace(/https?:\/\/\S+/g, ' ').matchAll(PATH)) {
    const path = match[0].replace(/^\.?\//, '').replace(/\/$/, '').replace(/\.$/, '');
    if (path && !found.includes(path)) found.push(path);
  }
  return found;
}

/** True when a card of the map stands for a path, or for something above or below it. */
export function cardHoldsPath(cardPath: string, path: string): boolean {
  return !!cardPath && (cardPath === path || path.startsWith(cardPath + '/') || cardPath.startsWith(path + '/'));
}
