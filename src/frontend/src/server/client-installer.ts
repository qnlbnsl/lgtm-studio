import { SAMPLE, isLoopbackHost } from './address';

// The server hands out the client installer and the client programs under /install/ when its image
// carries them (issue 1661). A server that was built without them answers 404, and a website that
// serves its own pages at that path answers with a page, so only a filled-in installer counts.

const scriptPath = '/install/lgtm-client.sh';
/** How long the dialog waits for the installer before it shows the build from a checkout. */
export const probeLimit = 5000;

// The installer's own rule for --server in deploy/install-client.sh: http or https, a host name or a
// bracketed IPv6 address, an optional port and a path of plain characters. Plain HTTP on the local
// network is a normal way to host, decided on 2026-12-06.
const installerAddress = /^https?:\/\/([A-Za-z0-9.-]+|\[[0-9A-Fa-f:]+\])(:[0-9]{1,5})?(\/[A-Za-z0-9._~/-]*)?$/;

/** True for an address that the installer accepts. */
export function installerAddressAllowed(url: string): boolean {
  return installerAddress.test(url);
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
  const address = new URL(url);
  const https = address.protocol === 'https:';
  const flags = [https ? '--proto =https' : '--proto =http'];
  // A loopback server is reached past the proxy variables, and localhost at 127.0.0.1 with its name
  // kept, as the installer's own downloads do.
  if (isLoopbackHost(address.hostname)) flags.push('--noproxy "*"');
  if (address.hostname.toLowerCase() === 'localhost') flags.push(`--resolve localhost:${address.port || (https ? '443' : '80')}:127.0.0.1`);
  const scheme = flags.join(' ');
  const script = 'f=$(mktemp) || exit; ' +
    `c=$(curl -q -fsSg ${scheme} --max-time 60 -w "%{http_code}" -o "$f" "$1${scriptPath}") && ` +
    'if [ "$c" = 200 ]; then bash "$f" --server "$1"; else echo "$1 answered HTTP $c." >&2; false; fi; ' +
    's=$?; rm -f "$f"; exit $s';
  return `sh -c '${script}' - ${shellArgument(url)}`;
}

/** Step 2's line: the program, then the address and the token, each as one shell argument. */
export function joinCommand(program: string, address: string, token: string): string {
  return `${program} join ${shellArgument(address)} ${shellArgument(token)}`;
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
