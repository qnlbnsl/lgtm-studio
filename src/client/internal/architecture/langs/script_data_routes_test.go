package langs

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// noEndpoint fails when the facts hold an endpoint of a method and an address.
func noEndpoint(t *testing.T, facts *architecture.FileFacts, method, address string) {
	t.Helper()
	if endpoint := endpointOf(facts, "http", method, address); endpoint != nil {
		t.Errorf("the endpoint %s %s should not be there: %+v", method, address, endpoint)
	}
}

// TestNestControllersGiveTheirRoutes checks the controllers of NestJS: the prefix of @Controller,
// written as a text, as an object or not at all, and the verb decorators of its methods, with the
// method that answers. A decorator of another library and a verb outside a controller give nothing.
func TestNestControllersGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/orders/orders.controller.ts", `import { Controller, Get, Post, Delete, All, Param, UseGuards } from '@nestjs/common';

@Controller('api/orders')
export class OrdersController {
  constructor(private readonly orders: OrdersService) {}

  /** Lists the orders. */
  @Get()
  findAll() { return this.orders.all(); }

  @Get(':id')
  @UseGuards(AuthGuard)
  async findOne(@Param('id') id: string) { return this.orders.one(id); }

  @Post(['', 'bulk'])
  public create(@Body() body: CreateOrder) {}

  @Delete('/:id/lines/:line')
  removeLine() {}
}

@Controller({ path: 'health', version: '1' })
export class HealthController {
  @All()
  check() {}
}

@Controller()
export class RootController {
  @Get('ping')
  ping() {}
}
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"GET", "/api/orders", "findAll"},
		{"GET", "/api/orders/:x", "findOne"},
		{"POST", "/api/orders", "create"},
		{"POST", "/api/orders/bulk", "create"},
		{"DELETE", "/api/orders/:x/lines/:x", "removeLine"},
		{"", "/health", "check"},
		{"GET", "/ping", "ping"},
	} {
		endpoint := wantEndpoint(t, facts, "http", want.method, want.address)
		if endpoint.Symbol != want.symbol || endpoint.Mount != nestGlobalMount {
			t.Errorf("%s %s is answered by %q on %q, want %q", want.method, want.address, endpoint.Symbol, endpoint.Mount, want.symbol)
		}
	}
	if doc := endpointOf(facts, "http", "GET", "/api/orders"); doc != nil && doc.Doc != "Lists the orders." {
		t.Errorf("the doc of findAll is %q", doc.Doc)
	}

	other := analyze(t, "src/other.ts", `import { Controller, Get } from 'some-decorators';
@Controller('api/x')
export class X {
  @Get('y')
  y() {}
}
`)
	if len(other.Endpoints) != 0 {
		t.Errorf("decorators of another library gave %+v", other.Endpoints)
	}

	main := analyze(t, "src/main.ts", `import { NestFactory } from '@nestjs/core';
async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('v1');
  await app.listen(3000);
}
bootstrap();
`)
	wantMount(t, main, nestGlobalMount, "/v1", architecture.MountAnywhere)
}

// TestKeyedTablesOfRoutesGiveTheirRoutes checks a table keyed by method and path: two entries or
// more whose values are functions are routes, and a table of other things keyed the same way is not.
func TestKeyedTablesOfRoutesGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/server.ts", `import http from 'node:http';
const routes = {
  "GET /api/orders": listOrders,
  'POST /api/orders': requireAuth(createOrder),
  "DELETE /api/orders/:id": (req, res) => removeOrder(req, res),
  "ANY /api/health": health.check,
};
http.createServer((req, res) => routes[req.method + ' ' + req.url]?.(req, res)).listen(8080);
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"GET", "/api/orders", "listOrders"},
		{"POST", "/api/orders", "createOrder"},
		{"DELETE", "/api/orders/:x", "removeOrder"},
		{"", "/api/health", "check"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", want.method, want.address); endpoint.Symbol != want.symbol {
			t.Errorf("%s %s is answered by %q, want %q", want.method, want.address, endpoint.Symbol, want.symbol)
		}
	}

	for name, source := range map[string]string{
		"src/access.ts": `export const access = {
  "GET /api/orders": "read",
  "POST /api/orders": "write",
  "DELETE /api/orders": ADMIN,
};`,
		"src/single.ts": `export const one = { "GET /api/orders": listOrders };`,
	} {
		if facts := analyze(t, name, source); len(facts.Endpoints) != 0 {
			t.Errorf("%s gave %+v", name, facts.Endpoints)
		}
	}
}

