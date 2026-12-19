// The sample graphs of the mock Architecture service.
//
// `docksideModel` is a small made-up product, written by hand as data: a website, a server and a
// worker that share one database. A shop team uploads the catalogue file of a supplier, reviews
// its rows and approves the import. The model has nested areas, an area large enough to be grouped
// into folders, a generated area of several hundred files, stores, externals, every status, four
// flows and seven findings. `fieldnotesModel` is a small unrelated program with one process.
// `noticesModel` is a small service of its own repository that answers the one request of Dockside
// that no endpoint of Dockside answers, and handles the one remote procedure that Dockside calls
// through its copy of the Notices contract, so that a combined view of the two has links to draw.
//
// Nothing here describes a real repository.
import { ArchitectureAreaKind as AreaKind, ArchitectureLinkKind as LinkKind, ArchitectureStatus as Status } from '@lgtm/api/architecture';
import { graphBuilder, sym, type GraphModel } from './architecture-graph.ts';

/** The made-up product with three processes. */
export function docksideModel(): GraphModel {
  const b = graphBuilder({
    title: 'Dockside',
    summary: 'A shop team uploads the catalogue file of a supplier, reviews its rows and approves the import. A website, a server and a worker share one database.',
    branch: 'main',
  });
  const { model } = b;
  const file = (path: string) => 'f:' + path;
  const call = (from: [string, string], to: [string, string], line: number, label = '') =>
    b.link(sym(...from), sym(...to), LinkKind.CALL, { line, label: label || to[1] });
  const imports = (from: string, to: string, line: number) => b.link(file(from), file(to), LinkKind.IMPORT, { line });

  model.processes = [
    { id: 'web', label: 'Website', kind: 'website', entryPath: 'web/src/main.tsx' },
    { id: 'server', label: 'Server', kind: 'server', entryPath: 'server/cmd/server/main.go' },
    { id: 'worker', label: 'Import worker', kind: 'worker', entryPath: 'worker/cmd/worker/main.go' },
  ];

  // ---- the website ----------------------------------------------------------------------------
  b.area('web', '', 'Website', AreaKind.INTERFACE, 'The screens that the shop team uses in a browser.', {
    process: 'web', path: 'web', entry: true,
    technical: 'A Preact single-page application built with Vite that renders every route in the browser and calls the server over fetch with JSON.',
    details: 'The website is one page that draws every screen itself.\n\nIt keeps no state of its own beyond what the server returned. Every change goes through the calls in “Calls to the server”.',
  });
  b.file('web', 'web/src/main.tsx', 'Website start', 'Starts the website and draws the router.', 38, { entry: true });
  b.symbol('web/src/main.tsx', 'start', 'function', 12, 'Mounts the router into the page.', { entry: true });
  b.file('web', 'web/src/router.tsx', 'Screen router', 'Chooses the screen for the address in the browser.', 74);
  b.symbol('web/src/router.tsx', 'routes', 'constant', 9, 'The addresses of the screens.');
  b.symbol('web/src/router.tsx', 'Router', 'component', 31, 'Draws the screen of the current address.');

  b.area('web.imports', 'web', 'Import review', AreaKind.FEATURE, 'The screens where a person uploads, reviews and approves an import.', {
    path: 'web/src/screens',
    details: 'A person uploads a file, looks at the rows that the server read from it, and approves or rejects the import.\n\nApproval is the only step that changes the catalogue, and it happens on the server.',
  });
  b.file('web.imports', 'web/src/screens/import-review.tsx', 'Import review screen', 'Shows the rows of one import and the Approve and Reject buttons.', 640, { entry: true });
  b.symbol('web/src/screens/import-review.tsx', 'ImportReview', 'component', 24, 'The screen of one import.');
  b.symbol('web/src/screens/import-review.tsx', 'ApproveButton', 'component', 96, 'The button that approves the import.');
  b.symbol('web/src/screens/import-review.tsx', 'onApprove', 'function', 131, 'Sends the approval and applies the reply.');
  b.symbol('web/src/screens/import-review.tsx', 'RowTable', 'component', 160, 'The table of the rows that the server read.');
  b.file('web.imports', 'web/src/screens/import-list.tsx', 'Import list screen', 'Lists the imports and their state.', 142, { entry: true });
  b.symbol('web/src/screens/import-list.tsx', 'ImportList', 'component', 18, 'The list of imports.');
  b.symbol('web/src/screens/import-list.tsx', 'loadImports', 'function', 52, 'Reads the imports from the server.');
  b.file('web.imports', 'web/src/screens/import-upload.tsx', 'Upload screen', 'Takes the catalogue file of a supplier and sends it to the server.', 118, { entry: true });
  b.symbol('web/src/screens/import-upload.tsx', 'ImportUpload', 'component', 16, 'The screen with the drop area.');
  b.symbol('web/src/screens/import-upload.tsx', 'onDrop', 'function', 58, 'Sends the dropped file.');
  b.file('web.imports', 'web/src/state/imports.ts', 'Import state', 'Holds the imports that the server returned.', 88);
  b.symbol('web/src/state/imports.ts', 'importsStore', 'constant', 9, 'The imports in memory.');
  b.symbol('web/src/state/imports.ts', 'applyApproval', 'function', 41, 'Marks one import as approved from the reply of the server.');
  b.symbol('web/src/state/imports.ts', 'setRows', 'function', 63, 'Replaces the rows of one import.');

  b.area('web.catalog', 'web', 'Catalogue screens', AreaKind.FEATURE, 'The screens that list the products and show one product.', { path: 'web/src/screens' });
  b.file('web.catalog', 'web/src/screens/product-list.tsx', 'Product list screen', 'Lists the products of the catalogue.', 131, { entry: true });
  b.symbol('web/src/screens/product-list.tsx', 'ProductList', 'component', 15, 'The list of products.');
  b.symbol('web/src/screens/product-list.tsx', 'loadProducts', 'function', 47, 'Reads the products from the server.');
  b.file('web.catalog', 'web/src/screens/product-detail.tsx', 'Product screen', 'Shows one product and the import that last changed it.', 97, { entry: true });
  b.symbol('web/src/screens/product-detail.tsx', 'ProductDetail', 'component', 13, 'The screen of one product.');

  b.area('web.session', 'web', 'Sign-in screens', AreaKind.FEATURE, 'The sign-in screen and the session that the website remembers.', { path: 'web/src' });
  b.file('web.session', 'web/src/screens/sign-in.tsx', 'Sign-in screen', 'Asks for the work account and signs the person in.', 84, { entry: true });
  b.symbol('web/src/screens/sign-in.tsx', 'SignIn', 'component', 11, 'The sign-in form.');
  b.symbol('web/src/screens/sign-in.tsx', 'onSubmit', 'function', 39, 'Sends the sign-in.');
  // A static screen: it draws pieces of the kit and makes no request, so it has no walkthrough.
  b.file('web.session', 'web/src/screens/help.tsx', 'Help screen', 'Explains how an import is checked, with the pages of the guide.', 52, { entry: true });
  b.symbol('web/src/screens/help.tsx', 'Help', 'component', 8, 'The pages of the guide.');
  b.file('web.session', 'web/src/state/session.ts', 'Session state', 'Remembers who is signed in.', 46);
  b.symbol('web/src/state/session.ts', 'sessionStore', 'constant', 7, 'The signed-in person.');
  b.symbol('web/src/state/session.ts', 'requireSession', 'function', 22, 'Sends a person without a session to the sign-in screen.');

  b.area('web.api', 'web', 'Calls to the server', AreaKind.LIBRARY, 'One function for each request that the website sends to the server.', {
    path: 'web/src/api', details: 'Every request of the website passes through `request` in client.ts, which adds the session and turns a refusal into an error.',
  });
  b.file('web.api', 'web/src/api/client.ts', 'Request helper', 'Sends one request and reads its reply.', 61);
  b.symbol('web/src/api/client.ts', 'ApiError', 'type', 6, 'A refusal of the server.');
  b.symbol('web/src/api/client.ts', 'request', 'function', 14, 'Sends one request with the session.');
  b.file('web.api', 'web/src/api/imports.ts', 'Import requests', 'The requests about imports.', 79);
  b.symbol('web/src/api/imports.ts', 'listImports', 'function', 11, 'Asks for the list of imports.');
  b.symbol('web/src/api/imports.ts', 'getImport', 'function', 22, 'Asks for one import and its rows.');
  b.symbol('web/src/api/imports.ts', 'uploadImport', 'function', 33, 'Sends a catalogue file.');
  b.symbol('web/src/api/imports.ts', 'approveImport', 'function', 48, 'Asks the server to approve one import.');
  b.symbol('web/src/api/imports.ts', 'rejectImport', 'function', 61, 'Asks the server to reject one import.');
  b.file('web.api', 'web/src/api/products.ts', 'Product requests', 'The requests about products.', 34);
  b.symbol('web/src/api/products.ts', 'listProducts', 'function', 9, 'Asks for the products.');
  b.symbol('web/src/api/products.ts', 'getProduct', 'function', 19, 'Asks for one product.');
  b.file('web.api', 'web/src/api/session.ts', 'Session requests', 'The requests that sign a person in and out.', 31);
  b.symbol('web/src/api/session.ts', 'signIn', 'function', 8, 'Signs the person in.');
  b.symbol('web/src/api/session.ts', 'signOut', 'function', 20, 'Ends the session.');

  b.area('web.ui', 'web', 'Shared interface kit', AreaKind.LIBRARY, 'The buttons, fields, tables and layout pieces that every screen uses.', { path: 'web/src/ui' });
  b.file('web.ui', 'web/src/ui/index.ts', 'Kit index', 'Names every piece of the kit in one place.', 44);
  const kit: Record<string, string[]> = {
    buttons: ['button', 'icon-button', 'split-button', 'toggle', 'link-button', 'button-row'],
    forms: ['field', 'text-input', 'select', 'checkbox', 'radio-group', 'file-drop', 'form-row', 'validation'],
    tables: ['table', 'table-head', 'table-row', 'pager', 'sort-control', 'empty-rows'],
    layout: ['page', 'sidebar', 'top-bar', 'split', 'stack', 'panel'],
    feedback: ['toast', 'banner', 'spinner', 'progress', 'confetti'],
  };
  for (const [folder, names] of Object.entries(kit)) for (const [at, name] of names.entries()) {
    const path = `web/src/ui/${folder}/${name}.tsx`;
    const label = name.split('-').map((word) => word[0]!.toUpperCase() + word.slice(1)).join('');
    b.file('web.ui', path, label, `The ${name.replaceAll('-', ' ')} of the kit.`, 28 + ((at * 17 + folder.length * 5) % 60));
    b.symbol(path, label, 'component', 6, `Draws the ${name.replaceAll('-', ' ')}.`);
    if (name !== 'confetti') imports('web/src/ui/index.ts', path, 3 + at);
  }
  for (const screen of ['import-review', 'import-list', 'import-upload', 'product-list', 'product-detail', 'sign-in']) imports(`web/src/screens/${screen}.tsx`, 'web/src/ui/index.ts', 3);
  imports('web/src/screens/help.tsx', 'web/src/ui/layout/page.tsx', 2);
  imports('web/src/screens/help.tsx', 'web/src/ui/layout/panel.tsx', 3);

  b.area('web.lab', 'web', 'Bulk approval trial', AreaKind.FEATURE, 'A trial of approving many imports at once. No screen links to it.', { status: Status.EXPERIMENT, path: 'web/src/lab' });
  b.file('web.lab', 'web/src/lab/bulk-approve.tsx', 'Bulk approval screen', 'Approves every import of a supplier with one press.', 91);
  b.symbol('web/src/lab/bulk-approve.tsx', 'BulkApprove', 'component', 14, 'The trial screen.');
  b.file('web.lab', 'web/src/lab/flags.ts', 'Trial switches', 'Says which trials are on.', 19);

  // ---- the server -----------------------------------------------------------------------------
  b.area('server', '', 'Server', AreaKind.SERVICE, 'Answers the requests of the website and owns the rules of an import.', {
    process: 'server', path: 'server', entry: true,
    technical: 'A Go service with net/http handlers that validates each request and writes PostgreSQL through sqlc, and hands slow work to the worker over a Redis queue.',
    details: 'The server is the only program that the website talks to.\n\nIt checks each request, applies the rules of an import and writes the result to the database. Slow work is left to the worker through a queue.',
  });
  b.file('server', 'server/cmd/server/main.go', 'Server start', 'Reads the settings, opens the database and starts listening.', 57, { entry: true });
  b.symbol('server/cmd/server/main.go', 'main', 'function', 18, 'Starts the server.', { entry: true });
  b.file('server', 'server/config/config.go', 'Settings', 'Reads the settings from the environment.', 63);
  b.symbol('server/config/config.go', 'Load', 'function', 21, 'Reads and checks the settings.');

  b.area('server.http', 'server', 'Request handlers', AreaKind.FEATURE, 'One handler for each address that the server answers.', { path: 'server/http', entry: true });
  b.file('server.http', 'server/http/routes.go', 'Addresses', 'Names every address and the handler that answers it.', 58, { entry: true });
  b.symbol('server/http/routes.go', 'Routes', 'function', 16, 'Registers the handlers.');
  const address = (method: string, path: string, line: number, summary: string, handler: [string, string]) => {
    const id = b.endpoint('server/http/routes.go', method, path, line, summary);
    b.link(id, sym(...handler), LinkKind.CALL, { path: 'server/http/routes.go', line, label: handler[1], note: 'The address is registered with its handler.' });
    return id;
  };
  // The handlers gained the bulk approval after the agent described them.
  b.file('server.http', 'server/http/imports.go', 'Import handlers', 'Answers the requests about imports.', 171, {
    outdated: true, describedBy: 'agent',
    technical: 'net/http handlers that decode JSON, check the session cookie and call the import service, mapping its errors to status codes.',
  });
  b.symbol('server/http/imports.go', 'handleListImports', 'function', 22, 'Answers the list of imports.');
  b.symbol('server/http/imports.go', 'handleUpload', 'function', 41, 'Takes an uploaded file.');
  b.symbol('server/http/imports.go', 'handleGetImport', 'function', 74, 'Answers one import and its rows.');
  b.symbol('server/http/imports.go', 'handleApprove', 'function', 96, 'Approves one import and answers its new state.');
  b.symbol('server/http/imports.go', 'handleReject', 'function', 131, 'Rejects one import.');
  b.file('server.http', 'server/http/products.go', 'Product handlers', 'Answers the requests about products.', 83);
  b.symbol('server/http/products.go', 'handleListProducts', 'function', 17, 'Answers the products.');
  b.symbol('server/http/products.go', 'handleGetProduct', 'function', 38, 'Answers one product.');
  b.symbol('server/http/products.go', 'handleProductHistory', 'function', 59, 'Answers the imports that changed one product.');
  b.file('server.http', 'server/http/session.go', 'Session handlers', 'Signs a person in and out.', 66);
  b.symbol('server/http/session.go', 'handleSignIn', 'function', 15, 'Starts a session.');
  b.symbol('server/http/session.go', 'handleSignOut', 'function', 44, 'Ends a session.');
  b.file('server.http', 'server/http/middleware.go', 'Request checks', 'Checks the session of a request and writes the request log.', 52);
  b.symbol('server/http/middleware.go', 'requireSession', 'function', 13, 'Refuses a request without a session.');
  const listImportsAt = address('GET', '/api/imports', 22, 'Lists the imports.', ['server/http/imports.go', 'handleListImports']);
  const uploadAt = address('POST', '/api/imports', 23, 'Takes the catalogue file of a supplier.', ['server/http/imports.go', 'handleUpload']);
  const getImportAt = address('GET', '/api/imports/{id}', 24, 'Returns one import and its rows.', ['server/http/imports.go', 'handleGetImport']);
  const approveAt = address('POST', '/api/imports/{id}/approve', 25, 'Approves one import.', ['server/http/imports.go', 'handleApprove']);
  const rejectAt = address('POST', '/api/imports/{id}/reject', 26, 'Rejects one import.', ['server/http/imports.go', 'handleReject']);
  const listProductsAt = address('GET', '/api/products', 28, 'Lists the products.', ['server/http/products.go', 'handleListProducts']);
  const getProductAt = address('GET', '/api/products/{id}', 29, 'Returns one product.', ['server/http/products.go', 'handleGetProduct']);
  address('GET', '/api/products/{id}/history', 30, 'Returns the imports that changed one product.', ['server/http/products.go', 'handleProductHistory']);
  const signInAt = address('POST', '/api/session', 32, 'Signs a person in.', ['server/http/session.go', 'handleSignIn']);
  const signOutAt = address('DELETE', '/api/session', 33, 'Signs a person out.', ['server/http/session.go', 'handleSignOut']);

  b.area('server.imports', 'server', 'Import rules', AreaKind.FEATURE, 'Decides whether an import may be received, approved or rejected.', {
    path: 'server/imports', details: 'An import moves from received to reviewed to approved or rejected.\n\nApproval marks the import and queues one job. The worker applies the rows later, so the reply does not wait for a large file.',
  });
  b.file('server.imports', 'server/imports/approve.go', 'Approval', 'Approves an import and queues the job that applies it.', 94);
  b.symbol('server/imports/approve.go', 'Approve', 'function', 21, 'Marks the import as approved and queues its job.');
  b.symbol('server/imports/approve.go', 'checkReviewable', 'function', 58, 'Refuses an import that is not waiting for review.');
  b.file('server.imports', 'server/imports/upload.go', 'Receiving a file', 'Keeps the uploaded file and reads its rows.', 112);
  b.symbol('server/imports/upload.go', 'Receive', 'function', 19, 'Stores the file and saves its rows.');
  b.symbol('server/imports/upload.go', 'sniffFormat', 'function', 64, 'Finds the format of the file.');
  b.file('server.imports', 'server/imports/reject.go', 'Rejection', 'Rejects an import with a reason.', 41);
  b.symbol('server/imports/reject.go', 'Reject', 'function', 14, 'Marks the import as rejected.');
  b.file('server.imports', 'server/imports/types.go', 'Import types', 'The shapes of an import and of a row.', 71);
  b.symbol('server/imports/types.go', 'Import', 'type', 8, 'One import.');
  b.symbol('server/imports/types.go', 'Row', 'type', 31, 'One row of an import.');

  b.area('server.catalog', 'server', 'Catalogue rules', AreaKind.FEATURE, 'Reads the products and the history of their changes.', { path: 'server/catalog' });
  b.file('server.catalog', 'server/catalog/products.go', 'Products', 'Lists products and finds the import that changed one.', 86);
  b.symbol('server/catalog/products.go', 'List', 'function', 15, 'Lists the products.');
  b.symbol('server/catalog/products.go', 'Get', 'function', 33, 'Reads one product.');
  b.symbol('server/catalog/products.go', 'History', 'function', 52, 'Reads the imports that changed one product.');

  b.area('server.auth', 'server', 'Sign-in and sessions', AreaKind.FEATURE, 'Checks a work account with the identity provider and keeps sessions.', { path: 'server/auth' });
  b.file('server.auth', 'server/auth/session.go', 'Sessions', 'Creates and checks sessions.', 77);
  b.symbol('server/auth/session.go', 'SignIn', 'function', 18, 'Checks the account and creates a session.');
  b.symbol('server/auth/session.go', 'Verify', 'function', 49, 'Finds the session of a request.');
  b.file('server.auth', 'server/auth/oidc.go', 'Identity provider', 'Exchanges a sign-in code for the identity of the person.', 68);
  b.symbol('server/auth/oidc.go', 'exchangeCode', 'function', 24, 'Asks the identity provider who signed in.');

  // ---- the worker -----------------------------------------------------------------------------
  b.area('worker', '', 'Import worker', AreaKind.WORKER, 'Applies approved imports to the catalogue in the background.', {
    process: 'worker', path: 'worker', entry: true,
    details: 'The worker takes one job at a time from the queue.\n\nIt reads the rows of the import, writes the products and tells the reviewer by email. A job that fails stays in the queue and is tried again.',
  });
  b.file('worker', 'worker/cmd/worker/main.go', 'Worker start', 'Opens the database and starts the loop.', 41, { entry: true });
  b.symbol('worker/cmd/worker/main.go', 'main', 'function', 14, 'Starts the worker.', { entry: true });
  b.file('worker', 'worker/loop.go', 'Job loop', 'Claims jobs from the queue, one after the other.', 73);
  b.symbol('worker/loop.go', 'Run', 'function', 17, 'Claims the next job and runs it.');
  b.file('worker', 'worker/apply.go', 'Applying an import', 'Turns the rows of an approved import into products.', 129);
  b.symbol('worker/apply.go', 'applyImport', 'function', 24, 'Applies one approved import.');
  b.symbol('worker/apply.go', 'mapRow', 'function', 71, 'Turns one row into a product.');
  b.file('worker', 'worker/notify.go', 'Telling the reviewer', 'Sends an email when an import was applied.', 48);
  b.symbol('worker/notify.go', 'notifyReviewer', 'function', 15, 'Sends the email.');
  b.file('worker', 'worker/cleanup.go', 'Nightly cleanup', 'Removes the rows of imports that were rejected long ago.', 39, { entry: true });
  b.symbol('worker/cleanup.go', 'sweepStale', 'function', 12, 'Runs every night.', { entry: true });

  // ---- the stored state -----------------------------------------------------------------------
  b.area('store', '', 'Stored state', AreaKind.DATA, 'The database tables, the queue and the code that reads and writes them.', {
    path: 'store', details: 'The server and the worker both use this package. No other code talks to the database.',
  });
  const tables: [string, string, string, string][] = [
    ['imports', 'table', 'Imports table', 'One row for each import, with its state.'],
    ['import_rows', 'table', 'Import rows table', 'The rows that the server read from an uploaded file.'],
    ['products', 'table', 'Products table', 'The catalogue.'],
    ['sessions', 'table', 'Sessions table', 'The sessions of signed-in people.'],
    ['import_jobs', 'queue', 'Import jobs queue', 'One job for each approved import that waits to be applied.'],
  ];
  tables.forEach(([name, kind, label, summary], at) => b.store('store', name, kind, label, summary, { path: 'store/schema.sql', line: 4 + at * 14 }));
  b.file('store', 'store/db.go', 'Database connection', 'Opens the database and runs the migrations.', 58);
  b.symbol('store/db.go', 'Open', 'function', 16, 'Opens the database.');
  b.file('store', 'store/imports.go', 'Import records', 'Reads and writes imports and their rows.', 148);
  for (const [name, line, summary, table, write] of [
    ['InsertImport', 14, 'Saves a new import.', 'imports', true], ['GetImport', 33, 'Reads one import.', 'imports', false], ['ListImports', 51, 'Lists the imports.', 'imports', false],
    ['MarkApproved', 72, 'Sets an import to approved.', 'imports', true], ['MarkRejected', 91, 'Sets an import to rejected.', 'imports', true],
    ['InsertRows', 108, 'Saves the rows of an import.', 'import_rows', true], ['ListRows', 127, 'Reads the rows of an import.', 'import_rows', false],
  ] as const) {
    b.symbol('store/imports.go', name, 'function', line, summary);
    b.link(sym('store/imports.go', name), 't:' + table, write ? LinkKind.STORE_WRITE : LinkKind.STORE_READ, { line: line + 4, label: write ? 'writes' : 'reads' });
  }
  b.file('store', 'store/products.go', 'Product records', 'Reads and writes products.', 97);
  for (const [name, line, summary, write] of [['ListProducts', 12, 'Lists the products.', false], ['GetProduct', 29, 'Reads one product.', false], ['UpsertProducts', 46, 'Adds or changes products.', true]] as const) {
    b.symbol('store/products.go', name, 'function', line, summary);
    b.link(sym('store/products.go', name), 't:products', write ? LinkKind.STORE_WRITE : LinkKind.STORE_READ, { line: line + 5, label: write ? 'writes' : 'reads' });
  }
  b.file('store', 'store/sessions.go', 'Session records', 'Reads and writes sessions.', 52);
  b.symbol('store/sessions.go', 'CreateSession', 'function', 11, 'Saves a new session.');
  b.symbol('store/sessions.go', 'FindSession', 'function', 30, 'Finds a session by its key.');
  b.link(sym('store/sessions.go', 'CreateSession'), 't:sessions', LinkKind.STORE_WRITE, { line: 16, label: 'writes' });
  b.link(sym('store/sessions.go', 'FindSession'), 't:sessions', LinkKind.STORE_READ, { line: 34, label: 'reads' });
  b.file('store', 'store/queue.go', 'Job queue', 'Adds jobs to the queue and hands them out.', 81);
  b.symbol('store/queue.go', 'Enqueue', 'function', 13, 'Adds one job.');
  b.symbol('store/queue.go', 'Claim', 'function', 34, 'Hands the oldest waiting job to one worker.');
  b.link(sym('store/queue.go', 'Enqueue'), 't:import_jobs', LinkKind.QUEUE, { line: 19, label: 'publishes' });
  b.link(sym('store/queue.go', 'Claim'), 't:import_jobs', LinkKind.QUEUE, { line: 41, label: 'claims' });
  b.file('store', 'store/schema.sql', 'Schema', 'The tables and the queue as the database holds them.', 92);
  b.file('store', 'store/migrations/0001_init.sql', 'First migration', 'Creates the tables.', 64);
  b.file('store', 'store/migrations/0002_queue.sql', 'Queue migration', 'Creates the queue of import jobs.', 23);

  // ---- the contract ---------------------------------------------------------------------------
  b.area('contract', '', 'Request contract', AreaKind.CONTRACT, 'The shapes of the requests that the website and the server exchange.', { path: 'api' });
  b.file('contract', 'api/requests.proto', 'Request shapes', 'The source of the shapes.', 118);
  b.file('contract', 'api/generate.sh', 'Generator script', 'Writes the generated shapes for both sides.', 17, { status: Status.TOOLING });
  b.file('contract', 'web/src/api/gen/types.ts', 'Generated shapes for the website', 'Written by the generator. Do not edit.', 204, { status: Status.GENERATED });
  b.file('contract', 'server/http/gen/types.go', 'Generated shapes for the server', 'Written by the generator. Do not edit.', 231, { status: Status.GENERATED });

  // ---- the supplier adapters: a generated area of several hundred files -------------------------
  b.area('adapters', '', 'Supplier file adapters', AreaKind.LIBRARY, 'Reads the file formats of each supplier into the same rows.', {
    path: 'adapters', details: 'Each supplier sends its catalogue in its own layout.\n\nOne folder for each supplier maps that layout onto the shared row. The formats folder reads the many spellings of a table file.',
  });
  b.file('adapters', 'adapters/registry.go', 'Adapter registry', 'Finds the adapter for a supplier and a format.', 96);
  b.symbol('adapters/registry.go', 'ParserFor', 'function', 18, 'Returns the adapter of one supplier.');
  b.symbol('adapters/registry.go', 'Formats', 'function', 61, 'Lists the formats that can be read.');
  b.file('adapters', 'adapters/core/row.go', 'Shared row', 'The row that every adapter produces.', 47);
  b.symbol('adapters/core/row.go', 'Row', 'type', 9, 'One row of a catalogue file.');
  b.file('adapters', 'adapters/core/errors.go', 'Adapter errors', 'The errors that an adapter reports for a row.', 29);
  const suppliers = ['acorn', 'birchline', 'cobalt', 'delmar', 'everfield', 'fennel', 'granite', 'harlow', 'ironwood', 'juniper', 'kestrel', 'larkspur', 'marlow', 'northgate'];
  const regions = ['at', 'be', 'ca', 'ch', 'cz', 'de', 'dk', 'es', 'fi', 'fr', 'gb', 'ie', 'it', 'nl', 'no', 'pl', 'pt', 'se', 'us', 'au', 'nz', 'jp', 'kr', 'sg', 'za', 'br', 'mx', 'ar'];
  suppliers.forEach((supplier, at) => {
    const dir = `adapters/suppliers/${supplier}`;
    const name = supplier[0]!.toUpperCase() + supplier.slice(1);
    const parts: [string, string, number][] = [['parse', `Reads a file of ${name}.`, 88], ['map', `Maps the columns of ${name} onto the shared row.`, 64], ['validate', `Checks a row of ${name}.`, 51], ['columns', `The column names of ${name}.`, 33]];
    for (const [part, summary, lines] of parts) b.file('adapters', `${dir}/${part}.go`, `${name} ${part}`, summary, lines + at);
    b.symbol(`${dir}/parse.go`, 'Parse', 'function', 14, `Reads one file of ${name}.`);
    b.file('adapters', `${dir}/parse_test.go`, `${name} parse test`, `Checks the reading of a file of ${name}.`, 72, { status: Status.TEST });
    for (const region of regions.slice(0, 10 + ((at * 7) % 19))) b.file('adapters', `${dir}/variant_${region}.go`, `${name} variant ${region.toUpperCase()}`, `The differences of ${name} files from ${region.toUpperCase()}.`, 24 + ((at + region.charCodeAt(0)) % 30));
    imports('adapters/registry.go', `${dir}/parse.go`, 30 + at);
    imports(`${dir}/parse.go`, 'adapters/core/row.go', 5);
    imports(`${dir}/map.go`, 'adapters/core/row.go', 4);
    imports(`${dir}/validate.go`, 'adapters/core/errors.go', 4);
    imports(`${dir}/parse.go`, `${dir}/map.go`, 6);
    imports(`${dir}/parse.go`, `${dir}/validate.go`, 7);
    imports(`${dir}/map.go`, `${dir}/columns.go`, 5);
    imports(`${dir}/parse_test.go`, `${dir}/parse.go`, 4);
  });
  const encodings = ['utf8', 'utf16', 'latin1', 'latin9', 'cp1250', 'cp1252', 'cp437', 'cp850', 'macroman', 'koi8', 'shiftjis', 'gbk', 'big5'];
  const dialects = ['comma', 'semicolon', 'tab', 'pipe', 'fixed', 'quoted', 'headerless', 'ragged', 'excel', 'legacy'];
  for (const [e, encoding] of encodings.entries()) for (const [d, dialect] of dialects.entries()) {
    const path = `adapters/formats/table_${encoding}_${dialect}.go`;
    b.file('adapters', path, `Table reader ${encoding} ${dialect}`, `Reads a ${dialect} table file in ${encoding}.`, 31 + ((e * 5 + d * 3) % 40));
    imports(path, 'adapters/core/row.go', 4);
    // Every reader fills the shared row, so the row is used from far more places than a board can show.
    b.link('f:' + path, sym('adapters/core/row.go', 'Row'), LinkKind.CALL, { line: 14 + (d % 9) });
    if (d === 0) imports('adapters/registry.go', path, 62 + e);
    else imports(path, `adapters/formats/table_${encoding}_comma.go`, 5);
  }

  // ---- what does not ship ---------------------------------------------------------------------
  b.area('legacy', '', 'Old spreadsheet importer', AreaKind.TOOLING, 'The importer that ran before the server existed. It is kept for reference.', { status: Status.LEGACY, path: 'legacy/importer' });
  b.file('legacy', 'legacy/importer/import_xlsx.py', 'Spreadsheet importer', 'Reads a spreadsheet and writes the products directly.', 312);
  b.file('legacy', 'legacy/importer/mapping.py', 'Column mapping', 'The column names of the first three suppliers.', 87);
  b.file('legacy', 'legacy/importer/run.sh', 'Importer command', 'Runs the old importer for one file.', 14);
  b.area('tests', '', 'Browser tests', AreaKind.TEST, 'Tests that drive the website against a running server.', { status: Status.TEST, path: 'tests' });
  b.file('tests', 'tests/e2e/approve-import.spec.ts', 'Approval test', 'Uploads a file, approves it and waits for the products.', 96);
  b.file('tests', 'tests/e2e/upload.spec.ts', 'Upload test', 'Uploads files of three formats.', 71);
  b.file('tests', 'tests/e2e/sign-in.spec.ts', 'Sign-in test', 'Signs in and out.', 38);
  b.file('tests', 'tests/fixtures/sample-catalog.ts', 'Sample catalogue', 'A small catalogue for the tests.', 122);
  b.area('ops', '', 'Deployment and scripts', AreaKind.INFRASTRUCTURE, 'The scripts that build, migrate and seed an installation.', { status: Status.TOOLING, path: 'ops' });
  b.file('ops', 'ops/scripts/seed.ts', 'Seed command', 'Fills an empty database with a sample catalogue.', 67, { entry: true });
  b.file('ops', 'ops/cron/nightly.sh', 'Nightly script', 'Runs the cleanup and, still, the old importer.', 22, { entry: true });
  b.file('ops', 'ops/deploy/build.sh', 'Build script', 'Builds the three programs.', 31);
  b.file('ops', 'ops/deploy/migrate.sh', 'Migration script', 'Runs the migrations before a release.', 18);

  b.external('mailer', 'Email delivery service', 'Sends the emails of the worker.');
  b.external('objectstore', 'File storage', 'Keeps the uploaded catalogue files.');
  b.external('identity', 'Identity provider', 'Says who a person is when they sign in.');

  // ---- the connections --------------------------------------------------------------------------
  imports('web/src/main.tsx', 'web/src/router.tsx', 3);
  for (const [at, screen] of ['import-list', 'import-review', 'import-upload', 'product-list', 'product-detail', 'sign-in'].entries()) imports('web/src/router.tsx', `web/src/screens/${screen}.tsx`, 3 + at);
  b.link(sym('web/src/main.tsx', 'start'), sym('web/src/router.tsx', 'Router'), LinkKind.CALL, { line: 14, label: 'Router' });
  b.link(sym('web/src/router.tsx', 'Router'), sym('web/src/state/session.ts', 'requireSession'), LinkKind.CALL, { line: 36, label: 'requireSession' });
  // The screens call the request functions, and the request functions reach the addresses of the server.
  call(['web/src/screens/import-review.tsx', 'ImportReview'], ['web/src/api/imports.ts', 'getImport'], 31);
  call(['web/src/screens/import-review.tsx', 'ImportReview'], ['web/src/state/imports.ts', 'setRows'], 34);
  call(['web/src/screens/import-review.tsx', 'onApprove'], ['web/src/api/imports.ts', 'approveImport'], 134);
  call(['web/src/screens/import-review.tsx', 'onApprove'], ['web/src/state/imports.ts', 'applyApproval'], 136);
  call(['web/src/screens/import-review.tsx', 'ImportReview'], ['web/src/api/imports.ts', 'rejectImport'], 149);
  call(['web/src/screens/import-list.tsx', 'loadImports'], ['web/src/api/imports.ts', 'listImports'], 54);
  call(['web/src/screens/import-upload.tsx', 'onDrop'], ['web/src/api/imports.ts', 'uploadImport'], 61);
  call(['web/src/screens/product-list.tsx', 'loadProducts'], ['web/src/api/products.ts', 'listProducts'], 49);
  call(['web/src/screens/product-detail.tsx', 'ProductDetail'], ['web/src/api/products.ts', 'getProduct'], 19);
  call(['web/src/screens/sign-in.tsx', 'onSubmit'], ['web/src/api/session.ts', 'signIn'], 42);
  call(['web/src/state/session.ts', 'requireSession'], ['web/src/api/session.ts', 'signOut'], 27);
  const requests: [string, string, string, number][] = [
    ['web/src/api/imports.ts', 'listImports', listImportsAt, 13], ['web/src/api/imports.ts', 'getImport', getImportAt, 24], ['web/src/api/imports.ts', 'uploadImport', uploadAt, 36],
    ['web/src/api/imports.ts', 'approveImport', approveAt, 50], ['web/src/api/imports.ts', 'rejectImport', rejectAt, 63], ['web/src/api/products.ts', 'listProducts', listProductsAt, 11],
    ['web/src/api/products.ts', 'getProduct', getProductAt, 21], ['web/src/api/session.ts', 'signIn', signInAt, 10], ['web/src/api/session.ts', 'signOut', signOutAt, 22],
  ];
  for (const [path, name, endpoint, line] of requests) {
    b.link(sym(path, name), endpoint, LinkKind.HTTP, { line, label: endpoint.slice(2), note: 'The request names this address.' });
    call([path, name], ['web/src/api/client.ts', 'request'], line);
  }
  for (const path of ['web/src/api/imports.ts', 'web/src/api/products.ts', 'web/src/api/session.ts']) imports(path, 'web/src/api/gen/types.ts', 2);
  for (const path of ['server/http/imports.go', 'server/http/products.go', 'server/http/session.go']) imports(path, 'server/http/gen/types.go', 6);
  b.link(file('api/generate.sh'), file('api/requests.proto'), LinkKind.OTHER, { line: 9, label: 'reads' });

  call(['server/cmd/server/main.go', 'main'], ['server/config/config.go', 'Load'], 20);
  call(['server/cmd/server/main.go', 'main'], ['store/db.go', 'Open'], 26);
  call(['server/cmd/server/main.go', 'main'], ['server/http/routes.go', 'Routes'], 33);
  call(['server/http/routes.go', 'Routes'], ['server/http/middleware.go', 'requireSession'], 19);
  call(['server/http/middleware.go', 'requireSession'], ['server/auth/session.go', 'Verify'], 17);
  call(['server/http/imports.go', 'handleListImports'], ['store/imports.go', 'ListImports'], 27);
  call(['server/http/imports.go', 'handleUpload'], ['server/imports/upload.go', 'Receive'], 52);
  call(['server/http/imports.go', 'handleGetImport'], ['store/imports.go', 'GetImport'], 79);
  call(['server/http/imports.go', 'handleGetImport'], ['store/imports.go', 'ListRows'], 84);
  call(['server/http/imports.go', 'handleApprove'], ['server/imports/approve.go', 'Approve'], 104);
  call(['server/http/imports.go', 'handleReject'], ['server/imports/reject.go', 'Reject'], 138);
  call(['server/http/products.go', 'handleListProducts'], ['server/catalog/products.go', 'List'], 22);
  call(['server/http/products.go', 'handleGetProduct'], ['server/catalog/products.go', 'Get'], 43);
  call(['server/http/products.go', 'handleProductHistory'], ['server/catalog/products.go', 'History'], 64);
  call(['server/http/session.go', 'handleSignIn'], ['server/auth/session.go', 'SignIn'], 23);
  call(['server/imports/approve.go', 'Approve'], ['server/imports/approve.go', 'checkReviewable'], 24);
  call(['server/imports/approve.go', 'Approve'], ['store/imports.go', 'MarkApproved'], 31);
  call(['server/imports/approve.go', 'Approve'], ['store/queue.go', 'Enqueue'], 38);
  call(['server/imports/approve.go', 'checkReviewable'], ['store/imports.go', 'GetImport'], 60);
  call(['server/imports/upload.go', 'Receive'], ['server/imports/upload.go', 'sniffFormat'], 23);
  call(['server/imports/upload.go', 'Receive'], ['store/imports.go', 'InsertImport'], 37);
  call(['server/imports/upload.go', 'Receive'], ['store/imports.go', 'InsertRows'], 49);
  call(['server/imports/upload.go', 'sniffFormat'], ['adapters/registry.go', 'Formats'], 67);
  b.link(sym('server/imports/upload.go', 'Receive'), 'x:objectstore', LinkKind.EXTERNAL, { line: 29, label: 'keeps the file' });
  call(['server/imports/reject.go', 'Reject'], ['store/imports.go', 'MarkRejected'], 22);
  call(['server/catalog/products.go', 'List'], ['store/products.go', 'ListProducts'], 18);
  call(['server/catalog/products.go', 'Get'], ['store/products.go', 'GetProduct'], 36);
  call(['server/catalog/products.go', 'History'], ['store/imports.go', 'ListImports'], 57);
  call(['server/auth/session.go', 'SignIn'], ['server/auth/oidc.go', 'exchangeCode'], 21);
  call(['server/auth/session.go', 'SignIn'], ['store/sessions.go', 'CreateSession'], 33);
  call(['server/auth/session.go', 'Verify'], ['store/sessions.go', 'FindSession'], 52);
  b.link(sym('server/auth/oidc.go', 'exchangeCode'), 'x:identity', LinkKind.EXTERNAL, {
    inferred: true, label: 'asks who signed in', statedBy: 'agent', reason: 'The address of the provider comes from the settings, so the scan cannot see the call.',
  });
  // The two files import each other, which the findings report.
  imports('server/imports/approve.go', 'server/catalog/products.go', 9);
  imports('server/catalog/products.go', 'server/imports/approve.go', 8);

  call(['worker/cmd/worker/main.go', 'main'], ['store/db.go', 'Open'], 17);
  call(['worker/cmd/worker/main.go', 'main'], ['worker/loop.go', 'Run'], 24);
  b.link(sym('worker/loop.go', 'Run'), 't:import_jobs', LinkKind.QUEUE, { line: 22, label: 'claims import jobs', note: 'The loop claims the next job.' });
  call(['worker/loop.go', 'Run'], ['store/queue.go', 'Claim'], 22);
  call(['worker/loop.go', 'Run'], ['worker/apply.go', 'applyImport'], 31);
  call(['worker/apply.go', 'applyImport'], ['store/imports.go', 'ListRows'], 28);
  call(['worker/apply.go', 'applyImport'], ['adapters/registry.go', 'ParserFor'], 35);
  call(['worker/apply.go', 'applyImport'], ['worker/apply.go', 'mapRow'], 44);
  call(['worker/apply.go', 'applyImport'], ['store/products.go', 'UpsertProducts'], 52);
  call(['worker/apply.go', 'applyImport'], ['worker/notify.go', 'notifyReviewer'], 60);
  b.link(sym('worker/notify.go', 'notifyReviewer'), 'x:mailer', LinkKind.EXTERNAL, { line: 27, label: 'sends the email' });
  b.link(sym('worker/cleanup.go', 'sweepStale'), 't:import_rows', LinkKind.STORE_WRITE, { line: 19, label: 'deletes old rows' });
  b.link('a:server', 'a:worker', LinkKind.MESSAGE, {
    inferred: true, label: 'approved imports', statedBy: 'agent', reason: 'The server and the worker never call each other. The queue of import jobs is the only way that work passes between them.',
  });

  imports('web/src/lab/bulk-approve.tsx', 'web/src/lab/flags.ts', 2);
  imports('web/src/lab/bulk-approve.tsx', 'tests/fixtures/sample-catalog.ts', 4);
  call(['web/src/lab/bulk-approve.tsx', 'BulkApprove'], ['web/src/api/imports.ts', 'approveImport'], 47);
  for (const [spec, endpoint, line] of [['approve-import', approveAt, 41], ['approve-import', uploadAt, 22], ['upload', uploadAt, 19], ['sign-in', signInAt, 12]] as const) {
    b.link(file(`tests/e2e/${spec}.spec.ts`), endpoint, LinkKind.HTTP, { line, label: endpoint.slice(2) });
  }
  imports('tests/e2e/approve-import.spec.ts', 'tests/fixtures/sample-catalog.ts', 3);
  imports('tests/e2e/upload.spec.ts', 'tests/fixtures/sample-catalog.ts', 3);
  imports('ops/scripts/seed.ts', 'tests/fixtures/sample-catalog.ts', 5);
  b.link(file('ops/scripts/seed.ts'), 't:products', LinkKind.STORE_WRITE, { line: 31, label: 'writes' });
  b.link(file('ops/cron/nightly.sh'), file('legacy/importer/run.sh'), LinkKind.OTHER, { line: 14, label: 'runs' });
  b.link(file('ops/cron/nightly.sh'), sym('worker/cleanup.go', 'sweepStale'), LinkKind.OTHER, { line: 9, label: 'runs' });
  b.link(file('ops/deploy/migrate.sh'), file('store/migrations/0001_init.sql'), LinkKind.OTHER, { line: 11, label: 'applies' });
  b.link(file('ops/deploy/migrate.sh'), file('store/migrations/0002_queue.sql'), LinkKind.OTHER, { line: 12, label: 'applies' });
  imports('legacy/importer/import_xlsx.py', 'legacy/importer/mapping.py', 6);
  b.link(file('legacy/importer/import_xlsx.py'), 't:products', LinkKind.STORE_WRITE, { line: 244, label: 'writes' });
  b.link(file('legacy/importer/run.sh'), file('legacy/importer/import_xlsx.py'), LinkKind.OTHER, { line: 8, label: 'runs' });

  // ---- what the graph says about the whole repository -----------------------------------------
  model.entryPoints = [
    { item: sym('web/src/main.tsx', 'start'), kind: 'program' }, { item: sym('server/cmd/server/main.go', 'main'), kind: 'server' },
    { item: sym('worker/cmd/worker/main.go', 'main'), kind: 'program' }, { item: sym('worker/cleanup.go', 'sweepStale'), kind: 'schedule' },
    { item: file('ops/scripts/seed.ts'), kind: 'command' }, { item: file('server/http/routes.go'), kind: 'handler' },
  ];
  model.screens = [
    { item: file('web/src/screens/import-list.tsx'), route: '/imports' }, { item: file('web/src/screens/import-upload.tsx'), route: '/imports/new' },
    { item: file('web/src/screens/import-review.tsx'), route: '/imports/:id' }, { item: file('web/src/screens/product-list.tsx'), route: '/products' },
    { item: file('web/src/screens/product-detail.tsx'), route: '/products/:id' }, { item: file('web/src/screens/sign-in.tsx'), route: '/sign-in' },
    { item: file('web/src/screens/help.tsx'), route: '/help' },
  ];
  model.tour = [
    { item: 'a:web', title: 'Where a person works', note: 'Every screen of the product is here. The website keeps nothing of its own: it asks the server for everything.' },
    { item: 'a:web.api', title: 'The only door to the server', note: 'Each request of the website is one function in this area. To see what a screen can do to the data, read these files.' },
    { item: 'a:server.http', title: 'Where requests arrive', note: 'The server names every address in one file and answers each with one handler.' },
    { item: 'a:server.imports', title: 'The rules of an import', note: 'The handlers stay thin. Whether an import may be approved is decided here.' },
    { item: 'a:store', title: 'The shared state', note: 'The server and the worker meet only in the database: five tables and one queue.' },
    { item: 'a:worker', title: 'The slow work', note: 'Approval only queues a job. This program applies the rows later and tells the reviewer.' },
  ];
  model.flows = [
    {
      id: 'approve-import', title: 'Approve an import', origin: 'agent',
      description: 'What happens from the press of Approve to the reply that the person sees. The path crosses from the website into the server and back.',
      steps: [
        { item: file('web/src/screens/import-review.tsx'), note: 'The person presses Approve on the review screen.' },
        { item: sym('web/src/api/imports.ts', 'approveImport'), note: 'The website sends the approval as one request.' },
        { item: approveAt, note: 'The request arrives at this address of the server.' },
        { item: sym('server/http/imports.go', 'handleApprove'), note: 'The handler reads the import from the address and calls the rule.' },
        { item: sym('server/imports/approve.go', 'Approve'), note: 'The rule refuses an import that is not waiting for review.' },
        { item: sym('store/imports.go', 'MarkApproved'), note: 'The import is set to approved.' },
        { item: 't:imports', note: 'The new state is written to the imports table.' },
        { item: sym('store/queue.go', 'Enqueue'), note: 'One job is added, so that the worker applies the rows later.' },
        { item: 't:import_jobs', note: 'The job waits in the queue.' },
        { item: sym('web/src/state/imports.ts', 'applyApproval'), note: 'The reply carries the approved import back, and the screen shows the new state.' },
      ],
    },
    {
      id: 'apply-import', title: 'Apply an approved import', origin: 'agent',
      description: 'How an approved import becomes products. The work passes from the server to the worker through the queue.',
      steps: [
        { item: sym('server/imports/approve.go', 'Approve'), note: 'Approval on the server queues one job.' },
        { item: sym('store/queue.go', 'Enqueue'), note: 'The job is added to the queue.' },
        { item: 't:import_jobs', note: 'The job waits until the worker is free.' },
        { item: sym('worker/loop.go', 'Run'), note: 'The worker claims the job.' },
        { item: sym('worker/apply.go', 'applyImport'), note: 'The worker reads the rows of the import.' },
        { item: sym('adapters/registry.go', 'ParserFor'), note: 'The adapter of the supplier turns each row into the shared row.' },
        { item: sym('store/products.go', 'UpsertProducts'), note: 'The products are added or changed.' },
        { item: 't:products', note: 'The catalogue now holds the rows of the import.' },
        { item: sym('worker/notify.go', 'notifyReviewer'), note: 'The worker writes an email to the reviewer.' },
        { item: 'x:mailer', note: 'The email delivery service sends it.' },
      ],
    },
    {
      id: 'upload-file', title: 'Upload a supplier file', origin: 'agent',
      description: 'How a dropped file becomes an import with rows to review.',
      steps: [
        { item: file('web/src/screens/import-upload.tsx'), note: 'The person drops a catalogue file.' },
        { item: sym('web/src/api/imports.ts', 'uploadImport'), note: 'The website sends the file.' },
        { item: uploadAt, note: 'The request arrives at this address of the server.' },
        { item: sym('server/http/imports.go', 'handleUpload'), note: 'The handler checks the size and the session.' },
        { item: sym('server/imports/upload.go', 'Receive'), note: 'The server finds the format and reads the rows.' },
        { item: 'x:objectstore', note: 'The file itself is kept in the file storage.' },
        { item: sym('store/imports.go', 'InsertRows'), note: 'The rows are saved for the review.' },
        { item: 't:import_rows', note: 'The rows wait in their table.' },
      ],
    },
    {
      id: 'sign-in', title: 'Sign in', origin: 'agent',
      description: 'How a person gets a session.',
      steps: [
        { item: file('web/src/screens/sign-in.tsx'), note: 'The person sends the sign-in form.' },
        { item: sym('web/src/api/session.ts', 'signIn'), note: 'The website sends the sign-in.' },
        { item: signInAt, note: 'The request arrives at this address of the server.' },
        { item: sym('server/http/session.go', 'handleSignIn'), note: 'The handler passes the code on.' },
        { item: sym('server/auth/session.go', 'SignIn'), note: 'The server checks the account.' },
        { item: sym('server/auth/oidc.go', 'exchangeCode'), note: 'The code is exchanged for the identity of the person.' },
        { item: 'x:identity', note: 'The identity provider answers who signed in.' },
        { item: sym('store/sessions.go', 'CreateSession'), note: 'A session is saved.' },
        { item: 't:sessions', note: 'The session is in its table.' },
      ],
    },
  ];
  model.findings = [
    {
      id: 'cycle-approve-products', kind: 'cycle', severity: 3, title: 'Approval and Products import each other',
      detail: 'server/imports/approve.go and server/catalog/products.go import each other. Move the shared type into server/imports/types.go so that one of the imports can go.',
      items: [file('server/imports/approve.go'), file('server/catalog/products.go')],
      evidence: [{ path: 'server/imports/approve.go', line: 9, note: 'Imports the catalogue.' }, { path: 'server/catalog/products.go', line: 8, note: 'Imports the import rules.' }],
    },
    {
      id: 'unanswered-bulk-approve', kind: 'unanswered_call', severity: 3, title: 'The bulk approval trial calls an address that no handler answers',
      detail: 'web/src/lab/bulk-approve.tsx sends POST /api/imports/bulk-approve. The server names no such address. Remove the call or add the handler.',
      items: [file('web/src/lab/bulk-approve.tsx')], evidence: [{ path: 'web/src/lab/bulk-approve.tsx', line: 52, note: 'The request.' }],
    },
    {
      id: 'legacy-nightly', kind: 'legacy_import', severity: 2, title: 'The nightly script still runs the old importer',
      detail: 'ops/cron/nightly.sh runs legacy/importer/run.sh, which writes products without a review. Remove that line when the last supplier has an adapter.',
      items: [file('ops/cron/nightly.sh'), file('legacy/importer/run.sh')], evidence: [{ path: 'ops/cron/nightly.sh', line: 14, note: 'Runs the old importer.' }],
    },
    {
      id: 'test-in-product', kind: 'test_imported_by_product', severity: 2, title: 'A screen imports a test fixture',
      detail: 'web/src/lab/bulk-approve.tsx imports tests/fixtures/sample-catalog.ts. A build of the website then carries test data.',
      items: [file('web/src/lab/bulk-approve.tsx'), file('tests/fixtures/sample-catalog.ts')], evidence: [{ path: 'web/src/lab/bulk-approve.tsx', line: 4, note: 'The import.' }],
    },
    {
      id: 'uncalled-history', kind: 'uncalled_endpoint', severity: 2, title: 'No code calls the product history address',
      detail: 'GET /api/products/{id}/history has a handler and no caller in the website or the tests. Either the product screen should show the history, or the address can go.',
      items: ['e:GET /api/products/{id}/history'], evidence: [{ path: 'server/http/routes.go', line: 30, note: 'The address.' }],
    },
    {
      id: 'large-review-screen', kind: 'large_file', severity: 1, title: 'The import review screen is 640 lines long',
      detail: 'web/src/screens/import-review.tsx holds the screen, the table and the approval. The table is a natural piece to move out.',
      items: [file('web/src/screens/import-review.tsx')], evidence: [{ path: 'web/src/screens/import-review.tsx', line: 160, note: 'The table starts here.' }],
    },
    {
      id: 'unused-confetti', kind: 'unused_file', severity: 1, title: 'Nothing uses the confetti piece',
      detail: 'web/src/ui/feedback/confetti.tsx is not named in the index of the kit and no screen imports it.',
      items: [file('web/src/ui/feedback/confetti.tsx')], evidence: [{ path: 'web/src/ui/feedback/confetti.tsx', line: 0 }],
    },
  ];
  model.unmapped = [
    { category: 'documentation', files: 9, lines: 1240 }, { category: 'asset', files: 14, lines: 0 }, { category: 'configuration', files: 6, lines: 188 },
    { category: 'lock', files: 2, lines: 4120 }, { category: 'private', files: 1, lines: 0 },
  ];
  model.unassigned = 3;
  model.gaps = [
    { kind: 'unmapped', sentence: 'Three source files belong to no area.', count: 3, paths: ['tools/bench/main.go', 'tools/bench/load.go', 'scratch/try.ts'] },
    { kind: 'unresolved_import', sentence: 'Two imports name a path that is not in the checkout.', count: 2, paths: ['web/src/lab/bulk-approve.tsx', 'ops/scripts/seed.ts'] },
    { kind: 'unresolved_call', sentence: 'One request names an address that no handler answers.', count: 1, paths: ['web/src/lab/bulk-approve.tsx'] },
    { kind: 'unsupported_language', sentence: 'Two deployment files are in a language that the scan does not read.', count: 2, paths: ['ops/deploy/stack.hcl', 'ops/deploy/vars.hcl'] },
  ];
  // Approval tells the supplier through a service that lives in another repository.
  model.requests = [{ from: file('server/imports/approve.go'), method: 'POST', address: '${NOTICES_URL}/notices', line: 47 }];
  // The review screen lists the notices of an import through the contract of the Notices service, which Dockside keeps a copy of.
  model.procedureCalls = [{ from: file('web/src/api/imports.ts'), procedure: '/notices.v1.NoticeService/ListNotices', address: 'notices.listNotices', line: 70 }];
  return model;
}

