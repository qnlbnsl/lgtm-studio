package langs

import (
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// mountOn finds the mount of a router under a prefix.
func mountOn(facts *architecture.FileFacts, name, prefix string) *architecture.Mount {
	for at := range facts.Mounts {
		if facts.Mounts[at].Name == name && facts.Mounts[at].Prefix == prefix {
			return &facts.Mounts[at]
		}
	}
	return nil
}

// TestScriptMountsNameTheRouterTheyAreMadeOn checks the router that each mount of a script is made
// on, so that the join step can compose a chain of mounts: a router that the file exports by
// default, a router of the same file, and the application itself, which another file may mount or
// serve when the file exports it.
func TestScriptMountsNameTheRouterTheyAreMadeOn(t *testing.T) {
	t.Parallel()
	index := analyze(t, "src/routes/index.js", `const express = require('express');
const router = express.Router();
router.use('/users', require('./users'));
module.exports = router;
`)
	if mount := mountOn(index, "default", "/users"); mount == nil || mount.On != "default" || mount.Import != importIndex(index, "./users") {
		t.Errorf("the mount of the users router is %+v; the mounts are %+v", mount, index.Mounts)
	}

	hono := analyze(t, "src/index.ts", `import { Hono } from 'hono';
const app = new Hono();
const api = new Hono();
const frentes = new Hono();
frentes.get('/lista', (c) => c.json([]));
api.route('/frentes', frentes);
app.route('/api', api);
export default app;
`)
	if mount := mountOn(hono, "frentes", "/frentes"); mount == nil || mount.On != "api" || mount.Import != architecture.MountLocal {
		t.Errorf("the mount of frentes is %+v", mount)
	}
	if mount := mountOn(hono, "api", "/api"); mount == nil || mount.On != "default" {
		t.Errorf("the mount of api is %+v", mount)
	}
	if lista := wantEndpoint(t, hono, "http", "GET", "/lista"); lista.Mount != "frentes" {
		t.Errorf("the route of frentes is mounted on %q", lista.Mount)
	}
}

// TestScriptRoutesOfAFactoryAndOfAPluginAreMountedByTheirName checks routes that another file
// mounts through what a function returns or through the function itself: a factory that returns
// a router, a Fastify plugin that is the default export, and one that module.exports is.
func TestScriptRoutesOfAFactoryAndOfAPluginAreMountedByTheirName(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, source, mount string }{
		{"src/billing.js", `const express = require('express');
function createBillingRoutes() {
  const router = express.Router();
  router.get('/invoices', (req, res) => res.json([]));
  return router;
}
module.exports = { createBillingRoutes };
`, "createBillingRoutes"},
		{"src/billing.ts", `import { Router } from 'express';
export const createBillingRoutes = () => {
  const router = Router();
  router.get('/invoices', list);
  return router;
};
`, "createBillingRoutes"},
		{"src/orders.ts", `import type { FastifyInstance } from 'fastify';
export default async function orderRoutes(fastify: FastifyInstance) {
  fastify.get('/invoices', async () => []);
}
`, "default"},
		{"src/anonymous.ts", `import type { FastifyInstance } from 'fastify';
export default async function (fastify: FastifyInstance) {
  fastify.get('/invoices', async () => []);
}
`, "default"},
		{"src/common.js", `module.exports = async function orderRoutes(fastify, opts) {
  fastify.get('/invoices', async () => []);
};
`, "default"},
	} {
		facts := analyze(t, test.name, test.source)
		if endpoint := wantEndpoint(t, facts, "http", "GET", "/invoices"); endpoint.Mount != test.mount {
			t.Errorf("%s: the route is mounted on %q, want %q", test.name, endpoint.Mount, test.mount)
		}
	}

	// A router that a function creates and mounts itself keeps its own name.
	setup := analyze(t, "src/setup.js", `const express = require('express');
function setup(app) {
  const router = express.Router();
  router.get('/x', show);
  app.use('/r', router);
}
module.exports = { setup };
`)
	if endpoint := wantEndpoint(t, setup, "http", "GET", "/x"); endpoint.Mount != "router" {
		t.Errorf("the route of a router that is not returned is mounted on %q", endpoint.Mount)
	}
	if mount := mountOn(setup, "router", "/r"); mount == nil || mount.On != "setup" {
		t.Errorf("the mount of the router is %+v", mount)
	}

	// The application registers the plugin by its default export and a factory by its name.
	app := analyze(t, "src/app.ts", `import Fastify from 'fastify';
import orderRoutes from './orders';
import { createBillingRoutes } from './billing';
const app = Fastify();
app.register(orderRoutes, { prefix: '/api' });
app.register(createBillingRoutes(), { prefix: '/billing' });
`)
	wantMount(t, app, "default", "/api", importIndex(app, "./orders"))
	wantMount(t, app, "createBillingRoutes", "/billing", importIndex(app, "./billing"))
}

