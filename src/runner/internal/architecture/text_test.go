package architecture

import "testing"

func TestSQLStoreUsesNamesTablesAndWrites(t *testing.T) {
	t.Parallel()
	uses := SQLStoreUses("INSERT INTO orders (id) VALUES ($1)\n ON CONFLICT DO NOTHING;\nSELECT o.id FROM orders o JOIN customers c ON c.id = o.customer_id", 10, "place")
	want := map[string]bool{"orders w": false, "orders": false, "customers": false}
	for _, use := range uses {
		key := use.Name
		if use.Write {
			key += " w"
		}
		if _, ok := want[key]; !ok {
			t.Errorf("unexpected use %+v", use)
		}
		want[key] = true
		if use.Symbol != "place" {
			t.Errorf("symbol of %+v", use)
		}
	}
	for key, found := range want {
		if !found {
			t.Errorf("missing %q in %+v", key, uses)
		}
	}
	if uses[1].Line != 12 {
		t.Errorf("the line of a later statement is %d, want 12", uses[1].Line)
	}
	if got := SQLStoreUses("Read the answer from the server and join the thread.", 1, ""); got != nil {
		t.Errorf("prose gave %+v", got)
	}
	created := SQLStoreUses("CREATE TABLE IF NOT EXISTS public.order_lines (id text)", 1, "")
	if len(created) != 1 || created[0].Name != "order_lines" || !created[0].Defines {
		t.Errorf("create table gave %+v", created)
	}
}

func TestExternalHostSkipsPlaceholders(t *testing.T) {
	t.Parallel()
	for literal, want := range map[string]string{
		"https://api.github.com/repos":   "api.github.com",
		"http://localhost:8080/x":        "",
		"https://example.com/":           "",
		"https://${host}/x":              "",
		"http://127.0.0.1:9/":            "",
		"wss://Stream.Example.io/socket": "stream.example.io",
		"/api/orders":                    "",
	} {
		if got := ExternalHost(literal); got != want {
			t.Errorf("ExternalHost(%q) = %q, want %q", literal, got, want)
		}
	}
}

func TestNormalAddressJoinsEveryWayToWriteAVariable(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"/api/orders/${id}/ship":             "/api/orders/:x/ship",
		"/api/orders/{id}/ship/":             "/api/orders/:x/ship",
		"/api/orders/:orderId/ship?x=1":      "/api/orders/:x/ship",
		"/api/orders/<int:order_id>/ship":    "/api/orders/:x/ship",
		"https://shop.example.io/api/orders": "/api/orders",
		"api/orders":                         "/api/orders",
		"/":                                  "/",
	} {
		if got := NormalAddress(address); got != want {
			t.Errorf("NormalAddress(%q) = %q, want %q", address, got, want)
		}
	}
}