/** A small service in a repository of its own: it tells a supplier by email what happened to the catalogue file. */
export function noticesModel(): GraphModel {
  const b = graphBuilder({ title: 'Notices', summary: 'A small service that tells a supplier by email what happened to the catalogue file.', branch: 'main' });
  const { model } = b;
  model.processes = [{ id: 'notices', label: 'Notices service', kind: 'server', entryPath: 'cmd/notices/main.go' }];
  b.area('api', '', 'Notice requests', AreaKind.SERVICE, 'Takes a notice from another program and queues it.', { process: 'notices', path: 'api', entry: true });
  b.file('api', 'cmd/notices/main.go', 'Service start', 'Starts the service and its routes.', 36, { entry: true });
  b.symbol('cmd/notices/main.go', 'main', 'function', 9, 'Starts the service.', { entry: true });
  b.file('api', 'api/notices.go', 'Notice handler', 'Checks a notice and queues it for sending.', 64);
  b.symbol('api/notices.go', 'Accept', 'function', 18, 'Checks the notice and queues it.');
  b.endpoint('api/notices.go', 'POST', '/notices', 18, 'Takes one notice for a supplier.');
  b.symbol('api/notices.go', 'ListNotices', 'function', 52, 'Lists the notices of one import.');
  b.endpoint('api/notices.go', '', '/notices.v1.NoticeService/ListNotices', 52, 'Lists the notices of one import.', {
    id: 'e:rpc /notices.v1.NoticeService/ListNotices', label: 'NoticeService.ListNotices', procedure: '/notices.v1.NoticeService/ListNotices',
  });
  b.area('mail', '', 'Mail sender', AreaKind.WORKER, 'Sends each queued notice as an email.', { process: 'notices', path: 'mail' });
  b.file('mail', 'mail/send.go', 'Sender', 'Sends the queued notices one by one.', 58);
  b.symbol('mail/send.go', 'SendQueued', 'function', 12, 'Sends every queued notice.');
  // Dockside holds a file with the same path and the same name, for a search across several repositories.
  b.file('mail', 'store/db.go', 'Database connection', 'Opens the database that holds the notice queue.', 27);
  b.symbol('store/db.go', 'Open', 'function', 8, 'Opens the database of the queue.');
  b.store('mail', 'notice_queue', 'table', 'Notice queue', 'The notices that wait to be sent.');
  b.external('smtp', 'Mail server', 'The mail server that delivers the email.');
  b.link(sym('cmd/notices/main.go', 'main'), sym('api/notices.go', 'Accept'), LinkKind.CALL, { line: 21, label: 'Accept' });
  b.link(sym('api/notices.go', 'Accept'), 't:notice_queue', LinkKind.STORE_WRITE, { line: 40, label: 'queues' });
  b.link(sym('mail/send.go', 'SendQueued'), 't:notice_queue', LinkKind.STORE_READ, { line: 20, label: 'reads' });
  b.link(sym('mail/send.go', 'SendQueued'), 'x:smtp', LinkKind.EXTERNAL, { line: 31, label: 'sends' });
  model.entryPoints = [{ item: 'e:POST /notices', kind: 'endpoint' }];
  model.tour = [{ item: 'a:api', title: 'Where notices arrive', note: 'Another program sends one request for each notice.' }];
  return model;
}

