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
