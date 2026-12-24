package architecture

import (
	"maps"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// joined returns the endpoint that a website's call reaches, with how it matched.
func joined(t *testing.T, scan *linkv1.ArchitectureScan, symbol string) (*linkv1.ArchitectureScanEndpoint, string) {
	t.Helper()
	call := callFrom(scan, symbol)
	if call == nil {
		t.Fatalf("no call from %s: %v", symbol, scan.GetRemoteCalls())
	}
	return endpointOf(scan, call.GetEndpointId()), call.GetMatch()
}

// TestARequestMeetsARouteBehindItsGroups checks the whole address of a grouped route at the scan: a
// website's request reaches the handler of an ASP.NET Core group, of a group inside an extension
// mapper that another file calls on a group, and of a Laravel group in routes/api.php.
func TestARequestMeetsARouteBehindItsGroups(t *testing.T) {
	t.Parallel()
	website := `export async function listOrders() { return fetch("/v1/orders"); }
export async function removeOrder(id: string) { return fetch(` + "`/v1/admin/orders/${id}`" + `, { method: "DELETE" }); }
export async function showOrder(id: string) { return fetch(` + "`/v1/orders/${id}`" + `); }
export async function addLine(id: string) { return fetch(` + "`/v1/orders/${id}/lines`" + `, { method: "POST" }); }
export async function stock() { return fetch("/api/v2/stock"); }
export async function dropStock(id: string) { return fetch(` + "`/api/v2/admin/stock/${id}`" + `, { method: "DELETE" }); }
`
	root := smallCheckout(t, map[string]string{
		"web/src/api.ts":   website,
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"Shop.Api/Program.cs": `using Shop.Api.Endpoints;
var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();
var api = app.MapGroup("/v1");
api.MapGet("/orders", () => Results.Ok());
var admin = api.MapGroup("/admin").RequireAuthorization();
admin.MapDelete("/orders/{id}", (int id) => id);
api.MapOrders();
app.Run();
`,
		"Shop.Api/Endpoints/OrderEndpoints.cs": `namespace Shop.Api.Endpoints;

public static class OrderEndpoints
{
    public static RouteGroupBuilder MapOrders(this RouteGroupBuilder group)
    {
        group.MapGet("/orders/{id}", (int id) => id);
        var lines = group.MapGroup("/orders/{id}/lines");
        lines.MapPost("/", (int id) => id);
        return group;
    }
}
`,
		"stock/routes/api.php": `<?php
use Illuminate\Support\Facades\Route;

Route::prefix('v2')->group(function () {
    Route::get('/stock', [StockController::class, 'index']);
    Route::middleware('auth')->prefix('admin')->group(function () {
        Route::delete('/stock/{id}', [StockController::class, 'destroy']);
    });
});
`,
	})
	scan := scanFixture(t, root, Options{})
	for _, test := range []struct {
		symbol, id, path, match string
	}{
		{"listOrders", "http GET /v1/orders", "Shop.Api/Program.cs", matchExact},
		{"removeOrder", "http DELETE /v1/admin/orders/:x", "Shop.Api/Program.cs", matchPattern},
		{"showOrder", "http GET /v1/orders/:x", "Shop.Api/Endpoints/OrderEndpoints.cs", matchPattern},
		{"addLine", "http POST /v1/orders/:x/lines", "Shop.Api/Endpoints/OrderEndpoints.cs", matchPattern},
		{"stock", "http GET /api/v2/stock", "stock/routes/api.php", matchExact},
		{"dropStock", "http DELETE /api/v2/admin/stock/:x", "stock/routes/api.php", matchPattern},
	} {
		endpoint, match := joined(t, scan, test.symbol)
		if endpoint == nil || endpoint.GetId() != test.id || endpoint.GetPath() != test.path || match != test.match {
			var ids []string
			for _, one := range scan.GetEndpoints() {
				ids = append(ids, one.GetId()+" @ "+one.GetPath())
			}
			t.Errorf("%s reaches %v by %q, want %s in %s by %s; the endpoints are %s", test.symbol, endpoint, match, test.id, test.path, test.match, strings.Join(ids, ", "))
		}
	}
}

// TestLaravelRoutesGetThePrefixOfThePlaceThatLoadsThem checks Laravel's files of routes at the
// scan: withRouting replaces the default /api of routes/api.php with its apiPrefix, and a file that
// a group requires gets the group's prefix.
func TestLaravelRoutesGetThePrefixOfThePlaceThatLoadsThem(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/src/api.ts": `export async function stock() { return fetch("/api/v2/stock"); }
export async function users() { return fetch("/admin/users"); }
`,
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"bootstrap/app.php": `<?php
return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        api: __DIR__.'/../routes/api.php',
        apiPrefix: 'api/v2',
    )
    ->create();
`,
		"routes/api.php": `<?php
Route::get('/stock', [StockController::class, 'index']);
`,
		"routes/web.php": `<?php
Route::prefix('admin')->group(function () {
    require __DIR__.'/admin.php';
});
`,
		"routes/admin.php": `<?php
Route::get('/users', [UserController::class, 'index']);
`,
	})
	scan := scanFixture(t, root, Options{})
	for symbol, want := range map[string]string{"stock": "http GET /api/v2/stock", "users": "http GET /admin/users"} {
		if endpoint, match := joined(t, scan, symbol); endpoint == nil || endpoint.GetId() != want || match != matchExact {
			t.Errorf("%s reaches %v by %q, want %s", symbol, endpoint, match, want)
		}
	}
	if endpointOf(scan, "http GET /api/stock") != nil {
		t.Error("the default /api stayed beside the apiPrefix")
	}
}

// TestAMapperOfTheSameNameInTwoApplicationsStaysWithItsOwn checks a repository with two ASP.NET Core
// applications. Each calls its own MapOrders under its own prefix through a global using, so each
// mapper gets the prefix of its own application. Both call one MapStock of a shared library under
// different prefixes, so its routes get no prefix rather than the prefix of either application.
func TestAMapperOfTheSameNameInTwoApplicationsStaysWithItsOwn(t *testing.T) {
	t.Parallel()
	app := func(name, prefix string) map[string]string {
		return map[string]string{
			name + "/" + name + ".csproj": `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
			name + "/GlobalUsings.cs":     "global using " + name + ".Endpoints;\nglobal using Shared.Stock;\n",
			name + "/Program.cs":          "var app = WebApplication.CreateBuilder(args).Build();\napp.MapGroup(\"" + prefix + "\").MapOrders();\napp.MapGroup(\"" + prefix + "\").MapStock();\napp.Run();\n",
			name + "/Endpoints/Orders.cs": "namespace " + name + ".Endpoints;\n\npublic static class Orders\n{\n    public static RouteGroupBuilder MapOrders(this RouteGroupBuilder group)\n    {\n        group.MapGet(\"/orders/{id}\", (int id) => id);\n        return group;\n    }\n}\n",
		}
	}
	files := map[string]string{
		"Shared/Shared.csproj": `<Project Sdk="Microsoft.NET.Sdk"></Project>`,
		"Shared/Stock.cs":      "namespace Shared.Stock;\n\npublic static class StockEndpoints\n{\n    public static RouteGroupBuilder MapStock(this RouteGroupBuilder group)\n    {\n        group.MapGet(\"/stock\", () => 1);\n        return group;\n    }\n}\n",
	}
	maps.Copy(files, app("Alpha", "/alpha"))
	maps.Copy(files, app("Beta", "/beta"))
	scan := scanFixture(t, smallCheckout(t, files), Options{})
	want := map[string]string{
		"Alpha/Endpoints/Orders.cs": "http GET /alpha/orders/:x",
		"Beta/Endpoints/Orders.cs":  "http GET /beta/orders/:x",
		"Shared/Stock.cs":           "http GET /stock",
	}
	got := map[string]string{}
	for _, endpoint := range scan.GetEndpoints() {
		if _, ok := want[endpoint.GetPath()]; ok {
			got[endpoint.GetPath()] = endpoint.GetId()
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("the endpoints are %v, want %v", got, want)
	}
}

