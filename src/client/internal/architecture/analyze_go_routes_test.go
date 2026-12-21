package architecture

import (
	"slices"
	"testing"
)

// TestGoAnalyzerFindsVerbRoutesOfGinEchoAndChi checks the routes that the web frameworks gin, echo
// and chi declare with a method of their own per verb, in groups and in a chi sub-router.
func TestGoAnalyzerFindsVerbRoutesOfGinEchoAndChi(t *testing.T) {
	t.Parallel()
	source := `package server

import (
	"github.com/gin-gonic/gin"
	"github.com/go-chi/chi/v5"
	"github.com/labstack/echo/v4"

	"example.com/shop/internal/admin"
)

func GinRoutes() *gin.Engine {
	r := gin.Default()
	r.GET("/ping", ping)
	v1 := r.Group("/v1")
	v1.POST("/orders", createOrder)
	v1.GET("/orders/:id", getOrder)
	return r
}

func EchoRoutes() *echo.Echo {
	e := echo.New()
	e.GET("/users/:id", getUser)
	g := e.Group("/admin")
	g.DELETE("/users/:id", deleteUser)
	e.PUT("/users/:id", updateUser)
	return e
}

func ChiRoutes() chi.Router {
	r := chi.NewRouter()
	r.Get("/items", listItems)
	r.Route("/stock", func(r chi.Router) {
		r.Post("/", addStock)
		r.Get("/{id}", getStock)
	})
	r.Mount("/admin", admin.Routes())
	return r
}
`
	facts := (&goAnalyzer{}).Analyze("internal/server/routes.go", LangGo, []byte(source))
	for _, want := range []struct{ method, address, symbol, mount string }{
		{"GET", "/ping", "ping", "GinRoutes"},
		{"POST", "/v1/orders", "createOrder", "GinRoutes"},
		{"GET", "/v1/orders/:id", "getOrder", "GinRoutes"},
		{"GET", "/users/:id", "getUser", "EchoRoutes"},
		{"DELETE", "/admin/users/:id", "deleteUser", "EchoRoutes"},
		{"PUT", "/users/:id", "updateUser", "EchoRoutes"},
		{"GET", "/items", "listItems", "ChiRoutes"},
		{"POST", "/stock/", "addStock", "ChiRoutes"},
		{"GET", "/stock/{id}", "getStock", "ChiRoutes"},
	} {
		endpoint := endpointAtAddress(facts, KindHTTP, want.method, want.address)
		if endpoint == nil {
			t.Errorf("no endpoint %s %s in %+v", want.method, want.address, facts.Endpoints)
			continue
		}
		if endpoint.Symbol != want.symbol || endpoint.Mount != want.mount {
			t.Errorf("%s %s is answered by %q on %q, want %q on %q", want.method, want.address, endpoint.Symbol, endpoint.Mount, want.symbol, want.mount)
		}
	}
	if !slices.ContainsFunc(facts.Mounts, func(mount Mount) bool {
		return mount.Name == "Routes" && mount.Prefix == "/admin" && mount.Import >= 0 && facts.Imports[mount.Import].Spec == "example.com/shop/internal/admin"
	}) {
		t.Errorf("the chi mount of admin.Routes is missing: %+v", facts.Mounts)
	}
}
