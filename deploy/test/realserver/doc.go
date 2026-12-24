// Package realserver runs browser specs of the website against the real Go server (issue 1887).
//
// Its one test, TestRealServerBrowser, starts for each spec file the server with a disposable
// PostgreSQL database, a real runner whose agents run the stand-in of src/server/integration/link/testdata/stand-in,
// and the built website on the server's own loopback address. It then runs the spec with Playwright
// in a network namespace that holds only loopback. The script deploy/test/browser-real-server.sh
// builds the website and starts the test inside deploy/test/with-postgres.sh.
//
// PostgreSQL listens on the host's loopback, and the browser runs in a namespace of its own, so the
// two cannot meet on one loopback address. The test therefore serves the website, the server's calls
// and its own controls on a Unix socket, which both namespaces can open. Inside the namespace, the
// spec's global setup listens on the server's own address and passes each connection on to that
// socket, so the browser sees the origin that the server expects.
package realserver
