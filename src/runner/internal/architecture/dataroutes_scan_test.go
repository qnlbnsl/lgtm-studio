package architecture

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// wantJoins checks, for each symbol of a website, the endpoint that its request reaches, the file
// that answers it and the quality of the match. An empty id says that the request must reach nothing.
func wantJoins(t *testing.T, scan *linkv1.ArchitectureScan, joins []struct{ symbol, id, path, match string }) {
	t.Helper()
	for _, test := range joins {
		endpoint, match := joined(t, scan, test.symbol)
		if test.id == "" {
			if endpoint != nil || match != matchNone {
				t.Errorf("%s reaches %s by %q, want nothing", test.symbol, endpoint.GetId(), match)
			}
			continue
		}
		if endpoint == nil || endpoint.GetId() != test.id || endpoint.GetPath() != test.path || match != test.match {
			var ids []string
			for _, one := range scan.GetEndpoints() {
				ids = append(ids, one.GetId()+" @ "+one.GetPath())
			}
			t.Errorf("%s reaches %v by %q, want %s in %s by %s; the endpoints are %s", test.symbol, endpoint.GetId(), match, test.id, test.path, test.match, strings.Join(ids, ", "))
		}
	}
}

// TestARequestMeetsRoutesThatNoRouterCallDeclares checks, at the scan, that a website's requests
// reach the routes of a NestJS controller behind the global prefix of its application, of a table
// keyed by method and path, of a table of route objects, of Bun.serve, of a Firebase function and
// of an application that Firebase serves, and of a Supabase Edge Function. Requests of another
// method or of another address reach nothing.
func TestARequestMeetsRoutesThatNoRouterCallDeclares(t *testing.T) {
	t.Parallel()
	website := `export async function nestOrder(id: string) { return fetch(` + "`/v1/orders/${id}`" + `); }
export async function nestWrongMethod(id: string) { return fetch(` + "`/v1/orders/${id}`" + `, { method: "PUT" }); }
export async function stock() { return fetch("/stock/levels"); }
export async function dropStock() { return fetch("/stock/levels", { method: "PATCH" }); }
export async function item(id: string) { return fetch(` + "`/catalog/items/${id}`" + `); }
export async function user(id: string) { return fetch(` + "`/people/users/${id}`" + `, { method: "PUT" }); }
export async function approve(id: string) { return httpsCallable(getFunctions(), "approveItem")({ id }); }
export async function reports() { return fetch("/api/reports"); }
export async function invite(email: string) { return supabase.functions.invoke("send-invite", { body: { email } }); }
export async function nothing() { return supabase.functions.invoke("no-such-function"); }
const callFunction = (name: string, data: unknown) => httpsCallable(getFunctions(), name)(data);
export const approveByHelper = (id: string) => callFunction("approveItem", { id });
export async function claim(slug: string) { return fetch(` + "`/claims/paths/${slug}`" + `); }
`
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts":   `import { getFunctions, httpsCallable } from "firebase/functions";` + "\n" + website,
		"api/package.json": `{"name": "shop-api", "private": true, "dependencies": {"@nestjs/common": "10.0.0", "@nestjs/core": "10.0.0"}}`,
		"api/src/main.ts": `import { NestFactory } from '@nestjs/core';
import { AppModule } from './app.module';
async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('v1');
  await app.listen(3000);
}
bootstrap();
`,
		"api/src/orders/orders.controller.ts": `import { Controller, Get, Param } from '@nestjs/common';
@Controller('orders')
export class OrdersController {
  @Get(':id')
  findOne(@Param('id') id: string) { return id; }
}
`,
		"stock/package.json": `{"name": "stock", "private": true}`,
		"stock/server.js": `const http = require('node:http');
const routes = {
  'GET /stock/levels': listLevels,
  'POST /stock/levels': addLevel,
};
http.createServer((req, res) => routes[req.method + ' ' + req.url](req, res)).listen(8081);
`,
		"catalog/package.json": `{"name": "catalog", "private": true}`,
		"catalog/routes.js": `module.exports = [
  { method: 'GET', path: /^\/catalog\/items\/([^/]+)$/, handler: showItem },
  { method: 'DELETE', path: '/catalog/items/{id}', handler: removeItem },
];
`,
		"people/package.json": `{"name": "people", "private": true}`,
		"people/index.ts": `Bun.serve({
  routes: {
    "/people/users/:id": { GET: getUser, PUT: updateUser },
  },
});
`,
		"functions/package.json": `{"name": "functions", "private": true}`,
		"functions/src/index.ts": `import { onCall, onRequest } from 'firebase-functions/v2/https';
import express from 'express';
export const approveItem = onCall(async (request) => approve(request.data));
const app = express();
app.get('/reports', listReports);
export const api = onRequest(app);
`,
		"supabase/functions/send-invite/index.ts": `Deno.serve(async (req) => new Response("sent"));
`,
		"claims/handler.py": `ROUTES = {
    "POST /claims/drafts": claim_draft,
    "GET /claims/paths/{slug}": lambda e, s: get_path(s, e),
}
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"nestOrder", "http GET /v1/orders/:x", "api/src/orders/orders.controller.ts", matchPattern},
		{"nestWrongMethod", "", "", ""},
		{"stock", "http GET /stock/levels", "stock/server.js", matchExact},
		{"dropStock", "", "", ""},
		{"item", "http GET /catalog/items/:x", "catalog/routes.js", matchPattern},
		{"user", "http PUT /people/users/:x", "people/index.ts", matchPattern},
		{"approve", "http POST /approveItem", "functions/src/index.ts", matchExact},
		{"approveByHelper", "http POST /approveItem", "functions/src/index.ts", matchExact},
		{"reports", "http GET /api/reports", "functions/src/index.ts", matchExact},
		{"invite", "http /functions/v1/send-invite/", "supabase/functions/send-invite/index.ts", matchExact},
		{"nothing", "", "", ""},
		{"claim", "http GET /claims/paths/:x", "claims/handler.py", matchPattern},
	})
}

// TestARequestMeetsAConventionalActionAndAPlainPHPPage checks, at the scan, that a website's
// requests reach the actions of an ASP.NET Core controller through the pattern of conventional
// routing that another file names, and the pages of plain PHP under a document root. A script that
// another script includes, a script beside a front controller, and the actions of a controller in
// a project without a pattern reach nothing.
func TestARequestMeetsAConventionalActionAndAPlainPHPPage(t *testing.T) {
	t.Parallel()
	controller := `namespace Shop.Web.Controllers;
public class OrdersController : Controller
{
    public IActionResult Details(int id) => View();

    [HttpPost]
    public IActionResult Save(Order order) => View();

    [NonAction]
    public void Helper() {}
}
`
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function details(id: string) { return fetch(` + "`/Orders/Details/${id}`" + `); }
export async function save() { return fetch("/orders/save", { method: "POST" }); }
export async function helper() { return fetch("/orders/helper"); }
export async function savePage() { return fetch("/orders/save.php", { method: "POST" }); }
export async function contact() { return fetch("/contact"); }
export async function header() { return fetch("/header.php"); }
export async function extra() { return fetch("/extra.php"); }
`,
		"Shop.Web/Shop.Web.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Shop.Web/Program.cs": `var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();
app.MapControllerRoute(
    name: "default",
    pattern: "{controller=Home}/{action=Index}/{id?}");
app.Run();
`,
		"Shop.Web/Controllers/OrdersController.cs": controller,
		"site/public/orders/save.php": `<?php
require __DIR__ . '/../header.php';
echo 'saved';
`,
		"site/public/header.php":        "<?php echo '<header>';\n",
		"site/public/contact/index.php": "<?php echo 'contact';\n",
		"laravel/public/index.php": `<?php
require __DIR__.'/../vendor/autoload.php';
$app->run();
`,
		"laravel/public/extra.php": "<?php echo 'extra';\n",
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"details", "http /orders/details/", "Shop.Web/Controllers/OrdersController.cs", matchPattern},
		{"save", "http POST /orders/save/", "Shop.Web/Controllers/OrdersController.cs", matchExact},
		{"helper", "", "", ""},
		{"savePage", "http /orders/save.php", "site/public/orders/save.php", matchExact},
		{"contact", "http /contact", "site/public/contact/index.php", matchExact},
		{"header", "", "", ""},
		{"extra", "", "", ""},
	})

	// Without a pattern, nothing reaches the controller's actions.
	bare := smallCheckout(t, map[string]string{
		"web/package.json":                         `{"name": "shop-web", "private": true}`,
		"web/src/api.ts":                           `export async function save() { return fetch("/orders/save", { method: "POST" }); }` + "\n",
		"Shop.Web/Shop.Web.csproj":                 `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Shop.Web/Program.cs":                      "var app = builder.Build();\napp.MapControllers();\napp.Run();\n",
		"Shop.Web/Controllers/OrdersController.cs": controller,
	})
	wantJoins(t, scanFixture(t, bare, Options{}), []struct{ symbol, id, path, match string }{{"save", "", "", ""}})
}

// TestARequestMeetsConventionalActionsThroughEveryPattern checks, at the scan, an application of
// ASP.NET Core with three patterns of conventional routing: one for areas, one whose action comes
// before its controller, and the default one. An action is reached through each pattern that takes
// an area exactly when its controller has one, so a controller of an area is not reached without
// its area, and a controller without an area is not reached through the pattern of areas.
func TestARequestMeetsConventionalActionsThroughEveryPattern(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function details(id: string) { return fetch(` + "`/orders/details/${id}`" + `); }
export async function reversed() { return fetch("/go/details/orders"); }
export async function users() { return fetch("/admin/users/index"); }
export async function areaOfOrders() { return fetch("/admin/orders/details"); }
`,
		"Shop.Web/Shop.Web.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Shop.Web/Program.cs": `var app = builder.Build();
app.MapControllerRoute(name: "areas", pattern: "{area:exists}/{controller=Home}/{action=Index}/{id?}");
app.MapControllerRoute(name: "reversed", pattern: "go/{action}/{controller}");
app.MapControllerRoute(name: "default", pattern: "{controller=Home}/{action=Index}/{id?}");
app.Run();
`,
		"Shop.Web/Controllers/OrdersController.cs": `namespace Shop.Web.Controllers;
public class OrdersController : Controller
{
    public IActionResult Details(int id) => View();
}
`,
		"Shop.Web/Areas/Admin/Controllers/UsersController.cs": `namespace Shop.Web.Areas.Admin.Controllers;
[Area("Admin")]
public class UsersController : Controller
{
    public IActionResult Index() => View();
}
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"details", "http /orders/details/", "Shop.Web/Controllers/OrdersController.cs", matchPattern},
		{"reversed", "http /go/details/orders", "Shop.Web/Controllers/OrdersController.cs", matchExact},
		{"users", "http /admin/users/index/", "Shop.Web/Areas/Admin/Controllers/UsersController.cs", matchExact},
		{"areaOfOrders", "", "", ""},
	})
	if endpoint := endpointOf(scan, "http /users/index/"); endpoint != nil {
		t.Errorf("the controller of an area answers without its area in %s", endpoint.GetPath())
	}
}

// TestARequestMeetsARouteBehindAChainOfMountsInGoRustAndCSharp checks chains of three files in Go
// with chi, in Rust with axum and in C# with extension mappers: the program mounts a router under
// a prefix, that router mounts another under its own prefix, and the last one declares the route.
func TestARequestMeetsARouteBehindAChainOfMountsInGoRustAndCSharp(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function goOrder(id: string) { return fetch(` + "`/go/orders/${id}`" + `); }
export async function rustOrder(id: string) { return fetch(` + "`/rust/orders/${id}`" + `); }
export async function csOrder(id: string) { return fetch(` + "`/cs/v1/orders/${id}`" + `); }
`,
		"gosrv/go.mod": "module example.com/shop\n\ngo 1.22\n",
		"gosrv/cmd/server/main.go": `package main

import (
	"net/http"

	"example.com/shop/internal/api"
	"github.com/go-chi/chi/v5"
)

func main() {
	r := chi.NewRouter()
	r.Mount("/go", api.Router())
	http.ListenAndServe(":8080", r)
}
`,
		"gosrv/internal/api/router.go": `package api

import (
	"net/http"

	"example.com/shop/internal/orders"
	"github.com/go-chi/chi/v5"
)

func Router() http.Handler {
	r := chi.NewRouter()
	r.Mount("/orders", orders.Routes())
	return r
}
`,
		"gosrv/internal/orders/routes.go": `package orders

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/{id}", show)
	return r
}

func show(w http.ResponseWriter, r *http.Request) {}
`,
		"rustsrv/Cargo.toml": "[package]\nname = \"shop\"\nversion = \"0.1.0\"\n",
		"rustsrv/src/main.rs": `mod api;
mod orders;
use axum::Router;

#[tokio::main]
async fn main() {
    let app = Router::new().nest("/rust", api::api_routes());
    axum::serve(listener, app).await.unwrap();
}
`,
		"rustsrv/src/api.rs": `use axum::Router;

pub fn api_routes() -> Router {
    Router::new().nest("/orders", crate::orders::order_routes())
}
`,
		"rustsrv/src/orders.rs": `use axum::{routing::get, Router};

pub fn order_routes() -> Router {
    Router::new().route("/:id", get(show_order))
}

async fn show_order() {}
`,
		"Shop.Api/Shop.Api.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Shop.Api/Program.cs": `var app = builder.Build();
app.MapGroup("/cs").MapApi();
app.Run();
`,
		"Shop.Api/Endpoints/ApiEndpoints.cs": `public static class ApiEndpoints
{
    public static RouteGroupBuilder MapApi(this RouteGroupBuilder group)
    {
        group.MapGroup("/v1").MapOrders();
        return group;
    }
}
`,
		"Shop.Api/Endpoints/OrderEndpoints.cs": `public static class OrderEndpoints
{
    public static RouteGroupBuilder MapOrders(this RouteGroupBuilder group)
    {
        group.MapGet("/orders/{id}", (int id) => id);
        return group;
    }
}
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"goOrder", "http GET /go/orders/{id}", "gosrv/internal/orders/routes.go", matchPattern},
		{"rustOrder", "http GET /rust/orders/:x", "rustsrv/src/orders.rs", matchPattern},
		{"csOrder", "http GET /cs/v1/orders/:x", "Shop.Api/Endpoints/OrderEndpoints.cs", matchPattern},
	})
}

// TestALaravelRouteIsPlacedAtItsControllerMethod checks, at the scan, that a website's request
// reaches a Laravel route at the method of the controller that answers it, also for a resource and
// for a controller whose namespace a use statement or the route itself names. A closure stays in
// the file of routes. A route whose controller two files of one name define without a namespace to
// tell them apart goes to the first of them in path order, and a route whose method the controller
// does not define, as when it inherits the method, goes to the line of the class.
func TestALaravelRouteIsPlacedAtItsControllerMethod(t *testing.T) {
	t.Parallel()
	controller := func(space, class, methods string) string {
		return "<?php\nnamespace " + space + ";\n\nclass " + class + " extends Controller\n{\n" + methods + "}\n"
	}
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function users() { return fetch("/users"); }
export async function photo() { return fetch("/photos/42"); }
export async function report() { return fetch("/admin/report"); }
export async function ping() { return fetch("/ping"); }
export async function tags() { return fetch("/tags"); }
export async function legacy() { return fetch("/legacy/report"); }
export async function inherited() { return fetch("/users/export"); }
`,
		"routes/web.php": `<?php
use App\Http\Controllers\UserController;
use App\Http\Controllers\PhotoController;
use App\Http\Controllers\TagController;

Route::get('/users', [UserController::class, 'index']);
Route::resource('photos', PhotoController::class);
Route::get('/admin/report', [\App\Http\Controllers\Admin\ReportController::class, 'show']);
Route::get('/ping', function () { return 'pong'; });
Route::get('/tags', [TagController::class, 'index']);
Route::get('/legacy/report', [ReportController::class, 'show']);
Route::get('/users/export', [UserController::class, 'export']);
`,
		"app/Http/Controllers/UserController.php": controller(`App\Http\Controllers`, "UserController",
			"    /** Lists the users. */\n    public function index()\n    {\n        return view('users');\n    }\n"),
		"app/Http/Controllers/PhotoController.php": controller(`App\Http\Controllers`, "PhotoController",
			"    public function index() {}\n\n    public function show($id) {}\n"),
		"app/Http/Controllers/Admin/ReportController.php": controller(`App\Http\Controllers\Admin`, "ReportController",
			"    public function show() {}\n"),
		"app/Http/Controllers/Legacy/ReportController.php": controller(`App\Http\Controllers\Legacy`, "ReportController",
			"    public function show() {}\n"),
		"app/Http/Controllers/TagController.php":     controller(`App\Http\Controllers`, "TagController", "    public function index() {}\n"),
		"app/Http/Controllers/Old/TagController.php": controller(`App\Http\Controllers\Old`, "TagController", "    public function index() {}\n"),
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"users", "http GET /users", "app/Http/Controllers/UserController.php", matchExact},
		{"photo", "http GET /photos/:x", "app/Http/Controllers/PhotoController.php", matchPattern},
		{"report", "http GET /admin/report", "app/Http/Controllers/Admin/ReportController.php", matchExact},
		{"ping", "http GET /ping", "routes/web.php", matchExact},
		{"tags", "http GET /tags", "app/Http/Controllers/TagController.php", matchExact},
		{"legacy", "http GET /legacy/report", "app/Http/Controllers/Admin/ReportController.php", matchExact},
		{"inherited", "http GET /users/export", "app/Http/Controllers/UserController.php", matchExact},
	})
	if users := endpointOf(scan, "http GET /users"); users != nil && users.GetLine() != 7 {
		t.Errorf("the users route is at line %d of the controller", users.GetLine())
	}
	if export := endpointOf(scan, "http GET /users/export"); export != nil && export.GetLine() != 4 {
		t.Errorf("the inherited route is at line %d of the controller", export.GetLine())
	}
}