// TestASPNETRoutesMatchWithoutRegardToCase checks that a website's request meets an ASP.NET Core
// route whose spelling differs only in case, as ASP.NET Core routes it, while a Laravel route of
// another case stays apart.
func TestASPNETRoutesMatchWithoutRegardToCase(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/src/api.ts": `export async function showOrder(id: string) { return fetch(` + "`/api/Orders/${id}`" + `); }
export async function items() { return fetch("/Stock/Items"); }
`,
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"Shop.Api/Controllers/OrdersController.cs": `namespace Shop.Api.Controllers;

[ApiController]
[Route("api/[controller]")]
public class OrdersController : ControllerBase
{
    [HttpGet("{id}")]
    public IActionResult Show(int id) => Ok();
}
`,
		"stock/routes/web.php": `<?php
Route::get('/stock/items', [ItemController::class, 'index']);
`,
	})
	scan := scanFixture(t, root, Options{})
	if endpoint, match := joined(t, scan, "showOrder"); endpoint == nil || endpoint.GetId() != "http GET /api/orders/:x" || match != matchPattern {
		t.Errorf("showOrder reaches %v by %q", endpoint, match)
	}
	if endpoint, match := joined(t, scan, "items"); endpoint != nil || match != matchNone {
		t.Errorf("a request of another case reaches the Laravel route %v by %q", endpoint, match)
	}
}

// TestALaravelResourceMeetsARequest checks that a website's requests meet the actions of an API
// resource in routes/api.php, under its default /api prefix.
func TestALaravelResourceMeetsARequest(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/src/api.ts": `export async function renamePhoto(id: string) { return fetch(` + "`/api/photos/${id}`" + `, { method: "PATCH" }); }
export async function addPhoto() { return fetch("/api/photos", { method: "POST" }); }
`,
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"routes/api.php": `<?php
use Illuminate\Support\Facades\Route;

Route::apiResource('photos', PhotoController::class);
`,
	})
	scan := scanFixture(t, root, Options{})
	for symbol, want := range map[string][2]string{
		"renamePhoto": {"http PATCH /api/photos/:x", matchPattern},
		"addPhoto":    {"http POST /api/photos", matchExact},
	} {
		if endpoint, match := joined(t, scan, symbol); endpoint == nil || endpoint.GetId() != want[0] || match != want[1] || endpoint.GetPath() != "routes/api.php" {
			t.Errorf("%s reaches %v by %q, want %s by %s", symbol, endpoint, match, want[0], want[1])
		}
	}
	if endpointOf(scan, "http GET /api/photos/create") != nil {
		t.Error("the API resource has the create form")
	}
}

// TestAControllerInheritsTheRoutesOfItsBase checks the actions of an abstract generic controller:
// they appear in the file of each class that derives from it, under each of that class's
// templates, and nowhere on their own. Two applications that each hold a base of the same name keep
// the routes of their own base.
func TestAControllerInheritsTheRoutesOfItsBase(t *testing.T) {
	t.Parallel()
	base := func(name, extra string) string {
		return "namespace " + name + ".Base;\n\npublic abstract class CrudController<T> : ControllerBase\n{\n    [HttpGet]\n    public IActionResult List() => Ok();\n\n    [HttpGet(\"{id}\")]\n    public IActionResult Get(int id) => Ok();\n" + extra + "}\n"
	}
	root := smallCheckout(t, map[string]string{
		"web/src/api.ts": `export async function showOrder(id: string) { return fetch(` + "`/api/orders/${id}`" + `); }
export async function stock() { return fetch("/api/v2/stock"); }
export async function archive(id: string) { return fetch(` + "`/beta/notes/${id}/archive`" + `, { method: "POST" }); }
`,
		"web/package.json":             `{"name": "shop-web", "private": true}`,
		"Alpha/Alpha.csproj":           `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Alpha/Base/CrudController.cs": base("Alpha", ""),
		"Alpha/Controllers/OrdersController.cs": `using Alpha.Base;
namespace Alpha.Controllers;

[Route("api/orders")]
public class OrdersController : CrudController<Order>
{
}
`,
		"Alpha/Controllers/StockController.cs": `using Alpha.Base;
namespace Alpha.Controllers;

[Route("api/stock")]
[Route("api/v2/stock")]
public class StockController : CrudController<Stock>
{
}
`,
		"Beta/Beta.csproj":            `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Beta/Base/CrudController.cs": base("Beta", "\n    [HttpPost(\"{id}/archive\")]\n    public IActionResult Archive(int id) => Ok();\n"),
		"Beta/Controllers/NotesController.cs": `namespace Beta.Controllers;

[Route("beta/notes")]
public class NotesController : Beta.Base.CrudController<Note>
{
}
`,
	})
	scan := scanFixture(t, root, Options{})
	for _, test := range []struct{ symbol, id, path string }{
		{"showOrder", "http GET /api/orders/:x", "Alpha/Controllers/OrdersController.cs"},
		{"stock", "http GET /api/v2/stock", "Alpha/Controllers/StockController.cs"},
		{"archive", "http POST /beta/notes/:x/archive", "Beta/Controllers/NotesController.cs"},
	} {
		if endpoint, _ := joined(t, scan, test.symbol); endpoint == nil || endpoint.GetId() != test.id || endpoint.GetPath() != test.path {
			t.Errorf("%s reaches %v, want %s in %s", test.symbol, endpoint, test.id, test.path)
		}
	}
	var ids []string
	for _, endpoint := range scan.GetEndpoints() {
		ids = append(ids, endpoint.GetId())
		if strings.HasSuffix(endpoint.GetPath(), "CrudController.cs") || endpoint.GetAddress() == "/" || endpoint.GetAddress() == "/:x" {
			t.Errorf("the base answers %s in %s", endpoint.GetId(), endpoint.GetPath())
		}
	}
	for _, id := range []string{"http GET /api/stock", "http GET /api/stock/:x", "http GET /api/v2/stock/:x", "http GET /api/orders", "http GET /beta/notes"} {
		if !slices.Contains(ids, id) {
			t.Errorf("%s is missing; the endpoints are %q", id, ids)
		}
	}
	for _, id := range []string{"http POST /api/orders/:x/archive", "http POST /api/stock/:x/archive"} {
		if slices.Contains(ids, id) {
			t.Errorf("Alpha's controllers took %s from the base of Beta", id)
		}
	}
}
