package architecture

import (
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