// TestARequestMeetsAServerlessFunctionAtItsHandler checks, at the scan, that a website's requests
// reach the functions of a Serverless Framework configuration at the export of the handler's file
// that answers them, and that a function whose handler file is not tracked stays in the
// configuration. A request of another method reaches nothing.
func TestARequestMeetsAServerlessFunctionAtItsHandler(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function create() { return fetch("/orders", { method: "POST" }); }
export async function show(id: string) { return fetch(` + "`/orders/${id}`" + `); }
export async function wrong(id: string) { return fetch(` + "`/orders/${id}`" + `, { method: "PATCH" }); }
export async function report() { return fetch("/reports/daily"); }
`,
		"services/orders/serverless.yml": `service: orders
functions:
  createOrder:
    handler: src/handlers/orders.create
    events:
      - http:
          path: orders
          method: post
  showOrder:
    handler: src/handlers/orders.show
    events:
      - httpApi: 'GET /orders/{id}'
  dailyReport:
    handler: src/missing.report
    events:
      - httpApi: 'GET /reports/daily'
`,
		"services/orders/package.json": `{"name": "orders", "private": true}`,
		"services/orders/src/handlers/orders.ts": `/** Makes an order. */
export const create = async (event) => ({ statusCode: 201 });

export async function show(event) {
  return { statusCode: 200 };
}
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"create", "http POST /orders", "services/orders/src/handlers/orders.ts", matchExact},
		{"show", "http GET /orders/:x", "services/orders/src/handlers/orders.ts", matchPattern},
		{"wrong", "", "", ""},
		{"report", "http GET /reports/daily", "services/orders/serverless.yml", matchExact},
	})
	if show := endpointOf(scan, "http GET /orders/:x"); show != nil && show.GetLine() != 4 {
		t.Errorf("the show function is at line %d of its handler", show.GetLine())
	}
}