// TestRouteTableObjectsGiveTheirRoutes checks routes written as objects with a method, a path and
// a handler, also with a regular expression as the path, and that a website's list of the
// requests that it makes is not taken for routes.
func TestRouteTableObjectsGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/routes.js", `export const routes = [
  { method: 'GET', path: '/api/items', handler: listItems },
  { method: "post", path: "/api/items", handle: async (req) => createItem(req) },
  { method: 'GET', path: /^\/api\/items\/([^/]+)$/, handler: showItem },
  { method: 'GET', path: /^\/files\/(.*)$/, handler: serveFile },
  { method: 'GET', path: /^\/x(?=y)$/, handler: odd },
  { method: 'GET', path: '/api/report', handler: 'report' },
];
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"GET", "/api/items", "listItems"},
		{"POST", "/api/items", "createItem"},
		{"GET", "/api/items/:x", "showItem"},
		{"GET", "/files/", "serveFile"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", want.method, want.address); endpoint.Symbol != want.symbol {
			t.Errorf("%s %s is answered by %q, want %q", want.method, want.address, endpoint.Symbol, want.symbol)
		}
	}
	noEndpoint(t, facts, "GET", "/api/report")
	if len(facts.Endpoints) != 4 {
		t.Errorf("the endpoints are %+v", facts.Endpoints)
	}

	website := analyze(t, "web/src/requests.ts", `export const requests = [
  { method: 'GET', path: '/api/items', action: loadItems },
  { method: 'POST', path: '/api/items', resolve: (x) => save(x) },
];
`)
	if len(website.Endpoints) != 0 {
		t.Errorf("a website's list of requests gave %+v", website.Endpoints)
	}
	server := analyze(t, "src/server.ts", `const table = [
  { method: 'GET', path: '/api/items', action: loadItems },
];
Bun.serve({ fetch: dispatch(table) });
`)
	wantEndpoint(t, server, "http", "GET", "/api/items")
}

// TestBunServeRoutesGiveTheirRoutes checks the routes of Bun.serve: a route with methods, a route
// with one handler for every method, a static response, a subtree and a route left to fetch.
func TestBunServeRoutesGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/index.ts", `const server = Bun.serve({
  port: 3000,
  routes: {
    "/api/status": new Response("OK"),
    "/api/users/:id": { GET: getUser, PUT: req => updateUser(req) },
    "/api/posts": { GET: () => listPosts(), POST: createPost },
    "/static/*": serveStatic,
    "/legacy": false,
  },
  fetch(req) { return new Response("Not Found", { status: 404 }); },
});
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"", "/api/status", ""},
		{"GET", "/api/users/:x", "getUser"},
		{"PUT", "/api/users/:x", "updateUser"},
		{"GET", "/api/posts", "listPosts"},
		{"POST", "/api/posts", "createPost"},
		{"", "/static/", "serveStatic"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", want.method, want.address); endpoint.Symbol != want.symbol {
			t.Errorf("%s %s is answered by %q, want %q", want.method, want.address, endpoint.Symbol, want.symbol)
		}
	}
	noEndpoint(t, facts, "", "/legacy")
	wantEntry(t, facts, "server")

	other := analyze(t, "src/other.ts", `const config = { routes: { "/a": a, "/b": b } };
Other.serve(config);
`)
	if len(other.Endpoints) != 0 {
		t.Errorf("routes outside Bun.serve gave %+v", other.Endpoints)
	}
}

