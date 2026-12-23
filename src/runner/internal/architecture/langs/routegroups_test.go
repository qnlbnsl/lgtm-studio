package langs

import (
	"maps"
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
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
	t.Parallel()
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
	// The mapper of another file gets the group's prefix through the join step: for the file's own
	// folder, for any C# file, and for each using. ASP.NET Core's own MapControllers mounts nothing.
	var mounts []architecture.Mount
	for _, mount := range program.Mounts {
		if mount.Name == "MapControllers" {
			t.Errorf("MapControllers was mounted: %+v", mount)
		}
		if mount.Name == "MapOrders" {
			mounts = append(mounts, mount)
		}
	}
	if len(mounts) != 3 || mounts[0].Prefix != "/v1" || mounts[0].Import != architecture.MountLocal ||
		mounts[1].Import != architecture.MountAnywhere || mounts[2].Import != 0 {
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
// attributes, a route with a prefix chained in front of it, and routes after the groups. Every
// route carries the mount of its file, and routes/api.php gives its routes the default /api.
func TestLaravelGroupsComposeTheirPrefixes(t *testing.T) {
	t.Parallel()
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
	for _, endpoint := range web.Endpoints {
		if endpoint.Mount != "laravel:web.php" {
			t.Errorf("%s %s is mounted on %q", endpoint.Method, endpoint.Address, endpoint.Mount)
		}
	}
	if len(web.Mounts) != 0 {
		t.Errorf("routes/web.php states the mounts %+v", web.Mounts)
	}
	api := analyze(t, "routes/api.php", source)
	if got := addresses(api); !slices.Equal(got, want) {
		t.Errorf("the endpoints of routes/api.php are %q, want %q", got, want)
	}
	if len(api.Mounts) != 1 || api.Mounts[0] != (architecture.Mount{Name: "laravel:api.php", Prefix: "/api", Line: 5, Import: architecture.MountDefault}) {
		t.Errorf("routes/api.php states the mounts %+v", api.Mounts)
	}
}

// TestLaravelFilesOfRoutesAreMountedWhereTheyAreLoaded follows the places that load a file of
// routes: a group that requires it, a group that loads it with base_path, the service provider of
// older Laravel versions, and withRouting in bootstrap/app.php with an apiPrefix on a later line.
func TestLaravelFilesOfRoutesAreMountedWhereTheyAreLoaded(t *testing.T) {
	t.Parallel()
	web := analyze(t, "routes/web.php", `<?php
use Illuminate\Support\Facades\Route;

Route::prefix('admin')->middleware('auth')->group(function () {
    require __DIR__.'/admin.php';
});
Route::prefix('billing')->group(base_path('routes/billing.php'));
require __DIR__.'/auth.php';
`)
	wantMounts(t, web, map[string]string{"laravel:admin.php": "/admin", "laravel:billing.php": "/billing"})
	wantImport(t, web, "./admin.php", "")
	wantImport(t, web, "./routes/billing.php", "")
	wantImport(t, web, "./auth.php", "")

	provider := analyze(t, "app/Providers/RouteServiceProvider.php", `<?php
namespace App\Providers;

class RouteServiceProvider extends ServiceProvider
{
    public function boot(): void
    {
        $this->routes(function () {
            Route::middleware('api')->prefix('api')->group(base_path('routes/api.php'));
            Route::middleware('web')->group(base_path('routes/web.php'));
        });
    }
}
`)
	wantMounts(t, provider, map[string]string{"laravel:api.php": "/api"})

	app := analyze(t, "bootstrap/app.php", `<?php
return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        api: __DIR__.'/../routes/api.php',
        commands: __DIR__.'/../routes/console.php',
        health: '/up',
        apiPrefix: 'api/v2',
    )
    ->create();
`)
	wantMounts(t, app, map[string]string{"laravel:api.php": "/api/v2"})
	wantImport(t, app, "./../routes/api.php", "")
}

// wantMounts checks the mounts that a file states, by name.
func wantMounts(t *testing.T, facts *architecture.FileFacts, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for _, mount := range facts.Mounts {
		if mount.Import < 0 || mount.Import >= len(facts.Imports) {
			t.Errorf("the mount %+v names no import", mount)
		}
		got[mount.Name] = mount.Prefix
	}
	if !maps.Equal(got, want) {
		t.Errorf("the mounts are %v, want %v", got, want)
	}
}
