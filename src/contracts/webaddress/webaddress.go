// Package webaddress holds the one rule by which a web request meets the endpoint that answers it.
//
// The runner joins the requests of one checkout with its endpoints when it scans the checkout. The
// server composes the saved graphs of several repositories for a person, and links a request of one
// repository with an endpoint of another by the same rule. Both import this package, so the two
// joins cannot drift apart.
package webaddress

import (
	"regexp"
	"strings"
)

// The qualities of a match between a request and an endpoint.
const (
	// Exact means that the method and every part of the address agree.
	Exact = "exact"
	// Pattern means that the addresses agree when a variable part matches anything.
	Pattern = "pattern"
	// Name means that the addresses agree after a prefix that only one side knows, such as the path
	// of a proxy. It is the weakest match.
	Name = "name"
	// None means that the addresses do not meet.
	None = "none"
)

// Variable is the form of every variable part of a normal address.
const Variable = ":x"

var pathHole = regexp.MustCompile(`\$\{[^}]*\}|\{[^}/]*\}|:[A-Za-z_][A-Za-z0-9_]*|<[^>/]*>|\[[^\]/]*\]|%[sdv]|\*+`)

// Normal writes the path of a web request in one form, so that a caller and a handler of the same
// address meet: the scheme, the host, the query and a trailing slash are removed, and every
// variable part, however the language writes it, becomes ":x".
func Normal(address string) string {
	address = strings.TrimSpace(address)
	if i := strings.Index(address, "://"); i >= 0 {
		rest := address[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			address = rest[j:]
		} else {
			address = "/"
		}
	}
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		address = address[:i]
	}
	address = pathHole.ReplaceAllString(address, Variable)
	if !strings.HasPrefix(address, "/") {
		address = "/" + address
	}
	for strings.Contains(address, "//") {
		address = strings.ReplaceAll(address, "//", "/")
	}
	if len(address) > 1 {
		address = strings.TrimSuffix(address, "/")
	}
	return address
}

// Segments returns the parts of the normal form of an address. The root has no parts.
func Segments(address string) []string {
	normal := Normal(address)
	if normal == "/" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(normal, "/"), "/")
}

// RequestSegments returns the parts of the address of a request. A request may begin with the
// variable that holds the server's address, which is dropped.
func RequestSegments(address string) []string {
	segments := Segments(address)
	for len(segments) > 1 && segments[0] == Variable {
		segments = segments[1:]
	}
	return segments
}

// Route is one web address that the code answers.
type Route struct {
	// Method is the method in upper case, or empty when the route answers every method.
	Method string
	// Segments are the parts of the normal address.
	Segments []string
	// Subtree is true for an address that ends with a slash and so answers everything below it.
	Subtree bool
	// Fold is true for a route whose framework matches addresses without regard to case, as ASP.NET
	// Core does. The fixed parts of a request then meet it in any case.
	Fold bool
}

// NewRoute makes the route of an endpoint from its method and its address as the scan wrote them.
func NewRoute(method, address string) Route {
	segments := Segments(address)
	return Route{Method: strings.ToUpper(method), Segments: segments, Subtree: strings.HasSuffix(address, "/") && len(segments) > 0}
}

// MethodsAgree reports whether two methods may meet. An empty method and ANY meet every method.
func MethodsAgree(a, b string) bool {
	return a == "" || b == "" || strings.EqualFold(a, b) || strings.EqualFold(a, "ANY") || strings.EqualFold(b, "ANY")
}

// SegmentsMatch reports whether two web addresses of equal length agree, with a variable part
// matching anything, and how many fixed parts they share. The match is exact only when no part of
// either address is a variable.
func SegmentsMatch(a, b []string) (bool, int, bool) {
	return segmentsMatch(a, b, false)
}

// segmentsMatch is SegmentsMatch, where fold lets the fixed parts agree without regard to case.
func segmentsMatch(a, b []string, fold bool) (bool, int, bool) {
	fixed, exact := 0, true
	for i := range a {
		switch {
		case (a[i] == b[i] || fold && strings.EqualFold(a[i], b[i])) && a[i] != Variable:
			fixed++
		case a[i] == Variable || b[i] == Variable:
			exact = false
		default:
			return false, 0, false
		}
	}
	return true, fixed, exact
}

// Score says whether a request, given by its method and the parts that RequestSegments returned,
// reaches a route, and how well. A caller keeps the route of the highest rank among those whose
// quality is not None.
func Score(method string, segments []string, route Route) (quality string, rank int) {
	if len(segments) == 0 || len(route.Segments) == 0 || !MethodsAgree(route.Method, method) {
		return None, -1
	}
	ranked := func(found string, fixed int) (string, int) {
		rank := map[string]int{Exact: 3000, Pattern: 2000, Name: 1000}[found] + fixed*2
		if route.Method != "" && strings.EqualFold(route.Method, method) {
			rank++
		}
		return found, rank
	}
	other := route.Segments
	if route.Subtree && len(segments) > len(other) {
		if ok, fixed, _ := segmentsMatch(segments[:len(other)], other, route.Fold); ok && fixed == len(other) {
			return ranked(Pattern, fixed)
		}
		return None, -1
	}
	if len(other) == len(segments) {
		if ok, fixed, exact := segmentsMatch(segments, other, route.Fold); ok && fixed > 0 {
			if exact {
				return ranked(Exact, fixed)
			}
			return ranked(Pattern, fixed)
		}
		return None, -1
	}
	// One side may carry a prefix that the other does not know, such as the path of a proxy or of a
	// router that is mounted elsewhere.
	long, short := segments, other
	if len(other) > len(segments) {
		long, short = other, segments
	}
	if extra := len(long) - len(short); extra <= 3 && len(short) >= 2 {
		if ok, fixed, _ := segmentsMatch(long[extra:], short, route.Fold); ok && fixed >= 2 {
			return ranked(Name, fixed)
		}
	}
	return None, -1
}

// ProcedurePath returns the last two parts of an address as the full name of a remote procedure,
// such as "/shop.v1.OrderService/PlaceOrder", or nothing when the address has another shape. The
// service part must carry its package, so that two procedures of the same short name in two
// packages never meet. The runner reads a web request to such a path as that remote call, sent by
// hand. The server joins a remote call of one repository with the handler of another only when
// both name the same full procedure.
func ProcedurePath(address string) string {
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		address = address[:i]
	}
	parts := strings.Split(strings.Trim(address, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	service, method := parts[len(parts)-2], parts[len(parts)-1]
	if !strings.Contains(service, ".") || method == "" || strings.ContainsAny(service+method, "{}:$%") {
		return ""
	}
	return "/" + service + "/" + method
}