// TestFirebaseFunctionsAndTheirCalls checks the functions of Firebase that answer web requests, by
// their exported names, an application that onRequest serves under the function's name, and the
// calls of httpsCallable.
func TestFirebaseFunctionsAndTheirCalls(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "functions/src/index.ts", `import { onCall, onRequest } from 'firebase-functions/v2/https';
import * as functions from 'firebase-functions';
import express from 'express';

export const approveItem = onCall(async (request) => approve(request.data));
exports.signDocument = functions.region('europe-west1').https.onRequest((req, res) => sign(req, res));

const app = express();
app.get('/orders', listOrders);
export const api = onRequest(app);
export const nightly = onSchedule('every day 03:00', clean);
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"POST", "/approveItem", "approveItem"},
		{"", "/signDocument", "signDocument"},
		{"", "/api", "api"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", want.method, want.address); endpoint.Symbol != want.symbol {
			t.Errorf("%s %s is answered by %q, want %q", want.method, want.address, endpoint.Symbol, want.symbol)
		}
	}
	if orders := wantEndpoint(t, facts, "http", "GET", "/orders"); orders.Mount != "app" {
		t.Errorf("the route of the served application is mounted on %q", orders.Mount)
	}
	wantMount(t, facts, "app", "/api", architecture.MountDefault)
	noEndpoint(t, facts, "POST", "/nightly")

	plain := analyze(t, "src/server.ts", `const onCall = (x) => x;
export const approveItem = onCall(handler);
`)
	if len(plain.Endpoints) != 0 {
		t.Errorf("onCall outside Firebase gave %+v", plain.Endpoints)
	}

	website := analyze(t, "web/src/api.ts", `import { getFunctions, httpsCallable } from 'firebase/functions';
export async function approve(id: string) {
  return httpsCallable(getFunctions(), 'approveItem')({ id });
}
`)
	if call := wantCall(t, website, "http", "POST", "/approveItem"); call.Symbol != "approve" {
		t.Errorf("the call is made by %q", call.Symbol)
	}

	helper := analyze(t, "web/src/functions.ts", `import { getFunctions, httpsCallable } from 'firebase/functions';
const functions = getFunctions();
const callFunction = (name: string, data: unknown) => httpsCallable(functions, name)(data);
export const rejectItem = (id: string) => callFunction('rejectItem', { id });
export const other = (id: string) => notAHelper('otherItem', { id });
`)
	if call := wantCall(t, helper, "http", "POST", "/rejectItem"); call.Symbol != "rejectItem" {
		t.Errorf("the call through the helper is made by %q", call.Symbol)
	}
	if call := callOf(helper, "http", "POST", "/otherItem"); call != nil {
		t.Errorf("a function that is no helper made %+v", call)
	}
}

// TestSupabaseEdgeFunctionsAndTheirCalls checks an Edge Function of Supabase, which answers at
// /functions/v1 and its folder's name, a router inside a function, and supabase.functions.invoke.
func TestSupabaseEdgeFunctionsAndTheirCalls(t *testing.T) {
	t.Parallel()
	plain := analyze(t, "supabase/functions/send-invite/index.ts", `Deno.serve(async (req) => {
  return new Response("sent");
});
`)
	wantEndpoint(t, plain, "http", "", "/functions/v1/send-invite/")

	routed := analyze(t, "supabase/functions/orders/index.ts", `import { Hono } from 'jsr:@hono/hono';
const app = new Hono();
app.get('/orders/:id', (c) => c.json({}));
app.get('/elsewhere', (c) => c.json({}));
Deno.serve(app.fetch);
`)
	wantEndpoint(t, routed, "http", "GET", "/functions/v1/orders/:x")
	wantEndpoint(t, routed, "http", "GET", "/elsewhere")
	noEndpoint(t, routed, "", "/functions/v1/orders/")

	shared := analyze(t, "supabase/functions/_shared/cors.ts", `Deno.serve(() => new Response(""));`)
	if len(shared.Endpoints) != 0 {
		t.Errorf("a shared folder gave %+v", shared.Endpoints)
	}

	website := analyze(t, "web/src/invite.ts", `export async function invite(email: string) {
  return supabase.functions.invoke('send-invite', { body: { email } });
}
export async function order(id: string) {
  return supabase.functions.invoke('orders/' + id, { method: 'GET' });
}
`)
	wantCall(t, website, "http", "POST", "/functions/v1/send-invite")
	if call := callOf(website, "http", "GET", "/functions/v1/orders"); call != nil {
		t.Errorf("a name with a variable part was read as %+v", call)
	}
}

// TestASPNETConventionalRoutingStatesItsPatternAndActions checks conventional routing in ASP.NET
// Core: the file that names a pattern states its fixed prefix as a mount, a pattern of another
// shape states nothing, and a controller without attribute routes states its public actions.
func TestASPNETConventionalRoutingStatesItsPatternAndActions(t *testing.T) {
	t.Parallel()
	for pattern, want := range map[string]bool{
		"{controller=Home}/{action=Index}/{id?}":    true,
		"api/{controller}/{action}/{id?}":           true,
		"{area:exists}/{controller}/{action}/{id?}": true,
		"{action}/{controller}":                     true,
		"{controller}/{action}/{id}":                true,
		"blog/{*article}":                           false,
		"{controller}-{action}":                     false,
		"{id?}/{controller}/{action}":               false,
	} {
		facts := analyze(t, "Program.cs", `var app = builder.Build();
app.MapControllerRoute(
    name: "default",
    pattern: "`+pattern+`");
app.Run();
`)
		mount := mountOn(facts, architecture.ConventionalMount, "/"+pattern)
		if !want && len(facts.Mounts) > 0 || want && (mount == nil || mount.Import != architecture.MountAnywhere) {
			t.Errorf("the pattern %q gives the mounts %+v, want a mount: %v", pattern, facts.Mounts, want)
		}
	}
	plain := analyze(t, "Program.cs", "app.MapDefaultControllerRoute();\n")
	wantMount(t, plain, architecture.ConventionalMount, "/{controller=Home}/{action=Index}/{id?}", architecture.MountAnywhere)

	controller := analyze(t, "Controllers/OrdersController.cs", `public class OrdersController : Controller
{
    public IActionResult Details(int id) => View();

    [HttpPost]
    public async Task<IActionResult> SaveAsync(Order order) => View();

    [NonAction]
    public void Helper() {}

    private void Hidden() {}

    public static void Shared() {}
}
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"", "/orders/details", "Details"},
		{"POST", "/orders/save", "SaveAsync"},
	} {
		endpoint := wantEndpoint(t, controller, "http", want.method, want.address)
		if endpoint.Symbol != want.symbol || endpoint.Mount != architecture.ConventionalMount {
			t.Errorf("%s %s is answered by %q on %q", want.method, want.address, endpoint.Symbol, endpoint.Mount)
		}
	}
	if len(controller.Endpoints) != 2 {
		t.Errorf("the endpoints are %+v", controller.Endpoints)
	}

	area := analyze(t, "Areas/Admin/Controllers/UsersController.cs", `[Area("Admin")]
public class UsersController : Controller
{
    public IActionResult Index() => View();
}
`)
	if endpoint := wantEndpoint(t, area, "http", "", "/admin/users/index"); endpoint.Mount != architecture.ConventionalAreaMount {
		t.Errorf("the action of the area is mounted on %q", endpoint.Mount)
	}
}

