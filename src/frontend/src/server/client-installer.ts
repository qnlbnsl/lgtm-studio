import { SAMPLE, isLoopbackHost } from './address';

// The server hands out the client installer and the client programs under /install/ when its image
// carries them (issue 1661). A server that was built without them answers 404, and a website that
// serves its own pages at that path answers with a page, so only a filled-in installer counts.

const scriptPath = '/install/lgtm-client.sh';
/** How long the dialog waits for the installer before it shows the build from a checkout. */
export const probeLimit = 5000;

/** True for an https address, or an http address of this computer's loopback. */
export function installerAddressAllowed(url: string): boolean {
  try {
    const address = new URL(url);
    return address.protocol === 'https:' || (address.protocol === 'http:' && isLoopbackHost(address.hostname));
  } catch {
    return false;
  }
}

/** One argument of a POSIX shell: single quotes, with each single quote closed, escaped and reopened. */
export function shellArgument(value: string): string {
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

/**
 * The one line that installs the client. The address is one quoted argument of sh. curl reads no
 * configuration file, globs nothing, follows no redirect, uses only the address's scheme and, on
 * loopback, no proxy; it writes the installer into a temporary file within a time limit, and Bash
 * runs that file only after an answer of 200. A failed fetch fails the line with curl's message.
 */
export function installCommand(url: string): string {
  const scheme = new URL(url).protocol === 'https:' ? '--proto =https' : '--proto =http --noproxy "*"';
  const script = 'f=$(mktemp) || exit; ' +
    `c=$(curl -q -fsSg ${scheme} --max-time 60 -w "%{http_code}" -o "$f" "$1${scriptPath}") && ` +
    'if [ "$c" = 200 ]; then bash "$f" --server "$1"; else echo "$1 answered HTTP $c." >&2; false; fi; ' +
    's=$?; rm -f "$f"; exit $s';
  return `sh -c '${script}' - ${shellArgument(url)}`;
}

/** The command that fetches the installer from the server and runs it, or null without one. */
export async function clientInstallCommand(url: string, signal?: AbortSignal): Promise<string | null> {
  if (url === SAMPLE || !installerAddressAllowed(url)) return null;
  const stop = new AbortController();
  const timer = setTimeout(() => stop.abort(), probeLimit);
  const abort = () => stop.abort();
  signal?.addEventListener('abort', abort);
  try {
    const response = await fetch(url + scriptPath, { credentials: 'omit', cache: 'no-store', redirect: 'error', signal: stop.signal });
    if (!response.ok) return null;
    const script = await response.text();
    if (!script.startsWith('#!') || !/^served_sha256='[^']+'$/m.test(script)) return null;
    return installCommand(url);
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', abort);
  }
}
