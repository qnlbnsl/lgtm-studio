package webaddress

import "testing"

func TestScoreGradesARequestAgainstARoute(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, request, routeMethod, route, want string
	}{
		{"POST", "/orders", "POST", "/orders", Exact},
		{"POST", "${API}/orders", "POST", "/orders", Exact},
		{"GET", "/orders/${id}", "GET", "/orders/{id}", Pattern},
		{"GET", "/static/app.js", "", "/static/", Pattern},
		{"GET", "/proxy/api/orders", "GET", "/api/orders", Name},
		{"DELETE", "/orders", "POST", "/orders", None},
		{"GET", "/customers", "GET", "/orders", None},
		{"GET", "/", "GET", "/orders", None},
	} {
		got, rank := Score(c.method, RequestSegments(c.request), NewRoute(c.routeMethod, c.route))
		if got != c.want || (got == None) != (rank < 0) {
			t.Errorf("%s %s against %s %s is %s (rank %d), want %s", c.method, c.request, c.routeMethod, c.route, got, rank, c.want)
		}
	}
}

// TestAFoldedRouteMeetsARequestInAnyCase checks the rule of ASP.NET Core: a route that folds case
// meets a request whose fixed parts differ in case only, and any other route does not.
func TestAFoldedRouteMeetsARequestInAnyCase(t *testing.T) {
	t.Parallel()
	request := RequestSegments("/api/orders/pending")
	route := NewRoute("GET", "/api/Orders/Pending")
	if found, _ := Score("GET", request, route); found != None {
		t.Errorf("A route that keeps case met a request of another case as %s.", found)
	}
	route.Fold = true
	if found, _ := Score("GET", request, route); found != Exact {
		t.Errorf("A folded route met a request of another case as %s, want %s.", found, Exact)
	}
	if found, _ := Score("GET", RequestSegments("/api/orders/shipped"), route); found != None {
		t.Errorf("A folded route met another address as %s.", found)
	}
}

func TestProcedurePathReadsTheAddressOfARemoteCall(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"/shop.v1.OrderService/PlaceOrder":                   "/shop.v1.OrderService/PlaceOrder",
		"{}/shop.v1.OrderService/PlaceOrder":                 "/shop.v1.OrderService/PlaceOrder",
		"https://shop.example/shop.v1.OrderService/Place?x=": "/shop.v1.OrderService/Place",
		"/api/orders":                 "",
		"/shop.v1.{}/PlaceOrder":      "",
		"/shop.v1.OrderService/:name": "",
		"/healthz":                    "",
		"":                            "",
	} {
		if got := ProcedurePath(address); got != want {
			t.Errorf("ProcedurePath(%q) = %q, want %q", address, got, want)
		}
	}
}