// TestConventionalAddressPutsTheNamesIntoAPattern checks the address of an action of ASP.NET Core
// in a pattern of conventional routing: parts in any order, an area, a required parameter, and the
// parts that a request may leave out, which make the address answer everything below it.
func TestConventionalAddressPutsTheNamesIntoAPattern(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ pattern, area, want string }{
		{"{controller=Home}/{action=Index}/{id?}", "", "/orders/details/"},
		{"api/{controller}/{action}", "", "/api/orders/details"},
		{"{action}/{controller}", "", "/details/orders"},
		{"{controller}/{action}/{id}", "", "/orders/details/:x"},
		{"shop/{controller}/{action}/{*rest}", "", "/shop/orders/details/"},
		{"{area:exists}/{controller=Home}/{action=Index}/{id?}", "Admin", "/admin/orders/details/"},
		{"{area:exists}/{controller}/{action}", "", ""},
		{"{controller}/{action}", "Admin", ""},
		{"blog/{*article}", "", ""},
		{"{controller}-{action}", "", ""},
	} {
		got, ok := architecture.ConventionalAddress(test.pattern, test.area, "Orders", "Details")
		if !ok {
			got = ""
		}
		if got != test.want {
			t.Errorf("the pattern %q with the area %q gives %q, want %q", test.pattern, test.area, got, test.want)
		}
	}
}