/** A small unrelated program with one process: a command that keeps notes in files. */
export function fieldnotesModel(): GraphModel {
  const b = graphBuilder({ title: 'Fieldnotes', summary: 'A command that keeps dated notes in plain files and finds them again.', branch: 'main' });
  const { model } = b;
  model.processes = [{ id: 'cli', label: 'Command', kind: 'command', entryPath: 'cmd/fieldnotes/main.go' }];
  b.area('cli', '', 'Command line', AreaKind.INTERFACE, 'Reads what the person typed and prints the answer.', { process: 'cli', path: 'cmd', entry: true });
  b.file('cli', 'cmd/fieldnotes/main.go', 'Command start', 'Chooses the command that the person typed.', 52, { entry: true });
  b.symbol('cmd/fieldnotes/main.go', 'main', 'function', 11, 'Starts the command.', { entry: true });
  b.file('cli', 'cmd/fieldnotes/add.go', 'Add command', 'Adds one note.', 44);
  b.symbol('cmd/fieldnotes/add.go', 'runAdd', 'function', 9, 'Adds the note that the person typed.');
  b.file('cli', 'cmd/fieldnotes/find.go', 'Find command', 'Finds notes by a word.', 61);
  b.symbol('cmd/fieldnotes/find.go', 'runFind', 'function', 10, 'Prints the notes that hold the word.');
  b.area('notes', '', 'Notes', AreaKind.LIBRARY, 'The shape of a note and the search over notes.', { process: 'cli', path: 'notes' });
  b.file('notes', 'notes/note.go', 'Note', 'One note with its date and its words.', 38);
  b.symbol('notes/note.go', 'Note', 'type', 7, 'One note.');
  b.file('notes', 'notes/search.go', 'Search', 'Finds the notes that hold a word.', 73);
  b.symbol('notes/search.go', 'Search', 'function', 14, 'Returns the notes that hold the word.');
  b.area('files', '', 'Note files', AreaKind.DATA, 'Reads and writes the files that hold the notes.', { process: 'cli', path: 'files' });
  b.file('files', 'files/store.go', 'File store', 'Reads and writes one file for each day.', 91);
  b.symbol('files/store.go', 'Append', 'function', 16, 'Adds a note to the file of its day.');
  b.symbol('files/store.go', 'ReadAll', 'function', 48, 'Reads every note.');
  b.store('files', 'notes_dir', 'folder', 'Notes folder', 'One text file for each day.');
  b.link(sym('cmd/fieldnotes/main.go', 'main'), sym('cmd/fieldnotes/add.go', 'runAdd'), LinkKind.CALL, { line: 23, label: 'runAdd' });
  b.link(sym('cmd/fieldnotes/main.go', 'main'), sym('cmd/fieldnotes/find.go', 'runFind'), LinkKind.CALL, { line: 25, label: 'runFind' });
  b.link(sym('cmd/fieldnotes/add.go', 'runAdd'), sym('files/store.go', 'Append'), LinkKind.CALL, { line: 21, label: 'Append' });
  b.link(sym('cmd/fieldnotes/find.go', 'runFind'), sym('notes/search.go', 'Search'), LinkKind.CALL, { line: 18, label: 'Search' });
  b.link(sym('notes/search.go', 'Search'), sym('files/store.go', 'ReadAll'), LinkKind.CALL, { line: 19, label: 'ReadAll' });
  b.link('f:notes/search.go', 'f:notes/note.go', LinkKind.IMPORT, { line: 4 });
  b.link('f:files/store.go', 'f:notes/note.go', LinkKind.IMPORT, { line: 5 });
  b.link(sym('files/store.go', 'Append'), 't:notes_dir', LinkKind.STORE_WRITE, { line: 27, label: 'writes' });
  b.link(sym('files/store.go', 'ReadAll'), 't:notes_dir', LinkKind.STORE_READ, { line: 53, label: 'reads' });
  model.entryPoints = [{ item: sym('cmd/fieldnotes/main.go', 'main'), kind: 'command' }];
  model.tour = [
    { item: 'a:cli', title: 'What the person types', note: 'Two commands: add a note, and find notes.' },
    { item: 'a:files', title: 'Where notes live', note: 'One plain file for each day, and nothing else.' },
  ];
  model.flows = [{
    id: 'find-notes', title: 'Find notes by a word', origin: 'traced', description: 'From the typed word to the files that are read.',
    steps: [
      { item: sym('cmd/fieldnotes/find.go', 'runFind'), note: 'The person types a word.' }, { item: sym('notes/search.go', 'Search'), note: 'The search asks for every note.' },
      { item: sym('files/store.go', 'ReadAll'), note: 'Every file is read.' }, { item: 't:notes_dir', note: 'The files of the notes folder.' },
    ],
  }];
  model.unmapped = [{ category: 'documentation', files: 2, lines: 61 }];
  return model;
}

