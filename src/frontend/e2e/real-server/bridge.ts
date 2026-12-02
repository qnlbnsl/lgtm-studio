// The global setup of the specs against the real Go server (issue 1887).
//
// The browser runs in a network namespace that holds only loopback, and the server runs outside it, beside its
// PostgreSQL. The test deploy/test/realserver serves the website and the server's calls on a Unix socket, which both
// sides can open. This setup listens on the server's own address inside the namespace and passes each connection on
// to that socket, so the page has the origin that the server admits and its session cookie.
import { connect, createServer, type Socket } from 'node:net';

export default async function bridge(): Promise<() => Promise<void>> {
  const socket = process.env.LGTM_REAL_SERVER_SOCKET;
  const port = Number(process.env.LGTM_REAL_SERVER_PORT);
  if (!socket || !Number.isInteger(port) || port <= 0) throw new Error('LGTM_REAL_SERVER_SOCKET and LGTM_REAL_SERVER_PORT must be set.');
  const open = new Set<Socket>();
  const server = createServer((incoming) => {
    const outgoing = connect(socket);
    for (const end of [incoming, outgoing]) {
      open.add(end);
      end.on('close', () => open.delete(end));
      end.on('error', () => { incoming.destroy(); outgoing.destroy(); });
    }
    incoming.pipe(outgoing).pipe(incoming);
  });
  await new Promise<void>((done, fail) => {
    server.once('error', fail);
    server.listen(port, '127.0.0.1', () => done());
  });
  return async () => {
    for (const end of open) end.destroy();
    await new Promise<void>((done) => server.close(() => done()));
  };
}