// TestPlainPHPPagesAnswerAtTheirAddress checks a PHP script under a document root, an index.php
// that answers its folder, and the scripts that are not pages: a name with an underscore, a file
// outside a document root, a Blade template, a front controller and a file of routes.
func TestPlainPHPPagesAnswerAtTheirAddress(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]string{
		"public/orders/save.php":             "/orders/save.php",
		"site/public_html/contact/index.php": "/contact",
		"htdocs/index.php":                   "/",
	} {
		facts := analyze(t, file, "<?php\necho 'hello';\n")
		if endpoint := wantEndpoint(t, facts, "http", "", want); endpoint.Mount != architecture.DocumentPage {
			t.Errorf("%s answers on %q", file, endpoint.Mount)
		}
	}
	for file, source := range map[string]string{
		"public/_partials/nav.php":    "<?php echo 'nav';\n",
		"src/orders/save.php":         "<?php echo 'x';\n",
		"public/views/page.blade.php": "<?php echo 'x';\n",
		"public/index.php":            "<?php\nrequire __DIR__.'/../vendor/autoload.php';\n$app->run();\n",
		"public/routes.php":           "<?php\nRoute::get('/x', [XController::class, 'index']);\n",
	} {
		facts := analyze(t, file, source)
		for _, endpoint := range facts.Endpoints {
			if endpoint.Mount == architecture.DocumentPage {
				t.Errorf("%s gave the page %+v", file, endpoint)
			}
		}
	}
}

// TestLaravelRoutesNameTheirController checks that a Laravel route names the controller whose
// method answers it, in the forms of an array, of a text with an @, of a resource and of a list of
// resources, and that a closure names none.
func TestLaravelRoutesNameTheirController(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "routes/web.php", `<?php
use App\Http\Controllers\UserController;
Route::get('/users', [UserController::class, 'index']);
Route::post('/users', 'UserController@store');
Route::get('/admin', [\App\Http\Controllers\Admin\HomeController::class, 'show']);
Route::get('/ping', function () { return 'pong'; });
Route::resource('photos', PhotoController::class)->only(['index']);
Route::resources(['posts' => PostController::class, 'tags' => TagController::class]);
`)
	for _, want := range []struct{ method, address, symbol, owner string }{
		{"GET", "/users", "index", `\App\Http\Controllers\UserController`},
		{"POST", "/users", "store", `\App\Http\Controllers\UserController`},
		{"GET", "/admin", "show", `\App\Http\Controllers\Admin\HomeController`},
		{"GET", "/ping", "", ""},
		{"GET", "/photos", "index", "PhotoController"},
		{"GET", "/posts/:x", "show", "PostController"},
		{"DELETE", "/tags/:x", "destroy", "TagController"},
	} {
		endpoint := wantEndpoint(t, facts, "http", want.method, want.address)
		if endpoint.Symbol != want.symbol || endpoint.Owner != want.owner {
			t.Errorf("%s %s is answered by %q of %q, want %q of %q", want.method, want.address, endpoint.Symbol, endpoint.Owner, want.symbol, want.owner)
		}
	}
}