// ---- the repositories of a combined view with deployable parts ---------------------------------------------------
// Three more sample repositories, which only a workspace with `combined` holds, for the combined view of the
// deployable parts of several repositories, and for its flows and tour. Storefront is a website that sends
// POST /orders. Billing holds two programs: an interface for programs, whose handler of POST /orders lives in the
// shared folder internal/orders, and a worker that answers GET /jobs. Ledger holds a worker named like Billing's, and
// a flow named like Storefront's, which no call joins to it. Storefront and Billing call the same payment host under two
// labels. Ledger calls another host with the label Payments, and holds a table with the label of Billing's table.
// The workers of Billing and Ledger import the same text message package, which the agent of each repository marked as
// Text messages. Storefront imports another package that its agent marked with the same name, two utility packages,
// and a package named like a well-known payment library that its agent did not mark.

/** A website in a repository of its own. Its checkout flow ends where it sends POST /orders. */
export function storefrontModel(): GraphModel {
  const b = graphBuilder({ title: 'Storefront', summary: 'The website where customers choose products and place orders.', branch: 'main' });
  const { model } = b;
  model.processes = [{ id: 'web', label: 'Storefront website', kind: 'website', entryPath: 'web/src/main.tsx' }];
  b.area('web', '', 'Website', AreaKind.INTERFACE, 'The screens that customers use in a browser.', { process: 'web', path: 'web', entry: true });
  b.file('web', 'web/src/main.tsx', 'Website start', 'Starts the website and its screens.', 24, { entry: true });
  b.file('web', 'web/src/checkout.tsx', 'Checkout screen', 'Shows the basket and places the order.', 88);
  b.symbol('web/src/checkout.tsx', 'submitOrder', 'function', 40, 'Sends the basket when the customer confirms.');
  b.file('web', 'web/src/api/orders.ts', 'Order requests', 'Sends the requests about orders.', 30);
  b.symbol('web/src/api/orders.ts', 'placeOrder', 'function', 8, 'Sends one order to the order interface.');
  b.area('ui', '', 'Shared components', AreaKind.LIBRARY, 'Buttons and forms that every screen uses.', { path: 'ui' });
  b.file('ui', 'ui/button.tsx', 'Button', 'One button of the kit.', 20);
  b.link(sym('web/src/checkout.tsx', 'submitOrder'), sym('web/src/api/orders.ts', 'placeOrder'), LinkKind.CALL, { line: 44, label: 'placeOrder' });
  b.link('f:web/src/checkout.tsx', 'f:ui/button.tsx', LinkKind.IMPORT, { line: 3 });
  b.external('host:api.payments.example', 'Payments', 'The payment provider that takes the card.', { detailKind: 'host' });
  b.link(sym('web/src/checkout.tsx', 'submitOrder'), 'x:host:api.payments.example', LinkKind.EXTERNAL, { line: 52, label: 'card token' });
  b.external('npm:@acme/sms', 'Text messages', 'Texts the customer that the order arrived.', { detailKind: 'package', service: true });
  b.link(sym('web/src/checkout.tsx', 'submitOrder'), 'x:npm:@acme/sms', LinkKind.IMPORT, { line: 5, label: 'sendText' });
  for (const name of ['lodash', 'react', 'stripe']) {
    b.external('npm:' + name, name, 'Package outside the repository, used in 1 place.', { detailKind: 'package' });
    b.link('f:web/src/checkout.tsx', 'x:npm:' + name, LinkKind.IMPORT, { line: 2 });
  }
  model.requests = [{ from: sym('web/src/api/orders.ts', 'placeOrder'), method: 'POST', address: '${ORDERS_URL}/orders', line: 9 }];
  model.flows = [{
    id: 'checkout', title: 'Place an order', origin: 'traced', description: 'From the checkout screen to the request that places the order.',
    steps: [
      { item: sym('web/src/checkout.tsx', 'submitOrder'), note: 'The customer confirms the basket.' },
      { item: sym('web/src/api/orders.ts', 'placeOrder'), note: 'The website sends POST /orders.' },
    ],
  }];
  return model;
}

