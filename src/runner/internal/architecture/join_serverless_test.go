package architecture

import (
	"slices"
	"testing"
)

// serverlessEntry is one entry of a file set that a test hands the resolver of inclusions.
type serverlessEntry struct {
	path    string
	link    bool
	private bool
	facts   *FileFacts
}

// serverlessFileSet makes a joiner that knows only a set of files and their facts, so that the
// resolver of inclusions runs without a scan, whose list of files would hide a missing guard.
func serverlessFileSet(entries []serverlessEntry) (*joiner, []endpointAt) {
	j := &joiner{index: map[string]int{}}
	var found []endpointAt
	for at, entry := range entries {
		kind, category := entryRegular, catCode
		if entry.link {
			kind = entrySymlink
		}
		if entry.private {
			category = catPrivate
		}
		j.paths = append(j.paths, entry.path)
		j.index[entry.path] = at
		j.files = append(j.files, &scanFile{rec: record{Path: entry.path, Kind: kind}, category: category, facts: entry.facts})
		if entry.facts != nil {
			for _, endpoint := range entry.facts.Endpoints {
				found = append(found, endpointAt{at, endpoint})
			}
		}
	}
	return j, found
}

// serverlessFunctionFile is the facts of a file of one function at the root, with an address,
// and with inclusions of other files at the root.
func serverlessFunctionFile(name, address string, includes ...string) *FileFacts {
	facts := &FileFacts{Endpoints: []Endpoint{{Kind: KindHTTP, Method: "GET", Address: address, Mount: ServerlessFunction + name}}}
	for _, target := range includes {
		facts.Mounts = append(facts.Mounts, Mount{Name: ServerlessInclude, Prefix: target, Import: MountLocal})
	}
	return facts
}

// serverlessAddresses lists the addresses of routes, in order.
func serverlessAddresses(routes []endpointAt) []string {
	var out []string
	for _, route := range routes {
		out = append(out, route.endpoint.Address)
	}
	slices.Sort(out)
	return out
}

// TestServerlessInclusionsStopAtACycle checks the guard against cycles alone: two files include
// each other, and the bound on depth is far above the cycle, so only the guard can stop it. Each
// route appears once.
func TestServerlessInclusionsStopAtACycle(t *testing.T) {
	t.Parallel()
	config := &FileFacts{Mounts: []Mount{
		{Name: ServerlessConfig, Import: MountLocal},
		{Name: ServerlessInclude + "functions", Prefix: "./a.yml", Import: MountLocal},
	}}
	j, found := serverlessFileSet([]serverlessEntry{
		{path: "serverless.yml", facts: config},
		{path: "a.yml", facts: serverlessFunctionFile("first", "/first", "./b.yml")},
		{path: "b.yml", facts: serverlessFunctionFile("second", "/second", "./a.yml")},
	})
	got := serverlessAddresses(j.serverlessRoutesWithin(found, 1000, nil))
	if want := []string{"/first", "/second"}; !slices.Equal(got, want) {
		t.Errorf("the routes are %d: %.6q, want %q", len(got), got, want)
	}
}

// TestServerlessInclusionsStayInsideTheCheckout checks the guard of the paths alone: the file set
// holds a file under each refused name, so only the guard can refuse a path that leaves the
// checkout, an absolute path, a symbolic link and a private file. A file inside the checkout is
// read.
func TestServerlessInclusionsStayInsideTheCheckout(t *testing.T) {
	t.Parallel()
	config := &FileFacts{Mounts: []Mount{{Name: ServerlessConfig, Import: MountLocal}}}
	for _, target := range []string{"../outside.yml", "/etc/x.yml", "./linked.yml", "./secret.yml", "./inside.yml"} {
		config.Mounts = append(config.Mounts, Mount{Name: ServerlessInclude + "functions", Prefix: target, Import: MountLocal})
	}
	j, found := serverlessFileSet([]serverlessEntry{
		{path: "serverless.yml", facts: config},
		{path: "../outside.yml", facts: serverlessFunctionFile("outside", "/outside")},
		{path: "etc/x.yml", facts: serverlessFunctionFile("absolute", "/absolute")},
		{path: "linked.yml", link: true, facts: serverlessFunctionFile("linked", "/linked")},
		{path: "secret.yml", private: true, facts: serverlessFunctionFile("secret", "/secret")},
		{path: "inside.yml", facts: serverlessFunctionFile("inside", "/inside")},
	})
	got := serverlessAddresses(j.serverlessRoutesWithin(found, maxServerlessDepth, nil))
	if want := []string{"/inside"}; !slices.Equal(got, want) {
		t.Errorf("the routes are %q, want %q", got, want)
	}
}

// TestServerlessInclusionsInsideAFunctionKeepTheGuards checks the inclusions that a function holds
// in its own values: they are read with the same guards against cycles and paths outside the
// checkout.
func TestServerlessInclusionsInsideAFunctionKeepTheGuards(t *testing.T) {
	t.Parallel()
	docs := map[string]string{
		"serverless.yml": `functions:
  orders:
    handler: src/orders.list
    events: ${file(./events.yml):orders}
  loop:
    handler: src/loop.run
    events: ${file(./loop.yml):events}
  escape:
    handler: src/escape.run
    events: ${file(../outside.yml):events}
`,
		"events.yml":     "orders:\n  - httpApi: GET /orders\n",
		"loop.yml":       "events: ${file(./loop.yml):events}\n",
		"../outside.yml": "events:\n  - httpApi: GET /outside\n",
	}
	config := &FileFacts{Mounts: []Mount{
		{Name: ServerlessConfig, Import: MountLocal},
		{Name: ServerlessDeferred + "functions.orders", Line: 2, Import: MountLocal},
		{Name: ServerlessDeferred + "functions.loop", Line: 5, Import: MountLocal},
		{Name: ServerlessDeferred + "functions.escape", Line: 8, Import: MountLocal},
	}}
	j, found := serverlessFileSet([]serverlessEntry{
		{path: "serverless.yml", facts: config},
		{path: "events.yml", facts: &FileFacts{}},
		{path: "loop.yml", facts: &FileFacts{}},
		{path: "../outside.yml", facts: &FileFacts{}},
	})
	read := func(file int) *yamlNode { return parseYAML([]byte(docs[j.paths[file]])) }
	routes := j.serverlessRoutesWithin(found, 1000, read)
	if got, want := serverlessAddresses(routes), []string{"/orders"}; !slices.Equal(got, want) {
		t.Errorf("the routes are %q, want %q", got, want)
	}
	if len(routes) == 1 && routes[0].endpoint.Line != 2 {
		t.Errorf("the route is at line %d", routes[0].endpoint.Line)
	}

	// The cycle stops at its first return, far below the bound on depth.
	r := &serverlessResolver{j: j, maxDepth: 1000, read: read}
	loop := yamlAt(read(0), "functions.loop")
	r.expand(loop, 0, 0, map[int]bool{0: true}, map[int]bool{})
	if r.nodes > 20 {
		t.Errorf("the cycle of inclusions copied %d values", r.nodes)
	}
}