// TestServerlessFunctionsGiveTheirRoutes checks the events of web requests of a configuration of
// the Serverless Framework, in the block, flow and text forms of http and httpApi, with variables
// and greedy parts in their paths, and the inclusions of other files. Other events, an event http
// without a method, a YAML file without functions and a configuration in a test folder give nothing.
func TestServerlessFunctionsGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "services/orders/serverless.yml", `service: orders # the order service
provider:
  name: aws
functions:
  createOrder:
    handler: src/handlers/orders.create
    events:
      - http:
          path: orders
          method: post
      - http: { path: 'orders/{id}', method: put }
  showOrder:
    handler: src/handlers/orders.show
    events:
      - httpApi: 'GET /orders/{id}'
      - httpApi:
          method: DELETE
          path: /orders/{id}
      - httpApi: 'GET /${self:custom.base}/orders/${opt:stage, "dev"}/report'
      - http:
          path: no-method
  everything:
    handler: handler.main
    events:
      - http:
          path: proxy/{proxy+}
          method: any
      - httpApi: '*'
  nightly:
    handler: src/jobs.nightly
    events:
      - schedule: rate(1 day)
  more: ${file(./more-functions.yml)}
resources: ${file(./resources.yml)}
`)
	for _, want := range []struct{ method, address, symbol, owner, mount string }{
		{"POST", "/orders", "create", "./src/handlers/orders", "serverless-fn:functions.createOrder"},
		{"PUT", "/orders/:x", "create", "./src/handlers/orders", "serverless-fn:functions.createOrder"},
		{"GET", "/orders/:x", "show", "./src/handlers/orders", "serverless-fn:functions.showOrder"},
		{"DELETE", "/orders/:x", "show", "./src/handlers/orders", "serverless-fn:functions.showOrder"},
		{"GET", "/:x/orders/:x/report", "show", "./src/handlers/orders", "serverless-fn:functions.showOrder"},
		{"", "/proxy/", "main", "./handler", "serverless-fn:functions.everything"},
		{"", "/:x/", "main", "./handler", "serverless-fn:functions.everything"},
	} {
		endpoint := wantEndpoint(t, facts, "http", want.method, want.address)
		if endpoint.Symbol != want.symbol || endpoint.Owner != want.owner || endpoint.Mount != want.mount {
			t.Errorf("%s %s is answered by %q of %q under %q", want.method, want.address, endpoint.Symbol, endpoint.Owner, endpoint.Mount)
		}
	}
	if len(facts.Endpoints) != 7 {
		t.Errorf("the endpoints are %+v", facts.Endpoints)
	}
	wantMount(t, facts, "serverless-config", "", architecture.MountLocal)
	wantMount(t, facts, "serverless-include:functions.more", "./more-functions.yml", architecture.MountLocal)
	wantMount(t, facts, "serverless-include:resources", "./resources.yml", architecture.MountLocal)

	included := analyze(t, "services/orders/config/functions.yml", `functions:
  - ${file(./users.yml):userFunctions}
  - listItems:
      handler: src/items.list
      events:
        - httpApi: GET /items
`)
	if items := wantEndpoint(t, included, "http", "GET", "/items"); items.Mount != "serverless-fn:functions.listItems" {
		t.Errorf("the included function carries %q", items.Mount)
	}
	for _, mount := range included.Mounts {
		if mount.Name == "serverless-include:functions" && mount.On != "userFunctions" {
			t.Errorf("the inclusion is %+v", mount)
		}
		if mount.Name == "serverless-config" {
			t.Errorf("an included file states that it is a configuration")
		}
	}
	wantMount(t, included, "serverless-include:functions", "./users.yml", architecture.MountLocal)

	for name, content := range map[string]string{
		"deploy/values.yaml":           "replicas: 2\nimage:\n  tag: latest\n",
		"test/fixtures/serverless.yml": "functions:\n  a:\n    handler: a.b\n    events:\n      - httpApi: 'GET /x'\n",
	} {
		if other := analyze(t, name, content); other != nil && (len(other.Endpoints) != 0 || len(other.Mounts) != 0) {
			t.Errorf("%s gave %+v and %+v", name, other.Endpoints, other.Mounts)
		}
	}
}