// TestADerivedControllerTakesTheTemplateOfItsBase checks, at the scan, a controller without a
// [Route] of its own that derives from an abstract controller with one: its requests reach the
// base's actions under the base's template, with the derived controller's name for [controller].
// The base answers nothing under its own name.
func TestADerivedControllerTakesTheTemplateOfItsBase(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function order(id: string) { return fetch(` + "`/api/orders/${id}`" + `); }
export async function stock() { return fetch("/api/stock", { method: "POST" }); }
export async function crud(id: string) { return fetch(` + "`/api/crud/${id}`" + `); }
`,
		"Shop.Api/Shop.Api.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Shop.Api/Controllers/CrudController.cs": `namespace Shop.Api.Controllers;

[ApiController]
[Route("api/[controller]")]
public abstract class CrudController<T> : ControllerBase
{
    [HttpGet("{id}")]
    public IActionResult Get(int id) => Ok();

    [HttpPost]
    public IActionResult Create(T item) => Ok();
}
`,
		"Shop.Api/Controllers/OrdersController.cs": `namespace Shop.Api.Controllers;

public class OrdersController : CrudController<Order>
{
}
`,
		"Shop.Api/Controllers/StockController.cs": `namespace Shop.Api.Controllers;

public class StockController : CrudController<Stock>
{
}
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"order", "http GET /api/orders/:x", "Shop.Api/Controllers/OrdersController.cs", matchPattern},
		{"stock", "http POST /api/stock", "Shop.Api/Controllers/StockController.cs", matchExact},
		{"crud", "", "", ""},
	})
}

