package webaddress

import "testing"

func TestScoreGradesARequestAgainstARoute(t *testing.T) {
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
