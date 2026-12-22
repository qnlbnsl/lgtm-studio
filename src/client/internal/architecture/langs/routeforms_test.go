package langs

import (
	"slices"
	"strings"
	"testing"
)

// TestLaravelResourceRoutesExpandIntoTheirActions follows Laravel's resource routes: a full
// resource, an API resource, a resource with only some actions, a nested resource, a shallow nested
// resource, several resources in one call, and singletons, inside and outside a group.
func TestLaravelResourceRoutesExpandIntoTheirActions(t *testing.T) {
	t.Parallel()
	web := analyze(t, "routes/web.php", `<?php
use Illuminate\Support\Facades\Route;

Route::resource('photos', PhotoController::class);
Route::prefix('admin')->group(function () {
    Route::apiResource('users', UserController::class)->only(['index', 'show']);
    Route::resource('photos.comments', CommentController::class)->except(['create', 'edit']);
});
Route::resource('posts.notes', NoteController::class)->shallow()->only(['index', 'show']);
Route::apiResources([
    'tags' => TagController::class,
    'teams' => TeamController::class,
]);
Route::singleton('profile', ProfileController::class);
Route::apiSingleton('photos.thumbnail', ThumbnailController::class)->creatable();
`)
	want := []string{
		"DELETE /admin/photos/:x/comments/:x",
		"DELETE /photos/:x",
		"DELETE /photos/:x/thumbnail",
		"DELETE /tags/:x",
		"DELETE /teams/:x",
		"GET /admin/photos/:x/comments",
		"GET /admin/photos/:x/comments/:x",
		"GET /admin/users",
		"GET /admin/users/:x",
		"GET /notes/:x",
		"GET /photos",
		"GET /photos/:x",
		"GET /photos/:x/edit",
		"GET /photos/:x/thumbnail",
		"GET /photos/create",
		"GET /posts/:x/notes",
		"GET /profile",
		"GET /profile/edit",
		"GET /tags",
		"GET /tags/:x",
		"GET /teams",
		"GET /teams/:x",
		"PATCH /admin/photos/:x/comments/:x",
		"PATCH /photos/:x",
		"PATCH /photos/:x/thumbnail",
		"PATCH /profile",
		"PATCH /tags/:x",
		"PATCH /teams/:x",
		"POST /admin/photos/:x/comments",
		"POST /photos",
		"POST /photos/:x/thumbnail",
		"POST /tags",
		"POST /teams",
		"PUT /admin/photos/:x/comments/:x",
		"PUT /photos/:x",
		"PUT /photos/:x/thumbnail",
		"PUT /profile",
		"PUT /tags/:x",
		"PUT /teams/:x",
	}
	if got := addresses(web); !slices.Equal(got, want) {
		t.Errorf("the endpoints are\n%q\nwant\n%q", got, want)
	}
	if store := wantEndpoint(t, web, "http", "POST", "/photos"); store.Symbol != "store" || store.Mount != "laravel:web.php" || store.Line != 4 {
		t.Errorf("the store action is %+v", *store)
	}
	if edit := wantEndpoint(t, web, "http", "GET", "/profile/edit"); edit.Symbol != "edit" {
		t.Errorf("the edit action of the singleton is %+v", *edit)
	}
}

// TestLaravelMatchViewAndSplitRoutes follows Route::match with several verbs, Route::view and
// Route::inertia, which answer GET, and a route whose call runs over several lines.
func TestLaravelMatchViewAndSplitRoutes(t *testing.T) {
	t.Parallel()
	web := analyze(t, "routes/web.php", `<?php
use Illuminate\Support\Facades\Route;

Route::match(['get', 'post'], '/contact', [ContactController::class, 'handle']);
Route::view('/about', 'pages.about');
Route::inertia('/dashboard', 'Dashboard');
Route::get(
    '/reports/{id}',
    [ReportController::class, 'show']
)->name('reports.show');
Route::prefix('v1')
    ->get('/stock', [StockController::class, 'index']);
Route::any('/hook', fn () => 'ok');
`)
	want := []string{" /hook", "GET /about", "GET /contact", "GET /dashboard", "GET /reports/:x", "GET /v1/stock", "POST /contact"}
	if got := addresses(web); !slices.Equal(got, want) {
		t.Errorf("the endpoints are %q, want %q", got, want)
	}
	if show := wantEndpoint(t, web, "http", "GET", "/reports/:x"); show.Symbol != "show" || show.Line != 7 {
		t.Errorf("the split route is %+v", *show)
	}
	if handle := wantEndpoint(t, web, "http", "POST", "/contact"); handle.Symbol != "handle" {
		t.Errorf("the handler of the match is %q", handle.Symbol)
	}

	// A closure too long to find its end still gives its route.
	long := analyze(t, "routes/web.php", "<?php\nRoute::get('/long', function () {\n"+strings.Repeat("    $total = $total + 1; // 'a string'\n", 400)+"});\n")
	if got := addresses(long); !slices.Equal(got, []string{"GET /long"}) {
		t.Errorf("the route with a long closure gives %q", got)
	}
}