// TestARequestMeetsServerlessFunctionsThatAConfigurationIncludes checks, at the scan, the
// functions that a configuration of the Serverless Framework takes from other files with
// ${file(...)}: a map of functions under a key, a list of inclusions, one function in a file of its
// own, and a chain of inclusions. Each route is placed at its handler, relative to the folder of the
// configuration. A path with a variable meets a request by pattern. A cycle of inclusions ends, a
// chain longer than eight files stops, and an inclusion that leaves the checkout, that names an
// absolute path, that is a symbolic link to a file outside the checkout or that names a missing
// file gives nothing.
func TestARequestMeetsServerlessFunctionsThatAConfigurationIncludes(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function users() { return fetch("/users"); }
export async function items() { return fetch("/items"); }
export async function single() { return fetch("/single"); }
export async function report(id: string) { return fetch(` + "`/v1/reports/${id}`" + `); }
export async function loopA() { return fetch("/loop-a"); }
export async function loopB() { return fetch("/loop-b"); }
export async function deep8() { return fetch("/depth-8"); }
export async function deep9() { return fetch("/depth-9"); }
export async function escaped() { return fetch("/escaped"); }
export async function absolute() { return fetch("/absolute"); }
export async function linked() { return fetch("/linked"); }
`,
		"services/orders/package.json": `{"name": "orders", "private": true}`,
		"services/orders/serverless.yml": `service: orders
custom:
  version: v1
functions:
  - ${file(./config/functions.yml):functions}
  - single: ${file(./config/single.yml)}
    report:
      handler: src/reports.show
      events:
        - httpApi: 'GET /${self:custom.version}/reports/{id}'
  - ${file(./config/loop-a.yml)}
  - ${file(./config/depth-1.yml)}
  - ${file(../../../escaped.yml)}
  - ${file(/tmp/absolute.yml)}
  - ${file(./config/linked.yml)}
  - ${file(./config/missing.yml)}
`,
		"services/orders/config/functions.yml": `functions:
  - ${file(./users.yml):userFunctions}
  - listItems:
      handler: src/items.list
      events:
        - httpApi: GET /items
`,
		"services/orders/config/users.yml": `userFunctions:
  listUsers:
    handler: src/users.list
    events:
      - http:
          path: users
          method: get
`,
		"services/orders/config/single.yml": `handler: src/single.handle
events:
  - httpApi: GET /single
`,
		"services/orders/config/loop-a.yml": `- loopA:
    handler: src/loop.a
    events:
      - httpApi: GET /loop-a
- ${file(./loop-b.yml)}
`,
		"services/orders/config/loop-b.yml": `- loopB:
    handler: src/loop.b
    events:
      - httpApi: GET /loop-b
- ${file(./loop-a.yml)}
`,
		"services/orders/src/users.ts":   "export async function list() { return []; }\n",
		"services/orders/src/items.ts":   "export async function list() { return []; }\n",
		"services/orders/src/single.ts":  "export async function handle() { return {}; }\n",
		"services/orders/src/reports.ts": "export async function show() { return {}; }\n",
		"services/orders/src/loop.ts":    "export async function a() {}\n\nexport async function b() {}\n",
	}
	depth := ""
	for n := 1; n <= 10; n++ {
		number := strconv.Itoa(n)
		next := ""
		if n < 10 {
			next = "- ${file(./depth-" + strconv.Itoa(n+1) + ".yml)}\n"
		}
		files["services/orders/config/depth-"+number+".yml"] = "- depth" + number + ":\n    handler: src/depth.f" + number +
			"\n    events:\n      - httpApi: GET /depth-" + number + "\n" + next
		depth += "export async function f" + number + "() {}\n"
	}
	files["services/orders/src/depth.ts"] = depth
	root := smallCheckout(t, files)
	// A file outside the checkout, and a link to it inside.
	outside := t.TempDir()
	writeFile(t, outside, "functions.yml", "linked:\n  handler: src/users.list\n  events:\n    - httpApi: GET /linked\n")
	if err := os.Symlink(filepath.Join(outside, "functions.yml"), filepath.Join(root, "services", "orders", "config", "linked.yml")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "A link")
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"users", "http GET /users", "services/orders/src/users.ts", matchExact},
		{"items", "http GET /items", "services/orders/src/items.ts", matchExact},
		{"single", "http GET /single", "services/orders/src/single.ts", matchExact},
		{"report", "http GET /:x/reports/:x", "services/orders/src/reports.ts", matchPattern},
		{"loopA", "http GET /loop-a", "services/orders/src/loop.ts", matchExact},
		{"loopB", "http GET /loop-b", "services/orders/src/loop.ts", matchExact},
		{"deep8", "http GET /depth-8", "services/orders/src/depth.ts", matchExact},
		{"deep9", "", "", ""},
		{"escaped", "", "", ""},
		{"absolute", "", "", ""},
		{"linked", "", "", ""},
	})
}

// TestARequestMeetsAnExpressAppThatFirebaseServesFromAnotherFile checks, at the scan, an Express
// application that one file exports, by default or by name, and that the functions file serves
// with onRequest: its routes answer under the function's name. A request without that name meets
// nothing, and an exported application that nothing serves keeps its own addresses.
func TestARequestMeetsAnExpressAppThatFirebaseServesFromAnotherFile(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function item(id: string) { return fetch(` + "`/api/items/${id}`" + `); }
export async function stats() { return fetch("/adminApi/stats"); }
export async function bare(id: string) { return fetch(` + "`/items/${id}`" + `); }
export async function health() { return fetch("/health"); }
`,
		"functions/package.json": `{"name": "functions", "private": true, "dependencies": {"firebase-functions": "6.0.0", "express": "5.0.0"}}`,
		"functions/src/app.ts": `import express from "express";

const app = express();
app.get("/items/:id", getItem);

export function getItem(req, res) { res.json({}); }

export default app;
`,
		"functions/src/admin.ts": `import express from "express";

export const admin = express();
admin.get("/stats", (req, res) => res.json({}));
`,
		"functions/src/index.ts": `import { onRequest } from "firebase-functions/v2/https";
import app from "./app";
import { admin } from "./admin";

export const api = onRequest(app);
export const adminApi = onRequest({ region: "europe-west1" }, admin);
`,
		"server/package.json": `{"name": "server", "private": true, "dependencies": {"express": "5.0.0"}}`,
		"server/src/app.ts": `import express from "express";

export const app = express();
app.get("/health", (req, res) => res.send("ok"));
app.listen(3000);
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"item", "http GET /api/items/:x", "functions/src/app.ts", matchPattern},
		{"stats", "http GET /adminApi/stats", "functions/src/admin.ts", matchExact},
		{"bare", "", "", ""},
		{"health", "http GET /health", "server/src/app.ts", matchExact},
	})
}

// TestARequestMeetsAFirebaseFunctionUnderTheNameOfItsReexport checks, at the scan, a Firebase
// function that the entry file exports again under another name: Firebase deploys it under that
// name, so a call by the new name meets it and a call by the old name meets nothing. A plain import
// under another name renames nothing.
func TestARequestMeetsAFirebaseFunctionUnderTheNameOfItsReexport(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true, "dependencies": {"firebase": "11.0.0"}}`,
		"web/src/api.ts": `import { getFunctions, httpsCallable } from "firebase/functions";
const functions = getFunctions();
export const approve = (id: string) => httpsCallable(functions, "approve")({ id });
export const oldName = (id: string) => httpsCallable(functions, "approveItem")({ id });
export const reject = (id: string) => httpsCallable(functions, "rejectItem")({ id });
`,
		"functions/package.json": `{"name": "functions", "private": true, "dependencies": {"firebase-functions": "6.0.0"}}`,
		"functions/src/items.ts": `import { onCall } from "firebase-functions/v2/https";

export const approveItem = onCall(async (request) => ({ ok: true }));
export const rejectItem = onCall(async (request) => ({ ok: true }));
`,
		"functions/src/index.ts": `import { rejectItem as reject } from "./items";
export { approveItem as approve } from "./items";
export const names = [reject];
`,
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"approve", "http POST /approve", "functions/src/items.ts", matchExact},
		{"oldName", "", "", ""},
		{"reject", "http POST /rejectItem", "functions/src/items.ts", matchExact},
	})
}

