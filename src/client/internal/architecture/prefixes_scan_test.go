package architecture

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// endpointIDs lists the identifiers of the endpoints of a scan with the file of each.
func endpointIDs(scan *linkv1.ArchitectureScan) string {
	var ids []string
	for _, one := range scan.GetEndpoints() {
		ids = append(ids, one.GetId()+" @ "+one.GetPath())
	}
	return strings.Join(ids, ", ")
}

// wantReached checks that the call of each symbol reaches the endpoint of an identifier in a file.
func wantReached(t *testing.T, scan *linkv1.ArchitectureScan, want map[string][2]string) {
	t.Helper()
	symbols := make([]string, 0, len(want))
	for symbol := range want {
		symbols = append(symbols, symbol)
	}
	slices.Sort(symbols)
	for _, symbol := range symbols {
		endpoint, match := joined(t, scan, symbol)
		if endpoint == nil || endpoint.GetId() != want[symbol][0] || endpoint.GetPath() != want[symbol][1] {
			t.Errorf("%s reaches %v by %q, want %s in %s; the endpoints are %s", symbol, endpoint, match, want[symbol][0], want[symbol][1], endpointIDs(scan))
		}
	}
}

// TestARequestMeetsAnExpressRouteBehindTwoMounts checks Express routers mounted in a chain across
// three files: the application mounts the index router under /api, and the index router mounts
// the users router under /users.
func TestARequestMeetsAnExpressRouteBehindTwoMounts(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function showUser(id: string) { return fetch(` + "`/api/users/${id}`" + `); }
export async function listInvoices() { return fetch("/billing/invoices"); }
`,
		"server/package.json": `{"name": "shop-server", "private": true, "dependencies": {"express": "^4.0.0"}}`,
		"server/src/app.js": `const express = require('express');
const { createBillingRoutes } = require('./billing');
const app = express();
app.use('/api', require('./routes'));
app.use('/billing', createBillingRoutes());
app.listen(3000);
`,
		"server/src/routes/index.js": `const express = require('express');
const router = express.Router();
router.use('/users', require('./users'));
module.exports = router;
`,
		"server/src/routes/users.js": `const express = require('express');
const router = express.Router();
function show(req, res) { res.json({}); }
router.get('/:id', show);
module.exports = router;
`,
		"server/src/billing.js": `const express = require('express');
function createBillingRoutes() {
  const router = express.Router();
  router.get('/invoices', (req, res) => res.json([]));
  return router;
}
module.exports = { createBillingRoutes };
`,
	})
	scan := scanFixture(t, root, Options{})
	wantReached(t, scan, map[string][2]string{
		"showUser":     {"http GET /api/users/:x", "server/src/routes/users.js"},
		"listInvoices": {"http GET /billing/invoices", "server/src/billing.js"},
	})
}

// TestARequestMeetsAFastAPIRouteBehindTwoIncludes checks routers of FastAPI included in a chain
// across three modules, and a Django view behind two includes.
func TestARequestMeetsAFastAPIRouteBehindTwoIncludes(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function readUser(id: string) { return fetch(` + "`/api/v1/users/${id}`" + `); }
export async function orderDetail(id: string) { return fetch(` + "`/shop/api/orders/${id}/`" + `); }
`,
		"api/pyproject.toml":  "[project]\nname = \"shop-api\"\ndependencies = [\"fastapi\"]\n",
		"api/app/__init__.py": "",
		"api/app/main.py": `from fastapi import FastAPI

from app.api.api import api_router

app = FastAPI()
app.include_router(api_router, prefix="/api/v1")
`,
		"api/app/api/__init__.py": "",
		"api/app/api/api.py": `from fastapi import APIRouter

from app.api.endpoints import users

api_router = APIRouter()
api_router.include_router(users.router, prefix="/users")
`,
		"api/app/api/endpoints/__init__.py": "",
		"api/app/api/endpoints/users.py": `from fastapi import APIRouter

router = APIRouter()


@router.get("/{user_id}")
def read_user(user_id: int):
    return {"id": user_id}
`,
		"site/manage.py":          "import django\n",
		"site/requirements.txt":   "django\n",
		"site/site/__init__.py":   "",
		"site/shop/__init__.py":   "",
		"site/orders/__init__.py": "",
		"site/site/urls.py": `from django.urls import include, path

urlpatterns = [
    path("shop/", include("shop.urls")),
]
`,
		"site/shop/urls.py": `from django.urls import include, path

urlpatterns = [
    path("api/", include("orders.urls")),
]
`,
		"site/orders/urls.py": `from django.urls import path

from . import views

urlpatterns = [
    path("orders/<int:pk>/", views.detail),
]
`,
		"site/orders/views.py": "def detail(request, pk):\n    return None\n",
	})
	scan := scanFixture(t, root, Options{})
	wantReached(t, scan, map[string][2]string{
		"readUser":    {"http GET /api/v1/users/:x", "api/app/api/endpoints/users.py"},
		"orderDetail": {"http /shop/api/orders/:x", "site/orders/urls.py"},
	})
}

