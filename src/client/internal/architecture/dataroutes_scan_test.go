package architecture

import (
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
