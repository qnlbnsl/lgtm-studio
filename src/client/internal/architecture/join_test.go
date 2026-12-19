package architecture

import (
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/webaddress"
)

func TestProcedurePathReadsTheAddressOfARemoteCall(t *testing.T) {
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
		if got := procedurePath(address); got != want {
			t.Errorf("procedurePath(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestWebMatchFindsTheEndpointOfACall(t *testing.T) {
	l := &linker{byAddress: map[string]*endpointGroup{}, byKey: map[string][]*endpointGroup{}}
	add := func(method, address string) *endpointGroup {
		group := &endpointGroup{kind: KindHTTP, method: method, segments: webaddress.Segments(address), callers: map[string]int{}, id: strings.TrimSpace(method + " " + address)}
		group.subtree = strings.HasSuffix(address, "/") && len(group.segments) > 0
		l.web = append(l.web, group)
		return group
	}
	add("GET", "/api/orders")
	add("POST", "/api/orders")
	add("GET", "/api/orders/{id}")
	add("GET", "/api/orders/recent")
	add("", "/healthz")
	add("", "/static/")
	for _, c := range []struct{ method, address, want, quality string }{
		{"GET", "/api/orders", "GET /api/orders", matchExact},
		{"POST", "/api/orders", "POST /api/orders", matchExact},
		{"GET", "https://shop.example/api/orders?page=2", "GET /api/orders", matchExact},
		{"GET", "${base}/api/orders", "GET /api/orders", matchExact},
		{"GET", "/api/orders/${id}", "GET /api/orders/{id}", matchPattern},
		{"GET", "/api/orders/recent", "GET /api/orders/recent", matchExact},
		{"GET", "/proxy/api/orders", "GET /api/orders", matchName},
		{"POST", "/healthz", "/healthz", matchExact},
		{"GET", "/static/app/main.js", "/static/", matchPattern},
		{"DELETE", "/api/orders", "", matchNone},
		{"GET", "/api/customers", "", matchNone},
		{"GET", "/:id", "", matchNone},
		{"GET", "/", "", matchNone},
	} {
		group, quality := l.webMatch(c.method, c.address)
		got := ""
		if group != nil {
			got = group.id
		}
		if got != c.want || quality != c.quality {
			t.Errorf("%s %s reaches %q (%s), want %q (%s)", c.method, c.address, got, quality, c.want, c.quality)
		}
	}
}

func TestKeysJoinHandlersWithDeclarations(t *testing.T) {
	l := &linker{byAddress: map[string]*endpointGroup{}, byKey: map[string][]*endpointGroup{}}
	declare := func(kind, id string, keys ...string) *endpointGroup {
		group := &endpointGroup{kind: kind, id: id, callers: map[string]int{}}
		l.index(group, Endpoint{Keys: keys})
		return group
	}
	link := declare(KindMessage, "link", MessageKey("PermissionAsked_command"), PackageKey("shop.link.v1"))
	web := declare(KindMessage, "web", MessageKey("PermissionAsked_command"), PackageKey("shop.v1"))
	place := declare(KindRPC, "place", RPCInputKey("PlaceOrderRequest"), RPCMethodKey("PlaceOrder"), RPCServiceKey("OrderService", "PlaceOrder"), RPCStemKey("OrderService", "PlaceOrder"))
	declare(KindRPC, "list-orders", RPCInputKey("ListRequest"), RPCMethodKey("List"), RPCServiceKey("OrderService", "List"), RPCStemKey("OrderService", "List"))
	declare(KindRPC, "list-customers", RPCInputKey("ListRequest"), RPCMethodKey("List"), RPCServiceKey("CustomerService", "List"), RPCStemKey("CustomerService", "List"))

	// Two packages declare a message of one name. The package of the Go type decides.
	if group, quality := l.byKeys(KindMessage, []string{MessageKey("PermissionAsked_Command"), PackageKey("go.shop.link.v1"), PackageKey("shop.link.v1"), PackageKey("link.v1")}, true); group != link || quality != matchExact {
		t.Errorf("the type of the link package reaches %v (%s)", group, quality)
	}
	if group, _ := l.byKeys(KindMessage, []string{MessageKey("PermissionAsked_Command"), PackageKey("gen.go.shop.v1"), PackageKey("go.shop.v1"), PackageKey("shop.v1")}, true); group != web {
		t.Errorf("the type of the web package reaches %v", group)
	}
	// Without a package the choice is open, and the scan does not guess.
	if group, quality := l.byKeys(KindMessage, []string{MessageKey("PermissionAsked_Command")}, true); group != nil || quality != matchNone {
		t.Errorf("an ambiguous message reaches %v (%s)", group, quality)
	}
	// A package alone joins nothing.
	if group, _ := l.byKeys(KindMessage, []string{PackageKey("shop.v1")}, true); group != nil {
		t.Errorf("a package key alone reaches %v", group)
	}
	// A request type is an exact match, and a kind keeps its own keys.
	if group, quality := l.byKeys(KindRPC, []string{RPCInputKey("PlaceOrderRequest")}, true); group != place || quality != matchExact {
		t.Errorf("the request type reaches %v (%s)", group, quality)
	}
	if group, _ := l.byKeys(KindMessage, []string{RPCInputKey("PlaceOrderRequest")}, true); group != nil {
		t.Errorf("a key of a remote call reaches the message %v", group)
	}
	// Two calls share a request type. The service decides.
	if group, quality := l.byKeys(KindRPC, []string{RPCInputKey("ListRequest"), RPCServiceKey("CustomerService", "List")}, true); group == nil || group.id != "list-customers" || quality != matchExact {
		t.Errorf("the shared request type reaches %v (%s)", group, quality)
	}
	// A caller that names only the method and its client matches by name.
	if group, quality := l.byKeys(KindRPC, []string{RPCMethodKey("placeOrder"), RPCStemKey("orders", "placeOrder")}, true); group != place || quality != matchName {
		t.Errorf("the call by name reaches %v (%s)", group, quality)
	}
	if group, quality := l.byKeys(KindRPC, []string{RPCMethodKey("list"), RPCStemKey("customers", "list")}, true); group == nil || group.id != "list-customers" || quality != matchName {
		t.Errorf("the call of customers.list reaches %v (%s)", group, quality)
	}
	if group, _ := l.byKeys(KindRPC, []string{RPCMethodKey("list")}, true); group != nil {
		t.Errorf("a method name of two services reaches %v", group)
	}
	// A weak handler never joins by a name.
	if group, _ := l.byKeys(KindRPC, []string{RPCMethodKey("placeOrder")}, false); group != nil {
		t.Errorf("a name joined although names were not allowed: %v", group)
	}
}