// TestASPNETAttributeRoutes follows the attribute routes of ASP.NET Core controllers: a route above a
// bare verb, several attributes in one bracket, the [action] and [area] tokens, absolute templates,
// HEAD and OPTIONS, several routes on the class, and a controller without any route, whose public
// actions conventional routing may reach.
func TestASPNETAttributeRoutes(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "Shop.Api/Controllers/OrdersController.cs", `namespace Shop.Api.Controllers;

[ApiController]
[Route("api/orders")]
[Route("api/v2/orders")]
public class OrdersController : ControllerBase
{
    [Route("recent")]
    [HttpGet]
    public IActionResult Recent() => Ok();

    [Authorize, HttpPost("{id}/lock")]
    public IActionResult Lock(int id) => Ok();

    [HttpGet("/health")]
    public IActionResult Health() => Ok();

    [HttpGet("~/status")]
    public IActionResult Status() => Ok();

    [HttpHead("{id}")]
    [HttpOptions("{id}")]
    public IActionResult Probe(int id) => Ok();

    [HttpDelete("{id}")] public IActionResult Remove(int id) => Ok();

    [AcceptVerbs("GET", "POST", Route = "search")]
    public IActionResult Search() => Ok();

    [NonAction]
    [HttpGet("hidden")]
    public IActionResult Hidden() => Ok();
}

[Area("Admin")]
[Route("[area]/[controller]/[action]")]
public class ReportsController : Controller
{
    [HttpGet]
    public async Task<IActionResult> MonthlyAsync() => Ok();

    [HttpPost("{id}")]
    public IActionResult Close(int id) => Ok();
}

public class PagesController : Controller
{
    [HttpPost]
    public IActionResult Index() => View();

    public IActionResult About() => View();
}
`)
	want := []string{
		" /pages/about",
		"DELETE /api/orders/:x",
		"DELETE /api/v2/orders/:x",
		"GET /admin/reports/monthly",
		"GET /api/orders/recent",
		"GET /api/orders/search",
		"GET /api/v2/orders/recent",
		"GET /api/v2/orders/search",
		"GET /health",
		"GET /status",
		"HEAD /api/orders/:x",
		"HEAD /api/v2/orders/:x",
		"OPTIONS /api/orders/:x",
		"OPTIONS /api/v2/orders/:x",
		"POST /admin/reports/close/:x",
		"POST /api/orders/:x/lock",
		"POST /api/orders/search",
		"POST /api/v2/orders/:x/lock",
		"POST /api/v2/orders/search",
		"POST /pages/index",
	}
	if got := addresses(facts); !slices.Equal(got, want) {
		t.Errorf("the endpoints are\n%q\nwant\n%q", got, want)
	}
	if lock := wantEndpoint(t, facts, "http", "POST", "/api/orders/:x/lock"); lock.Symbol != "Lock" {
		t.Errorf("the handler of the lock is %q", lock.Symbol)
	}
	if remove := wantEndpoint(t, facts, "http", "DELETE", "/api/orders/:x"); remove.Symbol != "Remove" {
		t.Errorf("the handler on the line of its attribute is %q", remove.Symbol)
	}
	wantSymbol(t, facts, "Remove", "method", true)
}

// TestASPNETHubsAndMethodLists follows MapHub, which answers any method, and MapMethods, which
// answers the verbs that it lists.
func TestASPNETHubsAndMethodLists(t *testing.T) {
	t.Parallel()
	program := analyze(t, "Shop.Api/Program.cs", `var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();
app.MapHub<ChatHub>("/hubs/chat");
app.MapMethods("/orders/{id}", new[] { "PUT", "PATCH" }, (int id) => id);
app.MapMethods("/any", methods, () => 1);
app.Run();
`)
	want := []string{" /any", " /hubs/chat", "PATCH /orders/:x", "PUT /orders/:x"}
	if got := addresses(program); !slices.Equal(got, want) {
		t.Errorf("the endpoints are %q, want %q", got, want)
	}
}
