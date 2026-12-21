// Which cards of the map a tracked path reaches. Nothing here imports the website.

/** True when a card of the map stands for a path, or for something above or below it. */
export function cardHoldsPath(cardPath: string, path: string): boolean {
  return !!cardPath && (cardPath === path || path.startsWith(cardPath + '/') || cardPath.startsWith(path + '/'));
}