// TestPythonKeyedTablesOfRoutesGiveTheirRoutes checks a table keyed by method and path in Python,
// with a name, a lambda and a wrapped function as values, and a table of other things keyed the
// same way.
func TestPythonKeyedTablesOfRoutesGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "app/handler.py", `ROUTES = {
    "POST /v1/claim": claim_draft,
    "GET /v1/paths/{slug}": lambda e, s: get_path(s, e),
    'DELETE /v1/paths/{slug}': login_required(views.remove_path),
}

def handler(event, context):
    return ROUTES[event["routeKey"]](event, context)
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"POST", "/v1/claim", "claim_draft"},
		{"GET", "/v1/paths/:x", "get_path"},
		{"DELETE", "/v1/paths/:x", "remove_path"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", want.method, want.address); endpoint.Symbol != want.symbol {
			t.Errorf("%s %s is answered by %q, want %q", want.method, want.address, endpoint.Symbol, want.symbol)
		}
	}
	access := analyze(t, "app/access.py", `ACCESS = {
    "GET /v1/claim": "read",
    "POST /v1/claim": ADMIN,
    "PUT /v1/claim": None,
}
`)
	if len(access.Endpoints) != 0 {
		t.Errorf("a table of access levels gave %+v", access.Endpoints)
	}
}

// TestServerlessAnchorsAliasesAndMergesGiveTheirRoutes checks a configuration of the Serverless
// Framework that names its events through an alias and its handler through a merge with <<. A key
// of the map itself wins over the merged one. A map that only an anchor names, and that is no
// function, gives nothing.
func TestServerlessAnchorsAliasesAndMergesGiveTheirRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "serverless.yml", `custom:
  apiEvents: &apiEvents
    - httpApi: GET /anchored
  base: &base
    handler: src/base.handle
functions:
  anchored:
    handler: src/anchored.handle
    events: *apiEvents
  merged:
    <<: *base
    events:
      - httpApi: GET /merged
  overridden:
    <<: *base
    handler: src/own.handle
    events:
      - httpApi: GET /own
`)
	for _, want := range []struct{ address, owner string }{
		{"/anchored", "./src/anchored"},
		{"/merged", "./src/base"},
		{"/own", "./src/own"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", "GET", want.address); endpoint.Owner != want.owner {
			t.Errorf("GET %s is answered in %q, want %q", want.address, endpoint.Owner, want.owner)
		}
	}
	if len(facts.Endpoints) != 3 {
		t.Errorf("the endpoints are %+v", facts.Endpoints)
	}
}

// TestServerlessFunctionsWithInclusionsWaitForTheJoin checks that a function that holds an
// inclusion in its own values gives no routes in the analysis and states where it stands, so that
// the join step reads it with the included values in place. A function without one gives its
// routes as before.
func TestServerlessFunctionsWithInclusionsWaitForTheJoin(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "serverless.yml", `functions:
  orders:
    handler: src/orders.list
    events: ${file(./events.yml):orders}
  mixed:
    handler: src/mixed.run
    events:
      - httpApi: GET /mixed
      - ${file(./events.yml):single}
  named:
    handler: ${file(./handlers.yml):report}
    events:
      - httpApi: GET /reports
  plain:
    handler: src/plain.run
    events:
      - httpApi: GET /plain
  configured:
    handler: src/configured.run
    environment: ${file(./env.yml)}
    events:
      - httpApi: GET /configured
`)
	if endpoint := wantEndpoint(t, facts, "http", "GET", "/plain"); endpoint.Mount != "serverless-fn:functions.plain" {
		t.Errorf("the plain function carries %q", endpoint.Mount)
	}
	// An inclusion outside the handler and the events does not decide a route.
	if endpoint := wantEndpoint(t, facts, "http", "GET", "/configured"); endpoint.Mount != "serverless-fn:functions.configured" {
		t.Errorf("the configured function carries %q", endpoint.Mount)
	}
	if len(facts.Endpoints) != 2 {
		t.Errorf("the endpoints are %+v", facts.Endpoints)
	}
	for _, name := range []string{"orders", "mixed", "named"} {
		wantMount(t, facts, "serverless-deferred:functions."+name, "", architecture.MountLocal)
	}
}