// TestAServerlessRouteFollowsItsHandlerToTheFileThatDoesTheWork checks, at the scan, a handler of
// the Serverless Framework that a file only exports again, by name or with `export *`, and one that
// hands the event to a function of another file: the route goes to the file that does the work. A
// handler that does its own work keeps the route, and a request of another method meets nothing.
func TestAServerlessRouteFollowsItsHandlerToTheFileThatDoesTheWork(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function signUp() { return fetch("/sign-up", { method: "POST" }); }
export async function order() { return fetch("/orders", { method: "POST" }); }
export async function report() { return fetch("/reports"); }
export async function ping() { return fetch("/ping"); }
export async function wrongMethod() { return fetch("/sign-up"); }
`,
		"services/api/package.json": `{"name": "api", "private": true}`,
		"services/api/serverless.yml": `functions:
  signUp:
    handler: src/handlers.signUp
    events:
      - httpApi: POST /sign-up
  createOrder:
    handler: src/handlers.createOrder
    events:
      - httpApi: POST /orders
  report:
    handler: src/lambda.getReport
    events:
      - httpApi: GET /reports
  ping:
    handler: src/lambda.ping
    events:
      - httpApi: GET /ping
`,
		"services/api/src/handlers.ts": "export { signUp } from './users';\nexport * from './orders';\n",
		"services/api/src/users.ts":    "export async function signUp(event) {\n  return { statusCode: 201 };\n}\n",
		"services/api/src/orders.ts":   "export async function createOrder(event) {\n  return { statusCode: 201 };\n}\n",
		"services/api/src/lambda.ts": `import * as reports from './reports';
import { wrap } from './wrap';

export const getReport = (event) => wrap(event, reports.getReport);

export const ping = async () => ({ statusCode: 200 });
`,
		"services/api/src/wrap.ts":    "export function wrap(event, handler) {\n  return handler(event);\n}\n",
		"services/api/src/reports.ts": "export async function getReport(event) {\n  return { statusCode: 200 };\n}\n",
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"signUp", "http POST /sign-up", "services/api/src/users.ts", matchExact},
		{"order", "http POST /orders", "services/api/src/orders.ts", matchExact},
		{"report", "http GET /reports", "services/api/src/reports.ts", matchExact},
		{"ping", "http GET /ping", "services/api/src/lambda.ts", matchExact},
		{"wrongMethod", "", "", ""},
	})
}

// TestARequestMeetsServerlessFunctionsWithIncludedValues checks, at the scan, functions of the
// Serverless Framework that take values from other files with ${file(...)}: the whole list of
// events, an item of the list, the handler and the path of an event. Each route is placed at its
// handler. A request of another method meets nothing, and an inclusion that leaves the checkout
// gives nothing.
func TestARequestMeetsServerlessFunctionsWithIncludedValues(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function listOrders() { return fetch("/orders"); }
export async function addOrder() { return fetch("/orders", { method: "POST" }); }
export async function mixed() { return fetch("/mixed"); }
export async function dropMixed(id: string) { return fetch(` + "`/mixed/${id}`" + `, { method: "DELETE" }); }
export async function report(id: string) { return fetch(` + "`/reports/${id}`" + `); }
export async function putOrder() { return fetch("/orders", { method: "PUT" }); }
export async function outside() { return fetch("/outside"); }
`,
		"services/shop/package.json": `{"name": "shop", "private": true}`,
		"services/shop/serverless.yml": `service: shop
functions:
  orders:
    handler: src/orders.list
    events: ${file(./config/events.yml):orders}
  mixed:
    handler: src/mixed.run
    events:
      - httpApi: GET /mixed
      - ${file(./config/events.yml):single}
  named:
    handler: ${file(./config/handlers.yml):report}
    events:
      - http:
          method: get
          path: ${file(./config/paths.yml):report}
  escape:
    handler: src/orders.list
    events: ${file(../../../outside.yml):events}
`,
		"services/shop/config/events.yml": `orders:
  - httpApi: GET /orders
  - httpApi: POST /orders
single:
  httpApi: DELETE /mixed/{id}
`,
		"services/shop/config/handlers.yml": "report: src/reports.show\n",
		"services/shop/config/paths.yml":    "report: reports/{id}\n",
		"services/shop/src/orders.ts":       "export async function list() { return []; }\n",
		"services/shop/src/mixed.ts":        "export async function run() { return {}; }\n",
		"services/shop/src/reports.ts":      "export async function show() { return {}; }\n",
		"outside.yml":                       "events:\n  - httpApi: GET /outside\n",
	})
	scan := scanFixture(t, root, Options{})
	wantJoins(t, scan, []struct{ symbol, id, path, match string }{
		{"listOrders", "http GET /orders", "services/shop/src/orders.ts", matchExact},
		{"addOrder", "http POST /orders", "services/shop/src/orders.ts", matchExact},
		{"mixed", "http GET /mixed", "services/shop/src/mixed.ts", matchExact},
		{"dropMixed", "http DELETE /mixed/:x", "services/shop/src/mixed.ts", matchPattern},
		{"report", "http GET /reports/:x", "services/shop/src/reports.ts", matchPattern},
		{"putOrder", "", "", ""},
		{"outside", "", "", ""},
	})
}
