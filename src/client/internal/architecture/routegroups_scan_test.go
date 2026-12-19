package architecture

import (
	"maps"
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