// TestARequestMeetsTheCatchAllRouteOfNextAuth checks the route of NextAuth in the app router of
// Next.js, which exports one handler under two names and answers every path below its folder.
func TestARequestMeetsTheCatchAllRouteOfNextAuth(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"package.json": `{"name": "shop", "private": true, "dependencies": {"next": "^15.0.0", "next-auth": "^4.0.0"}}`,
		"app/api/auth/[...nextauth]/route.ts": `import NextAuth from 'next-auth';
const handler = NextAuth({ providers: [] });
export { handler as GET, handler as POST };
`,
		"app/api/health/route.ts": "export default function health() { return new Response('ok'); }\n",
		"src/session.ts": `export async function session() { return fetch("/api/auth/session"); }
export async function callback() { return fetch("/api/auth/callback/github", { method: "POST" }); }
export async function health() { return fetch("/api/health", { method: "HEAD" }); }
`,
	})
	scan := scanFixture(t, root, Options{})
	wantReached(t, scan, map[string][2]string{
		"session":  {"http GET /api/auth/", "app/api/auth/[...nextauth]/route.ts"},
		"callback": {"http POST /api/auth/", "app/api/auth/[...nextauth]/route.ts"},
		"health":   {"http /api/health", "app/api/health/route.ts"},
	})
}

// TestRoutersInAChainOfOneFileAndPluginsGetEveryPrefix checks Hono routers mounted in a chain
// inside one file, a Fastify plugin that a file registers by its default export, a plugin that two
// places register, and two plugins that register each other.
func TestRoutersInAChainOfOneFileAndPluginsGetEveryPrefix(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"web/package.json": `{"name": "shop-web", "private": true}`,
		"web/src/api.ts": `export async function lista() { return fetch("/api/frentes/lista"); }
export async function orders() { return fetch("/api/orders"); }
export async function statusV1() { return fetch("/v1/status/live"); }
export async function statusV2() { return fetch("/v2/status/live"); }
`,
		"edge/package.json": `{"name": "shop-edge", "private": true, "dependencies": {"hono": "^4.0.0"}}`,
		"edge/src/index.ts": `import { Hono } from 'hono';
const app = new Hono();
const api = new Hono();
const frentes = new Hono();
frentes.get('/lista', (c) => c.json([]));
api.route('/frentes', frentes);
app.route('/api', api);
export default app;
`,
		"server/package.json": `{"name": "shop-server", "private": true, "dependencies": {"fastify": "^4.0.0"}}`,
		"server/src/main.ts": `import Fastify from 'fastify';
import orderRoutes from './orders';
import statusRoutes from './status';
const app = Fastify();
app.register(orderRoutes, { prefix: '/api' });
app.register(statusRoutes, { prefix: '/v1' });
app.register(statusRoutes, { prefix: '/v2' });
app.listen({ port: 3000 });
`,
		"server/src/orders.ts": `import type { FastifyInstance } from 'fastify';
export default async function orderRoutes(fastify: FastifyInstance) {
  fastify.get('/orders', async () => []);
}
`,
		"server/src/status.ts": `import type { FastifyInstance } from 'fastify';
import loop from './loop';
export default async function statusRoutes(fastify: FastifyInstance) {
  fastify.get('/status/live', async () => 'ok');
  fastify.register(loop, { prefix: '/loop' });
}
`,
		"server/src/loop.ts": `import type { FastifyInstance } from 'fastify';
import statusRoutes from './status';
export default async function loop(fastify: FastifyInstance) {
  fastify.get('/again', async () => 'ok');
  fastify.register(statusRoutes, { prefix: '/back' });
}
`,
	})
	scan := scanFixture(t, root, Options{})
	wantReached(t, scan, map[string][2]string{
		"lista":    {"http GET /api/frentes/lista", "edge/src/index.ts"},
		"orders":   {"http GET /api/orders", "server/src/orders.ts"},
		"statusV1": {"http GET /v1/status/live", "server/src/status.ts"},
		"statusV2": {"http GET /v2/status/live", "server/src/status.ts"},
	})
	// The loop between the two plugins stops, and each route keeps the prefixes of the chain.
	for _, id := range []string{"http GET /v1/loop/again", "http GET /v2/loop/again"} {
		if endpointOf(scan, id) == nil {
			t.Errorf("the endpoint %s is missing; the endpoints are %s", id, endpointIDs(scan))
		}
	}
	for _, endpoint := range scan.GetEndpoints() {
		if strings.Contains(endpoint.GetId(), "/back") || endpoint.GetId() == "http GET /status/live" || endpoint.GetId() == "http GET /again" {
			t.Errorf("the loop gave the endpoint %s", endpoint.GetId())
		}
	}
}