// TestNextRoutesExportTheirMethodsByOtherNames checks files of routes of the app router of Next.js
// whose methods are not definitions of their own: the handler of NextAuth exported under two
// names, methods exported from another module, methods of a destructuring, and a file without a
// method, which answers any method.
func TestNextRoutesExportTheirMethodsByOtherNames(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, source, address string
		want                  []string
	}{
		{"app/api/auth/[...nextauth]/route.ts", "import NextAuth from 'next-auth';\nconst handler = NextAuth({});\nexport { handler as GET, handler as POST };\n", "/api/auth/", []string{"GET", "POST"}},
		{"app/api/login/[...nextauth]/route.ts", "export { GET, POST } from '@/auth';\n", "/api/login/", []string{"GET", "POST"}},
		{"app/api/session/route.ts", "import { handlers } from '@/auth';\nexport const { GET, POST } = handlers;\n", "/api/session", []string{"GET", "POST"}},
		{"app/api/proxy/route.ts", "export default function handler() {}\n", "/api/proxy", []string{""}},
		{"app/(shop)/api/items/[id]/route.ts", "export async function GET() {}\nexport const DELETE = async () => {};\n", "/api/items/:x", []string{"DELETE", "GET"}},
		{"pages/api/files/[...path].ts", "export default function files(req, res) {}\n", "/api/files/", []string{""}},
	} {
		facts := analyze(t, test.name, test.source)
		var got []string
		for _, endpoint := range facts.Endpoints {
			if endpoint.Address != test.address {
				t.Errorf("%s: the endpoint %+v has another address than %s", test.name, endpoint, test.address)
			}
			got = append(got, endpoint.Method)
		}
		slices.Sort(got)
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: the methods are %q, want %q", test.name, got, test.want)
		}
	}
	if handler := wantEndpoint(t, analyze(t, "app/api/auth/[...nextauth]/route.ts", "import NextAuth from 'next-auth';\nconst handler = NextAuth({});\nexport { handler as GET, handler as POST };\n"), "http", "GET", "/api/auth/"); handler.Symbol != "handler" {
		t.Errorf("the handler of NextAuth is %q", handler.Symbol)
	}
}

// TestSvelteKitServerRoutesGiveTheirMethods checks the +server.ts files of SvelteKit: a method as
// a function and as a constant, a parameter of the folder, and a file with only a fallback.
func TestSvelteKitServerRoutesGiveTheirMethods(t *testing.T) {
	t.Parallel()
	items := analyze(t, "src/routes/api/items/[id]/+server.ts", "import { json } from '@sveltejs/kit';\nexport async function GET({ params }) { return json({}); }\nexport const POST = async () => new Response('');\n")
	if get := wantEndpoint(t, items, "http", "GET", "/api/items/:x"); get.Symbol != "GET" || get.Line != 2 {
		t.Errorf("the GET of the items is %+v", *get)
	}
	wantEndpoint(t, items, "http", "POST", "/api/items/:x")
	if len(items.Endpoints) != 2 {
		t.Errorf("the items have the endpoints %+v", items.Endpoints)
	}
	fallback := analyze(t, "src/routes/(app)/proxy/+server.ts", "export async function fallback({ request }) { return new Response(''); }\n")
	if any := wantEndpoint(t, fallback, "http", "", "/proxy"); any.Symbol != "fallback" {
		t.Errorf("the fallback is %+v", *any)
	}
}
