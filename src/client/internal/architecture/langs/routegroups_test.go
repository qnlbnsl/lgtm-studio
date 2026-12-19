package langs

import (
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// addresses lists the HTTP endpoints of a file as "METHOD address".
func addresses(facts *architecture.FileFacts) []string {
	var out []string
	for _, endpoint := range facts.Endpoints {
		if endpoint.Kind == architecture.KindHTTP {
			out = append(out, endpoint.Method+" "+endpoint.Address)
		}
	}
	slices.Sort(out)
	return out
}

// TestMinimalAPIGroupsComposeTheirPrefixes follows ASP.NET Core minimal APIs: a group variable, a
// group of a group, a chained group with an access rule between the calls, and a plain route.
func TestMinimalAPIGroupsComposeTheirPrefixes(t *testing.T) {
	program := analyze(t, "Shop.Api/Program.cs", `using Shop.Api.Endpoints;
var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();
var api = app.MapGroup("/v1");
api.MapGet("/orders", () => Results.Ok());
var admin = api.MapGroup("admin").RequireAuthorization();
admin.MapDelete("/orders/{id}", (int id) => id);
app.MapGroup("/v2").RequireAuthorization("Admin").MapPost("/orders", () => 1);
app.MapGet("/health", () => "ok");
api.MapOrders();
app.MapControllers();
app.Run();
`)
	want := []string{"DELETE /v1/admin/orders/:x", "GET /health", "GET /v1/orders", "POST /v2/orders"}
	if got := addresses(program); !slices.Equal(got, want) {
		t.Errorf("the endpoints are %q, want %q", got, want)
	}
	// The mapper of another file gets the group's prefix through the join step, once for the
	// file's own folder and once for each using. ASP.NET Core's own MapControllers mounts nothing.
	var mounts []architecture.Mount
	for _, mount := range program.Mounts {
		if mount.Name == "MapControllers" {
			t.Errorf("MapControllers was mounted: %+v", mount)
		}
		if mount.Name == "MapOrders" {
			mounts = append(mounts, mount)
		}
	}
	if len(mounts) != 2 || mounts[0].Prefix != "/v1" || mounts[0].Import != -1 || mounts[1].Import != 0 {
		t.Errorf("the mounts of MapOrders are %+v", mounts)
	}

	// The mapper marks its routes, and those of a group inside it, with its name.
	mapper := analyze(t, "Shop.Api/Endpoints/OrderEndpoints.cs", `namespace Shop.Api.Endpoints;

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
`)
	for _, address := range []string{"/orders/:x", "/orders/:x/lines"} {
		if endpoint := wantEndpoint(t, mapper, "http", map[string]string{"/orders/:x": "GET", "/orders/:x/lines": "POST"}[address], address); endpoint.Mount != "MapOrders" {
			t.Errorf("%s is mounted on %q", address, endpoint.Mount)
		}
	}
}

// TestLaravelGroupsComposeTheirPrefixes follows Laravel's route groups: prefix()->group() with a
// closure, a nested group with a chain in front of its prefix, the older Route::group with
// attributes, a route with a prefix chained in front of it, and routes after the groups. The
// routes of routes/api.php are served under /api.
func TestLaravelGroupsComposeTheirPrefixes(t *testing.T) {
	source := `<?php
use Illuminate\Support\Facades\Route;

Route::prefix('v1')->group(function () {
    Route::get('/orders', [OrderController::class, 'index']);
    Route::middleware('auth')->prefix('admin')->group(function () {
        Route::delete('/orders/{id}', [OrderController::class, 'destroy']);
    });
    Route::get('/stock', [StockController::class, 'index']);
});
Route::group(['prefix' => 'v2', 'middleware' => 'auth'], function () {
    Route::post('orders', 'OrderController@store');
});
Route::prefix('v3')->get('/orders', [OrderController::class, 'index']);
Route::get('/health', fn () => 'ok');
`
	web := analyze(t, "routes/web.php", source)
	want := []string{"DELETE /v1/admin/orders/:x", "GET /health", "GET /v1/orders", "GET /v1/stock", "GET /v3/orders", "POST /v2/orders"}
	if got := addresses(web); !slices.Equal(got, want) {
		t.Errorf("the endpoints of routes/web.php are %q, want %q", got, want)
	}
	if destroy := wantEndpoint(t, web, "http", "DELETE", "/v1/admin/orders/:x"); destroy.Symbol != "destroy" {
		t.Errorf("the handler of the deletion is %q", destroy.Symbol)
	}
	api := analyze(t, "routes/api.php", source)
	want = []string{"DELETE /api/v1/admin/orders/:x", "GET /api/health", "GET /api/v1/orders", "GET /api/v1/stock", "GET /api/v3/orders", "POST /api/v2/orders"}
	if got := addresses(api); !slices.Equal(got, want) {
		t.Errorf("the endpoints of routes/api.php are %q, want %q", got, want)
	}
}