/** A backend with two programs: the order interface and a worker. */
export function billingModel(): GraphModel {
  const b = graphBuilder({ title: 'Billing', summary: 'Takes orders from the website and settles them in the background.', branch: 'main' });
  const { model } = b;
  model.processes = [
    { id: 'api', label: 'Order interface', kind: 'server', entryPath: 'cmd/api/main.go' },
    { id: 'worker', label: 'Billing worker', kind: 'worker', entryPath: 'cmd/worker/main.go' },
  ];
  b.area('api', '', 'API', AreaKind.SERVICE, 'Answers the requests of the website about orders.', { process: 'api', path: 'cmd/api', entry: true });
  b.file('api', 'cmd/api/main.go', 'Interface start', 'Starts the order interface and its routes.', 40, { entry: true });
  b.symbol('cmd/api/main.go', 'main', 'function', 9, 'Starts the interface.', { entry: true });
  b.area('worker', '', 'Worker', AreaKind.WORKER, 'Settles the stored orders in the background.', { process: 'worker', path: 'cmd/worker' });
  b.file('worker', 'cmd/worker/main.go', 'Worker start', 'Starts the worker and answers its own status.', 50, { entry: true });
  b.symbol('cmd/worker/main.go', 'SettleOrders', 'function', 14, 'Settles every stored order.');
  b.endpoint('cmd/worker/main.go', 'GET', '/jobs', 30, 'Lists the jobs of the worker.');
  b.area('orders', '', 'Order rules', AreaKind.LIBRARY, 'The rules of an order, which the interface and the worker share.', { path: 'internal/orders' });
  b.file('orders', 'internal/orders/handler.go', 'Order handler', 'Checks an order and stores it.', 70, { process: 'api' });
  b.symbol('internal/orders/handler.go', 'PlaceOrder', 'function', 14, 'Checks the order and stores it.');
  b.endpoint('internal/orders/handler.go', 'POST', '/orders', 14, 'Takes one order from the website.');
  b.store('orders', 'orders', 'table', 'Orders', 'The orders that wait to be settled.');
  b.link('e:POST /orders', sym('internal/orders/handler.go', 'PlaceOrder'), LinkKind.CALL, { line: 14, label: 'PlaceOrder' });
  b.link(sym('cmd/api/main.go', 'main'), sym('internal/orders/handler.go', 'PlaceOrder'), LinkKind.CALL, { line: 21, label: 'PlaceOrder' });
  b.link(sym('internal/orders/handler.go', 'PlaceOrder'), 't:orders', LinkKind.STORE_WRITE, { line: 40, label: 'stores' });
  b.link(sym('cmd/worker/main.go', 'SettleOrders'), 't:orders', LinkKind.STORE_READ, { line: 20, label: 'reads' });
  b.external('host:api.payments.example', 'Payment provider', 'Charges the card of an order.', { detailKind: 'host' });
  b.link(sym('cmd/api/main.go', 'main'), 'x:host:api.payments.example', LinkKind.EXTERNAL, { line: 25, label: 'charges' });
  b.external('go:github.com/acme/sms-go', 'Text messages', 'Texts the customer that the order was settled.', { detailKind: 'package', service: true });
  b.link(sym('cmd/worker/main.go', 'SettleOrders'), 'x:go:github.com/acme/sms-go', LinkKind.IMPORT, { line: 6, label: 'Send' });
  // The interface tells the worker that an order waits.
  b.link(sym('cmd/api/main.go', 'main'), sym('cmd/worker/main.go', 'SettleOrders'), LinkKind.QUEUE, { line: 30, label: 'wakes the worker' });
  model.flows = [{
    id: 'store-order', title: 'Store an order', origin: 'traced', description: 'From the order request to the stored order.',
    steps: [
      { item: 'e:POST /orders', note: 'The order arrives.' },
      { item: sym('internal/orders/handler.go', 'PlaceOrder'), note: 'The handler checks the order.' },
      { item: 't:orders', note: 'The order waits in the table.' },
    ],
  }];
  return model;
}

/** A backend with a worker named like Billing's, and a flow named like Storefront's that no call reaches. */
export function ledgerModel(): GraphModel {
  const b = graphBuilder({ title: 'Ledger', summary: 'Keeps the accounts of the shop.', branch: 'main' });
  const { model } = b;
  model.processes = [{ id: 'worker', label: 'Ledger worker', kind: 'worker', entryPath: 'cmd/worker/main.go' }];
  b.area('worker', '', 'Worker', AreaKind.WORKER, 'Books each settled order into the accounts.', { process: 'worker', path: 'cmd/worker', entry: true });
  b.file('worker', 'cmd/worker/main.go', 'Worker start', 'Starts the worker of the accounts.', 40, { entry: true });
  b.symbol('cmd/worker/main.go', 'BookOrder', 'function', 12, 'Books one order.');
  b.symbol('cmd/worker/main.go', 'Close', 'function', 30, 'Closes the day.');
  b.link(sym('cmd/worker/main.go', 'BookOrder'), sym('cmd/worker/main.go', 'Close'), LinkKind.CALL, { line: 20, label: 'Close' });
  b.store('worker', 'orders', 'table', 'Orders', 'The booked orders of the accounts.');
  b.link(sym('cmd/worker/main.go', 'BookOrder'), 't:orders', LinkKind.STORE_WRITE, { line: 16, label: 'books' });
  b.external('host:payments.ledger.example', 'Payments', 'The bank feed of the payments that arrived.', { detailKind: 'host' });
  b.link(sym('cmd/worker/main.go', 'Close'), 'x:host:payments.ledger.example', LinkKind.EXTERNAL, { line: 34, label: 'reads the feed' });
  b.external('go:github.com/acme/sms-go', 'Text messages', 'Texts the accountant when the day closed.', { detailKind: 'package', service: true });
  b.link(sym('cmd/worker/main.go', 'Close'), 'x:go:github.com/acme/sms-go', LinkKind.IMPORT, { line: 5, label: 'Send' });
  model.flows = [{
    id: 'checkout', title: 'Place an order', origin: 'traced', description: 'How the accounts take an order.',
    steps: [
      { item: sym('cmd/worker/main.go', 'BookOrder'), note: 'The worker books the order.' },
      { item: sym('cmd/worker/main.go', 'Close'), note: 'The day closes.' },
    ],
  }];
  return model;
}
