package langs

import (
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

func TestScriptImportsOfEveryForm(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/app/demo.ts", `/**
 * The demo module. It shows every import form.
 */
import React, { useState as useS, type FC } from 'react';
import * as path from 'node:path';
import './side.css';
import type { Foo } from './types';
import def, * as rest from './mixed';
export { a, b as c } from './ab';
export * from './all';
export * as ns from './ns';
const fs = require('fs');
const { join, sep: separator } = require('path');
const lazy = () => import('./lazy');
const { createEngine } = await import('@lgtm/mock-server/engine');
import multi, {
  one,
  two as second,
} from "./multi";

export function add(a: number, b: number): number {
  return path.join(String(a), String(b)).length + useS(0)[0] + one + second;
}
function local() { rest.go(); def(); return fs.readFileSync('x') + separator + join('a'); }
`)
	checkFacts(t, "demo.ts", facts)
	if facts.Doc != "The demo module." {
		t.Errorf("the sentence of the file is %q", facts.Doc)
	}
	wantImport(t, facts, "react", "", "React=default", "useS=useState", "FC")
	wantImport(t, facts, "node:path", "path")
	wantImport(t, facts, "./side.css", "")
	wantImport(t, facts, "./types", "", "Foo")
	wantImport(t, facts, "./mixed", "rest", "def=default")
	wantImport(t, facts, "./ab", "", "a", "c=b")
	wantImport(t, facts, "./all", "", "*")
	wantImport(t, facts, "./ns", "", "ns=*")
	wantImport(t, facts, "fs", "fs")
	wantImport(t, facts, "path", "", "join", "separator=sep")
	wantImport(t, facts, "./lazy", "")
	wantImport(t, facts, "@lgtm/mock-server/engine", "", "createEngine")
	wantImport(t, facts, "./multi", "", "multi=default", "one", "second=two")
	if got := importOf(facts, "./multi"); got != nil && got.Line != 16 {
		t.Errorf("the import of ./multi is on line %d, want 16", got.Line)
	}
	if len(facts.Imports) != 13 {
		t.Errorf("found %d imports, want 13: %v", len(facts.Imports), specs(facts))
	}

	wantUse(t, facts, "add", "node:path", "join")
	wantUse(t, facts, "add", "react", "useState")
	wantUse(t, facts, "add", "./multi", "one")
	wantUse(t, facts, "add", "./multi", "two")
	wantUse(t, facts, "local", "./mixed", "go")
	wantUse(t, facts, "local", "./mixed", "default")
	wantUse(t, facts, "local", "fs", "readFileSync")
	wantUse(t, facts, "local", "path", "sep")
	wantUse(t, facts, "local", "path", "join")
	// A name that a file exports again from another file is a use of the whole file.
	wantUse(t, facts, "", "./ab", "a")
	wantUse(t, facts, "", "./ab", "b")
}

func TestScriptSymbols(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/app/shop.ts", `import { Base, type Foo } from './base';

/** Adds two numbers. It is exported. */
export function add(a: number, b: number): number {
  return a + b;
}
export function over(a: string): string;
export function over(a: number): number;
export function over(a: any): any { return a; }

// The shop of the demo.
export default class Shop extends Base<Foo> implements Thing {
  private count = 0;
  /** Opens the shop. */
  open(): void {
    if (this.count) { for (const x of []) { while (x) {} } }
  }
  static create = () => new Shop();
  get size(): number { return 1; }
  async *stream() {}
  #secret() { return `+"`${this.count}`"+`; }
}
export interface Thing {
  id: string;
  run(): void;
}
export type Id = string | number;
export enum Color { Red, Green }
export const LIMIT = 10;
const hidden = 5;
export const arrow = async (x: Foo) => {
  return x;
};
function local() { return hidden; }
export { local as renamed };
abstract class Shape<T> { abstract area(): number }
export function* numbers() { yield 1; }
export const typed: Handler<Foo> = function (x) { return x; };
`)
	checkFacts(t, "shop.ts", facts)
	add := wantSymbol(t, facts, "add", "function", true)
	if add.Line != 4 || add.EndLine != 6 || add.Doc != "Adds two numbers." {
		t.Errorf("add is %+v", *add)
	}
	over := wantSymbol(t, facts, "over", "function", true)
	if over.Line != 7 || over.EndLine != 9 {
		t.Errorf("the overloads of over run from line %d to line %d, want 7 to 9", over.Line, over.EndLine)
	}
	count := 0
	for _, symbol := range facts.Symbols {
		if symbol.Name == "over" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("the overloaded function is listed %d times", count)
	}
	shop := wantSymbol(t, facts, "Shop", "class", true)
	if shop.Line != 12 || shop.EndLine != 22 || shop.Doc != "The shop of the demo." {
		t.Errorf("Shop is %+v", *shop)
	}
	open := wantSymbol(t, facts, "open", "method", true)
	if open.Receiver != "Shop" || open.Doc != "Opens the shop." || open.Line != 15 || open.EndLine != 17 {
		t.Errorf("open is %+v", *open)
	}
	for _, name := range []string{"create", "size", "stream"} {
		if method := wantSymbol(t, facts, name, "method", true); method.Receiver != "Shop" {
			t.Errorf("%s belongs to %q", name, method.Receiver)
		}
	}
	thing := wantSymbol(t, facts, "Thing", "interface", true)
	if thing.Line != 23 || thing.EndLine != 26 {
		t.Errorf("Thing runs from line %d to line %d", thing.Line, thing.EndLine)
	}
	wantSymbol(t, facts, "Id", "type", true)
	wantSymbol(t, facts, "Color", "type", true)
	wantSymbol(t, facts, "LIMIT", "constant", true)
	arrow := wantSymbol(t, facts, "arrow", "function", true)
	if arrow.Line != 31 || arrow.EndLine != 33 {
		t.Errorf("arrow runs from line %d to line %d", arrow.Line, arrow.EndLine)
	}
	wantSymbol(t, facts, "local", "function", true)
	wantSymbol(t, facts, "Shape", "class", false)
	wantSymbol(t, facts, "numbers", "function", true)
	wantSymbol(t, facts, "typed", "function", true)
	if symbolOf(facts, "hidden") != nil {
		t.Errorf("a constant that is not exported is listed")
	}
	wantUse(t, facts, "Shop", "./base", "Base")
	wantUse(t, facts, "arrow", "./base", "Foo")
}

func TestScriptCommonJSExports(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "lib/tools.js", `'use strict';
function parse(text) { return text; }
function hidden() {}
class Reader { read() {} }
exports.format = function format(value) { return String(value); };
module.exports.reader = Reader;
module.exports = { parse, Reader };
`)
	checkFacts(t, "tools.js", facts)
	wantSymbol(t, facts, "parse", "function", true)
	wantSymbol(t, facts, "Reader", "class", true)
	wantSymbol(t, facts, "format", "function", true)
	wantSymbol(t, facts, "hidden", "function", false)
}

const serverSource = `import express, { Router } from 'express';
import Fastify from 'fastify';
import { Hono } from 'hono';
import KoaRouter from '@koa/router';
import axios from 'axios';
import ky from 'ky';
import { spawn, execFile } from 'node:child_process';
import { usersRouter } from './users';
import keys from './keys';
import { Pool } from 'pg';
import Redis from 'ioredis';
import { Queue, Worker } from 'bullmq';

const app = express();
const admin = Router();
const BASE = 'https://api.stripe.com/v1';
const pool = new Pool();
const redis = new Redis();
const jobs = new Queue('emails');

// Lists the orders. It reads the table.
app.get('/api/orders', async (req, res) => {
  const rows = await pool.query('SELECT id, total FROM orders WHERE customer = $1', [req.query.c]);
  res.json(rows);
});
app.post('/api/orders/:id/pay', requireUser, payOrder);
app.use('/admin', admin);
app.use('/users', usersRouter);
app.use('/keys', keys);
app.use(express.json());
admin.delete('/sessions/:sid', (req, res) => res.end());
admin.route('/flags').get(listFlags).put(setFlag);

const fastify = Fastify();
fastify.get('/health', async () => ({ ok: true }));
fastify.route({ method: 'POST', url: '/hooks/stripe', handler: stripeHook });
fastify.register(billing, { prefix: '/billing' });

const hono = new Hono();
hono.get('/v2/items/:id', (c) => c.json({}));
hono.route('/v2/sub', sub);

const kr = new KoaRouter({ prefix: '/koa' });
kr.get('/things', listThings);

async function payOrder(req, res) {
  const charge = await axios.post(` + "`${BASE}/charges`" + `, { amount: 1 });
  await fetch('https://hooks.slack.com/services/T000/B000', { method: 'POST', body: '{}' });
  const me = await fetch(` + "`/api/users/${req.params.id}/profile?full=1`" + `);
  await ky.put('https://files.example.net/upload/' + req.params.id);
  await axios({ method: 'patch', url: '/api/orders/7' });
  const socket = new WebSocket('wss://stream.partner.io/feed');
  const events = new EventSource('/api/events');
  await pool.query(` + "`INSERT INTO payments (order_id) VALUES ($1)`" + `, [1]);
  await redis.set('session:' + req.params.id, '1');
  await redis.get('config');
  await jobs.add('welcome', {});
  localStorage.setItem('lgtm:server', '/');
  const saved = sessionStorage.getItem('draft');
  indexedDB.open('cache-db');
  spawn('ffmpeg', ['-i', 'a']);
  execFile('/usr/bin/git', ['status']);
  const label = 'what truncate grow';
}
new Worker('emails', async (job) => {});
app.listen(8080);
`

func TestScriptServerEndpointsCallsAndStores(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/server/app.ts", serverSource)
	checkFacts(t, "app.ts", facts)

	list := wantEndpoint(t, facts, "http", "GET", "/api/orders")
	if list.Line != 22 || list.Doc != "Lists the orders." || list.Mount != "" {
		t.Errorf("the endpoint of the list is %+v", *list)
	}
	if pay := wantEndpoint(t, facts, "http", "POST", "/api/orders/:x/pay"); pay.Symbol != "payOrder" {
		t.Errorf("the handler of the payment is %q", pay.Symbol)
	}
	if sessions := wantEndpoint(t, facts, "http", "DELETE", "/sessions/:x"); sessions.Mount != "admin" {
		t.Errorf("the endpoint of the sessions is mounted on %q", sessions.Mount)
	}
	if flags := wantEndpoint(t, facts, "http", "GET", "/flags"); flags.Symbol != "listFlags" || flags.Mount != "admin" {
		t.Errorf("the endpoint of the flags is %+v", *flags)
	}
	wantEndpoint(t, facts, "http", "PUT", "/flags")
	wantEndpoint(t, facts, "http", "GET", "/health")
	if hook := wantEndpoint(t, facts, "http", "POST", "/hooks/stripe"); hook.Symbol != "stripeHook" {
		t.Errorf("the handler of the hook is %q", hook.Symbol)
	}
	wantEndpoint(t, facts, "http", "GET", "/v2/items/:x")
	wantEndpoint(t, facts, "http", "GET", "/koa/things")
	wantEndpoint(t, facts, "consumer", "", "emails")
	if len(facts.Endpoints) != 10 {
		t.Errorf("found %d endpoints, want 10: %+v", len(facts.Endpoints), facts.Endpoints)
	}

	wantMount(t, facts, "admin", "/admin", -1)
	wantMount(t, facts, "usersRouter", "/users", importIndex(facts, "./users"))
	wantMount(t, facts, "default", "/keys", importIndex(facts, "./keys"))
	wantMount(t, facts, "billing", "/billing", -1)
	wantMount(t, facts, "sub", "/v2/sub", -1)
	if len(facts.Mounts) != 5 {
		t.Errorf("found %d mounts, want 5: %+v", len(facts.Mounts), facts.Mounts)
	}

	if charge := wantCall(t, facts, "http", "POST", "/v1/charges"); charge.Host != "api.stripe.com" || charge.Symbol != "payOrder" {
		t.Errorf("the call of the charge is %+v", *charge)
	}
	if hook := wantCall(t, facts, "http", "POST", "/services/T000/B000"); hook.Host != "hooks.slack.com" {
		t.Errorf("the call of the hook goes to %q", hook.Host)
	}
	if profile := wantCall(t, facts, "http", "GET", "/api/users/:x/profile"); profile.Host != "" {
		t.Errorf("a call of the own server names the host %q", profile.Host)
	}
	if upload := wantCall(t, facts, "http", "PUT", "/upload/:x"); upload.Host != "files.example.net" {
		t.Errorf("the upload goes to %q", upload.Host)
	}
	wantCall(t, facts, "http", "PATCH", "/api/orders/7")
	if feed := wantCall(t, facts, "http", "GET", "/feed"); feed.Host != "stream.partner.io" {
		t.Errorf("the socket goes to %q", feed.Host)
	}
	wantCall(t, facts, "http", "GET", "/api/events")
	if len(facts.RemoteCalls) != 7 {
		t.Errorf("found %d remote calls, want 7: %+v", len(facts.RemoteCalls), facts.RemoteCalls)
	}

	wantStore(t, facts, "table", "orders", false)
	wantStore(t, facts, "table", "payments", true)
	wantStore(t, facts, "key", "session:", true)
	wantStore(t, facts, "key", "config", false)
	wantStore(t, facts, "queue", "emails", true)
	wantStore(t, facts, "browser", "localStorage:lgtm:server", true)
	wantStore(t, facts, "browser", "sessionStorage:draft", false)
	wantStore(t, facts, "browser", "indexedDB:cache-db", false)
	for _, use := range facts.StoreUses {
		if use.Name == "grow" {
			t.Errorf("a list of words was read as SQL: %+v", use)
		}
	}

	wantExternal(t, facts, "host", "api.stripe.com")
	wantExternal(t, facts, "host", "hooks.slack.com")
	wantExternal(t, facts, "host", "stream.partner.io")
	wantExternal(t, facts, "program", "ffmpeg")
	wantExternal(t, facts, "program", "git")
	if entry := wantEntry(t, facts, "server"); entry.Line != 66 {
		t.Errorf("the server starts on line %d, want 66", entry.Line)
	}
}

func TestScriptRouterOfAnotherFile(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/routes/users.js", `#!/usr/bin/env node
// @ts-check
// The users router. It is mounted by the server.
const express = require('express');
const router = express.Router();
const db = require('../db');
router.get('/', list);
router.get('/:id', async (req, res) => { res.json(await db.query("select * from users where id = $1")); });
router.use('/keys', require('./keys'));
function list(req, res) { res.send(/ab+c\/[/]/g.test(req.url) ? `+"`a${ `b${1}` }c`"+` : 1 / 2 / 3); }
module.exports = router;
`)
	checkFacts(t, "users.js", facts)
	if facts.Doc != "The users router." {
		t.Errorf("the sentence of the file is %q", facts.Doc)
	}
	wantImport(t, facts, "express", "express")
	wantImport(t, facts, "../db", "db")
	wantImport(t, facts, "./keys", "")
	// The file exports the router as its default export, so its endpoints carry that name.
	if root := wantEndpoint(t, facts, "http", "GET", "/"); root.Mount != "default" || root.Symbol != "list" {
		t.Errorf("the endpoint of the root is %+v", *root)
	}
	if one := wantEndpoint(t, facts, "http", "GET", "/:x"); one.Mount != "default" {
		t.Errorf("the endpoint of one user is mounted on %q", one.Mount)
	}
	wantMount(t, facts, "default", "/keys", importIndex(facts, "./keys"))
	wantStore(t, facts, "table", "users", false)
	wantHint(t, facts, "script")
	if entry := wantEntry(t, facts, "command"); entry.Label != "users" {
		t.Errorf("the command is labelled %q", entry.Label)
	}
	wantSymbol(t, facts, "list", "function", false)

	named := analyze(t, "src/routes/named.ts", `import { Router } from 'express';
export const usersRouter = Router();
usersRouter.post('/invite', invite);
export function register(app) {
  app.get('/late', late);
}
`)
	if invite := wantEndpoint(t, named, "http", "POST", "/invite"); invite.Mount != "usersRouter" {
		t.Errorf("the endpoint of a named router is mounted on %q", invite.Mount)
	}
	if late := wantEndpoint(t, named, "http", "GET", "/late"); late.Symbol != "late" {
		t.Errorf("the endpoint of a router that is a parameter is %+v", *late)
	}
}

func TestScriptDoesNotInventEndpoints(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/lib/cache.ts", `const cache = new Map<string, number>();
const params = new URLSearchParams(location.search);
export function read(key: string) {
  cache.get('/not/a/route');
  params.get('/also/not');
  cache.delete('/x');
  headers.set('/y', '1');
  const text = "see https://example.com/docs and http://localhost:3000/x";
  const division = a / b / c;
  const pattern = /https:\/\/evil\.example\.org\/x/;
  return text;
}
`)
	checkFacts(t, "cache.ts", facts)
	if len(facts.Endpoints) != 0 {
		t.Errorf("a map was read as a router: %+v", facts.Endpoints)
	}
	if len(facts.RemoteCalls) != 0 {
		t.Errorf("found remote calls in a file without any: %+v", facts.RemoteCalls)
	}
	if len(facts.Externals) != 0 {
		t.Errorf("placeholder hosts are externals: %+v", facts.Externals)
	}
}

func TestScriptConnect(t *testing.T) {
	t.Parallel()
	client := analyze(t, "src/web/calls.ts", `import { createClient, createPromiseClient } from '@connectrpc/connect';
import { FileService } from '@lgtm/api/checkouts';
import { OrderService } from './gen/order_connect';
import * as sessions from './gen/session_connect';

const client = createClient(OrderService, transport);
const clients = { files: createClient(FileService, transport), session: createPromiseClient(sessions.SessionService, transport) };

export async function load(scope, state) {
  await client.placeOrder({ id: 1 });
  const list = await clients.files.listCheckouts({});
  await clients.session.getServer({});
  const other = await scope.clients.git.getGitStatus(place, options);
  const third = await props.api.orders.cancelOrder({});
  state.things.doIt();
  console.log(list.items.map((x) => x));
  for await (const event of api().projects.watchProjects({}, { signal })) {}
}
`)
	checkFacts(t, "calls.ts", client)
	place := wantCall(t, client, "rpc", "", "client.placeOrder")
	wantKeys(t, "placeOrder", place.Keys, architecture.RPCServiceKey("OrderService", "placeOrder"), architecture.RPCMethodKey("placeOrder"))
	if place.Symbol != "load" || place.Line != 10 {
		t.Errorf("the call of placeOrder is %+v", *place)
	}
	list := wantCall(t, client, "rpc", "", "files.listCheckouts")
	wantKeys(t, "listCheckouts", list.Keys, architecture.RPCServiceKey("FileService", "listCheckouts"), architecture.RPCStemKey("files", "listCheckouts"), architecture.RPCMethodKey("listCheckouts"))
	server := wantCall(t, client, "rpc", "", "session.getServer")
	wantKeys(t, "getServer", server.Keys, architecture.RPCServiceKey("SessionService", "getServer"), architecture.RPCStemKey("session", "getServer"))
	git := wantCall(t, client, "rpc", "", "git.getGitStatus")
	wantKeys(t, "getGitStatus", git.Keys, architecture.RPCStemKey("git", "getGitStatus"), architecture.RPCMethodKey("getGitStatus"))
	if slices.Contains(git.Keys, architecture.RPCServiceKey("GitService", "getGitStatus")) {
		t.Errorf("a call names a service that the file does not show: %v", git.Keys)
	}
	wantCall(t, client, "rpc", "", "orders.cancelOrder")
	wantCall(t, client, "rpc", "", "projects.watchProjects")
	if len(client.RemoteCalls) != 6 {
		t.Errorf("found %d remote calls, want 6: %+v", len(client.RemoteCalls), client.RemoteCalls)
	}

	server2 := analyze(t, "src/mock/engine.ts", `import type { ConnectRouter } from '@connectrpc/connect';
import { SessionService } from '@lgtm/api/session';
import { ProjectService } from '@lgtm/api/projects';

export function routes(router: ConnectRouter) {
  router.service(SessionService, {
    // Answers the discovery call.
    getServer(request) { return {}; },
    async signIn(request, context) { return {}; },
    signOut: async () => ({}),
  });
  router.rpc(ProjectService.method.watchRepositories, async function* (request, context) { yield {}; });
  router.rpc(ProjectService, ProjectService.methods.listFolders, listFolders);
}
`)
	checkFacts(t, "engine.ts", server2)
	get := wantEndpoint(t, server2, "rpc", "", "/SessionService/GetServer")
	wantKeys(t, "getServer", get.Keys, architecture.RPCServiceKey("SessionService", "getServer"), architecture.RPCStemKey("SessionService", "getServer"), architecture.RPCMethodKey("getServer"))
	if get.Line != 8 {
		t.Errorf("the handler of getServer is on line %d, want 8", get.Line)
	}
	wantEndpoint(t, server2, "rpc", "", "/SessionService/SignIn")
	wantEndpoint(t, server2, "rpc", "", "/SessionService/SignOut")
	watch := wantEndpoint(t, server2, "rpc", "", "/ProjectService/WatchRepositories")
	wantKeys(t, "watchRepositories", watch.Keys, architecture.RPCServiceKey("ProjectService", "watchRepositories"))
	wantEndpoint(t, server2, "rpc", "", "/ProjectService/ListFolders")
	if len(server2.Endpoints) != 5 {
		t.Errorf("found %d endpoints, want 5: %+v", len(server2.Endpoints), server2.Endpoints)
	}
}

func TestScriptScreensAndEntries(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/web/routes.tsx", `import { h, render } from 'preact';
import { Router, Route } from 'preact-router';
import { createBrowserRouter } from 'react-router-dom';
import Home from './screens/Home';
import { Settings } from './screens/Settings';

export const router = createBrowserRouter([
  { path: '/', element: <Home /> },
  { path: '/settings/:tab', element: <Settings />, children: [{ path: 'keys', Component: Keys }] },
  { path: '/lazy', lazy: () => import('./screens/Lazy') },
]);

const vueRoutes = [{ path: '/about', component: About, name: 'about' }];

function Keys() { return <div class="select from here">{items.map((x) => <b key={x}>{x > 1 ? <i/> : null}</b>)}</div>; }

/** The shell of the application. */
export function App() {
  return (
    <Router>
      <Route path="/orders/:id" component={Settings} />
      <Home path="/direct" />
    </Router>
  );
}
render(<App />, document.getElementById('app')!);
`)
	checkFacts(t, "routes.tsx", facts)
	wantScreen(t, facts, "/", "Home")
	wantScreen(t, facts, "/settings/:tab", "Settings")
	wantScreen(t, facts, "/settings/:tab/keys", "Keys")
	wantScreen(t, facts, "/lazy", "Lazy")
	wantScreen(t, facts, "/about", "About")
	wantScreen(t, facts, "/orders/:id", "Settings")
	wantScreen(t, facts, "/direct", "Home")
	wantSymbol(t, facts, "Keys", "component", false)
	if app := wantSymbol(t, facts, "App", "component", true); app.Doc != "The shell of the application." {
		t.Errorf("the sentence of App is %q", app.Doc)
	}
	if entry := wantEntry(t, facts, "program"); entry.Label != "App" || entry.Line != 26 {
		t.Errorf("the start of the website is %+v", *entry)
	}
	wantImport(t, facts, "./screens/Lazy", "")
	wantUse(t, facts, "App", "./screens/Settings", "Settings")
	wantUse(t, facts, "App", "preact-router", "Route")
	if len(facts.StoreUses) != 0 {
		t.Errorf("a class attribute was read as SQL: %+v", facts.StoreUses)
	}

	root := analyze(t, "src/main.tsx", `import { createRoot } from 'react-dom/client';
import App from './App';
createRoot(document.getElementById('root')!).render(<App />);
`)
	wantEntry(t, root, "program")

	vue := analyze(t, "src/main.ts", `import { createApp } from 'vue';
import App from './App.vue';
createApp(App).mount('#app');
`)
	wantEntry(t, vue, "program")
}

func TestScriptRoutesOfTheFileSystem(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file, source string
		check              func(t *testing.T, facts *architecture.FileFacts)
	}{
		{"a page of the app folder of Next.js", "app/orders/[id]/page.tsx",
			"export default function OrderPage({ params }) { return <main>{params.id}</main>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				wantScreen(t, facts, "/orders/:id", "OrderPage")
				wantSymbol(t, facts, "OrderPage", "component", true)
			}},
		{"the root page under src and a route group", "src/app/(shop)/page.tsx",
			"export default function Home() { return <main/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) { wantScreen(t, facts, "/", "Home") }},
		{"a route file of Next.js", "app/api/orders/[id]/route.ts",
			"import { NextResponse } from 'next/server';\nexport async function GET(request: Request) { return NextResponse.json({}); }\nexport const POST = async (request: Request) => new Response('');\nexport function helper() {}\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				if get := wantEndpoint(t, facts, "http", "GET", "/api/orders/:x"); get.Symbol != "GET" || get.Line != 2 {
					t.Errorf("the handler is %+v", *get)
				}
				wantEndpoint(t, facts, "http", "POST", "/api/orders/:x")
				if len(facts.Endpoints) != 2 {
					t.Errorf("found %d endpoints, want 2: %+v", len(facts.Endpoints), facts.Endpoints)
				}
			}},
		{"an API file of the pages folder", "pages/api/hello.ts",
			"export default function handler(req, res) { res.status(200).json({}); }\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				if hello := wantEndpoint(t, facts, "http", "", "/api/hello"); hello.Symbol != "handler" {
					t.Errorf("the handler is %q", hello.Symbol)
				}
				if len(facts.Screens) != 0 {
					t.Errorf("an API file is a screen: %+v", facts.Screens)
				}
			}},
		{"a page of the pages folder", "pages/blog/[slug].tsx",
			"export default function Post() { return <article/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) { wantScreen(t, facts, "/blog/:slug", "Post") }},
		{"a page of SvelteKit", "src/routes/blog/[slug]/+page.svelte",
			"<!-- The page of one post. It loads the post. -->\n<script lang=\"ts\">\n  import { onMount } from 'svelte';\n  import Card from '$lib/Card.svelte';\n  export let data;\n  onMount(async () => { await fetch('/api/posts/' + data.slug); });\n</script>\n<h1>{data.title}</h1>\n<style> h1 { color: red; } </style>\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				if facts.Doc != "The page of one post." {
					t.Errorf("the sentence of the file is %q", facts.Doc)
				}
				wantImport(t, facts, "svelte", "", "onMount")
				wantImport(t, facts, "$lib/Card.svelte", "", "Card=default")
				wantCall(t, facts, "http", "GET", "/api/posts/:x")
				if len(facts.Screens) != 1 || facts.Screens[0].Route != "/blog/:slug" {
					t.Errorf("the screens are %+v", facts.Screens)
				}
				if got := importOf(facts, "svelte"); got != nil && got.Line != 3 {
					t.Errorf("the import of a script block is on line %d, want 3", got.Line)
				}
			}},
		{"a component of Vue in a views folder", "src/views/UserList.vue",
			"<template>\n  <div class=\"users\">{{ users.length }}</div>\n</template>\n<script setup lang=\"ts\">\nimport { ref } from 'vue';\nimport axios from 'axios';\nconst users = ref([]);\nasync function load() { users.value = (await axios.get('/api/users')).data; }\n</script>\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				wantSymbol(t, facts, "UserList", "component", true)
				wantImport(t, facts, "vue", "", "ref")
				if call := wantCall(t, facts, "http", "GET", "/api/users"); call.Line != 8 || call.Symbol != "load" {
					t.Errorf("the call is %+v", *call)
				}
				wantScreen(t, facts, "", "UserList")
			}},
		{"a screen of this repository's kind", "src/frontend/src/screens/git.tsx",
			"import { h } from 'preact';\nconst helper = 1;\n/** The Git view. */\nexport function GitView() { return <div/>; }\nexport function parse() {}\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				wantScreen(t, facts, "", "GitView")
				if len(facts.Screens) != 1 {
					t.Errorf("the screens are %+v", facts.Screens)
				}
			}},
		{"a file of screens with parts", "src/frontend/src/screens/git.tsx",
			"export function Toolbar() { return <div/>; }\nexport function GitTab() { return <div><Toolbar/></div>; }\nexport function CommitRow() { return <div/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				wantScreen(t, facts, "", "GitTab")
				if len(facts.Screens) != 1 {
					t.Errorf("a file of screens draws %d screens, want 1: %+v", len(facts.Screens), facts.Screens)
				}
			}},
		{"a part of a screen in a folder below", "src/frontend/src/screens/architecture/board/shell.tsx",
			"export function BoardShell() { return <div/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				if len(facts.Screens) != 0 {
					t.Errorf("a part of a screen is a screen: %+v", facts.Screens)
				}
				wantSymbol(t, facts, "BoardShell", "component", true)
			}},
		{"the page of a folder below a folder of screens", "src/frontend/src/screens/architecture/page.tsx",
			"export function ArchitecturePage() { return <div/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) { wantScreen(t, facts, "", "ArchitecturePage") }},
		{"a page in a folder of pages", "packages/web/src/pages/settings/Profile.tsx",
			"export default function Profile() { return <div/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) { wantScreen(t, facts, "", "Profile") }},
		{"a component below a folder of pages", "packages/web/src/pages/settings/components/Field.tsx",
			"export function Field() { return <div/>; }\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				if len(facts.Screens) != 0 {
					t.Errorf("a component is a screen: %+v", facts.Screens)
				}
			}},
		{"a file of a screens folder without a component", "src/frontend/src/screens/format.ts",
			"export function format(x: number) { return String(x); }\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				if len(facts.Screens) != 0 {
					t.Errorf("a file without a component is a screen: %+v", facts.Screens)
				}
			}},
		{"a command with a shebang", "bin/cli.mjs",
			"#!/usr/bin/env node\nimport { createServer } from 'node:http';\nconst server = createServer((req, res) => res.end('ok'));\nserver.listen(3000);\n",
			func(t *testing.T, facts *architecture.FileFacts) {
				wantEntry(t, facts, "command")
				wantEntry(t, facts, "server")
				wantHint(t, facts, "script")
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			facts := analyze(t, c.file, c.source)
			checkFacts(t, c.file, facts)
			c.check(t, facts)
		})
	}
}

func TestScriptHints(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file, source, hint string
		noEntries                bool
	}{
		{"a generated file", "src/gen/thing_pb.ts", "// @generated by protoc-gen-es v2 with parameter \"target=ts\"\n/* eslint-disable */\nexport const ThingSchema = 1;\n", "generated", false},
		{"a file that says do not edit", "src/api/client.js", "/* Code generated by a tool. DO NOT EDIT. */\nexport const x = 1;\n", "generated", false},
		{"a deprecated file", "src/old.ts", "/**\n * @deprecated Use the new module.\n */\nexport const x = 1;\n", "deprecated", false},
		{"a story", "src/components/Button.stories.tsx", "import { Button } from './Button';\nexport default { title: 'Button' };\nexport const Primary = () => <Button />;\n", "example", false},
		{"a test by its name", "src/lib/math.test.ts", "import { add } from './math';\nimport { render } from 'preact';\nrender(<App />, document.body);\n", "test", true},
		{"a test by its imports", "src/lib/check.ts", "import { describe, it, expect } from 'vitest';\nimport express from 'express';\ndescribe('x', () => { it('y', () => { express().listen(1); }); });\n", "test", true},
		{"a mock", "src/__mocks__/api.ts", "export const api = {};\n", "mock", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			facts := analyze(t, c.file, c.source)
			checkFacts(t, c.file, facts)
			wantHint(t, facts, c.hint)
			if c.noEntries && (len(facts.Entries) != 0 || len(facts.Screens) != 0) {
				t.Errorf("a test has the entries %+v and the screens %+v", facts.Entries, facts.Screens)
			}
		})
	}
	generated := analyze(t, "src/gen/thing_pb.ts", "// @generated by protoc-gen-es v2\n/* eslint-disable */\nexport const ThingSchema = 1;\n")
	if schema := symbolOf(generated, "ThingSchema"); schema == nil || schema.Doc != "" {
		t.Errorf("a comment for a tool is the sentence of a definition: %+v", schema)
	}
	plain := analyze(t, "src/lib/plain.ts", "// A plain module.\nexport const x = 1;\n")
	if len(plain.Hints) != 0 {
		t.Errorf("a plain file has the hints %v", plain.Hints)
	}
}

// The tests below read files of this repository, because the demonstration of the Architecture
// page runs on it. Each test skips when its file is not in the checkout.

func TestRealContractClients(t *testing.T) {
	t.Parallel()
	name := "src/frontend/src/server/api.ts"
	facts := analyze(t, name, string(realFile(t, name)))
	checkFacts(t, name, facts)
	if facts.Doc == "" {
		t.Errorf("the file has no sentence")
	}
	connect := importOf(facts, "@connectrpc/connect")
	if connect == nil || !slices.Contains(connect.Names, "createClient") {
		t.Errorf("the import of the Connect library is %+v", connect)
	}
	contract := 0
	for _, imp := range facts.Imports {
		if strings.HasPrefix(imp.Spec, "@lgtm/api/") {
			contract++
			if len(imp.Names) == 0 {
				t.Errorf("the import %s binds no name", imp.Spec)
			}
		}
	}
	if contract < 10 {
		t.Errorf("found %d imports of the contract, want at least 10: %v", contract, specs(facts))
	}
	if engine := importOf(facts, "@lgtm/mock-server/engine"); engine == nil || !slices.Contains(engine.Names, "createEngine") {
		t.Errorf("the dynamic import of the mock server is %+v", engine)
	}
	wantSymbol(t, facts, "Api", "interface", true)
	wantSymbol(t, facts, "api", "function", true)
	wantSymbol(t, facts, "openServer", "function", true)
	call := wantCall(t, facts, "rpc", "", "session.getServer")
	wantKeys(t, "session.getServer", call.Keys, architecture.RPCServiceKey("SessionService", "getServer"), architecture.RPCStemKey("session", "getServer"), architecture.RPCMethodKey("getServer"))
	if call.Symbol != "openServer" {
		t.Errorf("the discovery call is made in %q", call.Symbol)
	}
	wantUse(t, facts, "Api", "@connectrpc/connect", "Client")
}

func TestRealScreen(t *testing.T) {
	t.Parallel()
	name := "src/frontend/src/screens/map.tsx"
	facts := analyze(t, name, string(realFile(t, name)))
	checkFacts(t, name, facts)
	wantSymbol(t, facts, "MapTab", "component", true)
	wantScreen(t, facts, "", "MapTab")
	if len(facts.Imports) == 0 {
		t.Errorf("the screen has no imports")
	}
	for _, imp := range facts.Imports {
		if !strings.HasPrefix(imp.Spec, ".") && !strings.HasPrefix(imp.Spec, "@") && !strings.Contains(imp.Spec, "preact") {
			t.Logf("an import of another kind: %s", imp.Spec)
		}
	}
	if facts.Doc == "" {
		t.Errorf("the screen has no sentence")
	}
}

func TestRealApplicationShell(t *testing.T) {
	t.Parallel()
	name := "src/frontend/src/app.tsx"
	facts := analyze(t, name, string(realFile(t, name)))
	checkFacts(t, name, facts)
	if len(facts.Imports) < 30 {
		t.Errorf("found %d imports, want at least 30", len(facts.Imports))
	}
	if app := wantSymbol(t, facts, "App", "component", true); app.EndLine-app.Line < 20 {
		t.Errorf("App runs from line %d to line %d", app.Line, app.EndLine)
	}
	components := 0
	for _, symbol := range facts.Symbols {
		if symbol.Kind == "component" {
			components++
		}
	}
	if components < 10 {
		t.Errorf("found %d components, want at least 10", components)
	}
	if entry := wantEntry(t, facts, "program"); entry.Label != "App" {
		t.Errorf("the start of the website is %+v", *entry)
	}
	if len(facts.Uses) < 100 {
		t.Errorf("found %d uses, want at least 100", len(facts.Uses))
	}
	if len(facts.StoreUses) != 0 || len(facts.Endpoints) != 0 {
		t.Errorf("the shell has store uses %+v and endpoints %+v", facts.StoreUses, facts.Endpoints)
	}
	if facts.Doc == "" {
		t.Errorf("the leading comment after the imports was not read")
	}
}

func TestRealMockEngine(t *testing.T) {
	t.Parallel()
	name := "src/mock-server/src/engine.ts"
	facts := analyze(t, name, string(realFile(t, name)))
	checkFacts(t, name, facts)
	get := wantEndpoint(t, facts, "rpc", "", "/SessionService/GetServer")
	wantKeys(t, "getServer", get.Keys, architecture.RPCServiceKey("SessionService", "getServer"), architecture.RPCStemKey("SessionService", "getServer"), architecture.RPCMethodKey("getServer"))
	watch := wantEndpoint(t, facts, "rpc", "", "/ProjectService/WatchRepositories")
	wantKeys(t, "watchRepositories", watch.Keys, architecture.RPCServiceKey("ProjectService", "watchRepositories"))
	if len(facts.Endpoints) < 20 {
		t.Errorf("found %d endpoints, want at least 20", len(facts.Endpoints))
	}
	for _, endpoint := range facts.Endpoints {
		if endpoint.Kind != architecture.KindRPC || !strings.HasPrefix(endpoint.Address, "/") || endpoint.Line <= 0 {
			t.Errorf("the endpoint %+v is not a handler of the contract", endpoint)
		}
	}
	if router := importOf(facts, "@connectrpc/connect"); router == nil || !slices.Contains(router.Names, "ConnectRouter") {
		t.Errorf("the import of the Connect library is %+v", router)
	}
	wantImport(t, facts, "./models.ts", "", "sampleModels")
}

func TestRealCheckoutCalls(t *testing.T) {
	t.Parallel()
	name := "src/frontend/src/server/checkouts.ts"
	facts := analyze(t, name, string(realFile(t, name)))
	checkFacts(t, name, facts)
	list := wantCall(t, facts, "rpc", "", "files.listCheckouts")
	wantKeys(t, "files.listCheckouts", list.Keys, architecture.RPCStemKey("files", "listCheckouts"), architecture.RPCMethodKey("listCheckouts"))
	if list.Symbol != "listCheckouts" {
		t.Errorf("the call is made in %q", list.Symbol)
	}
	status := wantCall(t, facts, "rpc", "", "git.getGitStatus")
	wantKeys(t, "git.getGitStatus", status.Keys, architecture.RPCStemKey("git", "getGitStatus"))
	if len(facts.RemoteCalls) < 15 {
		t.Errorf("found %d remote calls, want at least 15", len(facts.RemoteCalls))
	}
	for _, call := range facts.RemoteCalls {
		if call.Kind != architecture.KindRPC {
			t.Errorf("the call %+v is not a call of the contract", call)
		}
	}
	wantSymbol(t, facts, "listCheckouts", "function", true)
	wantSymbol(t, facts, "CheckoutView", "interface", true)
	contract := importOf(facts, "@lgtm/api/checkouts")
	if contract == nil || !slices.Contains(contract.Names, "FileService") {
		t.Errorf("the import of the contract is %+v", contract)
	}
	wantUse(t, facts, "", "@lgtm/api/checkouts", "FileLabel")
}

// A construct that the lexer reads wrongly would hide the definitions after it, so each case ends
// with a function that must be found on its line.
func TestScriptLexerStaysInStep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file, source string
	}{
		{"a regular expression with quotes and slashes", "a.ts", "const re = /[/'\"`]\\/(?<n>x)/giu, other = a / b / c;\nconst s = x.replace(/'/g, \"\\\\'\");\n"},
		{"a regular expression after a keyword and a bracket", "a.js", "function f(x) { if (x) return /}{/.test(x); for (;;) /\\{/.exec(x); return x++ / 2; }\n"},
		{"division after a closing bracket", "a.js", "const a = (b) / 2, c = d[0] / e / f, g = h() / 3 /* x */ / 4;\n"},
		{"templates inside templates", "a.ts", "const a = `x ${ `y ${ { a: `z${1}` }.a } ` } \\` ${'}'}`;\nconst b = `}{`;\n"},
		{"a template type", "a.ts", "type Key = `${Prefix}-${'a' | 'b'}`;\ntype Fn = <T>(x: T) => T;\n"},
		{"generics and comparisons in TypeScript", "a.ts", "const f = <T,>(x: T): Array<Map<string, T>> => [];\nconst ok = a < b && c > d;\nconst v = <Foo>bar;\nconst w = new Map<string, Array<number>>();\nconst s = a >> b >>> c;\n"},
		{"generics and comparisons in TSX", "a.tsx", "const f = <T extends unknown>(x: T) => x;\nconst g = <T,>(x: T) => x;\nconst ok = a < b && c > d;\nconst n = i < items.length ? <b>{i}</b> : null;\nconst w = new Map<string, Array<number>>();\n"},
		{"text of an element with quotes and braces", "a.tsx", "const a = <p title='it\"s' data-x=\"y'z\">Don't {x} \"stop\" {/* a ' comment */} `here` // not a comment\n  </p>;\nconst b = <>{list.map((x) => <li key={x}>{x}'s</li>)}</>;\n"},
		{"elements in attributes and conditions", "a.tsx", "const a = <A b={<B c={`d${e}`} />} f={() => <C/>} {...g}>{h ? <D/> : <E>{'}'}</E>}{i && <F.G-h j:k=\"l\"/>}</A>;\n"},
		{"entities and a closing bracket in text", "a.jsx", "const a = <p>&lt;b&gt; a > b &amp;&amp; c } d</p>;\nconst b = <input disabled value={1 > 0 ? 'a' : \"b\"} />;\n"},
		{"classes with fields, accessors and decorators", "a.ts", "@Component({ selector: 'x', template: `<a>{{ '}' }}</a>` })\nclass A<T extends { a: string }> extends B<T> implements C {\n  static #count = 0;\n  private x: Array<{ y: string }> = [];\n  handler = async (e: Event): Promise<void> => { await e; };\n  get v(): { z: number } { return { z: 1 }; }\n  @Input() set w(value: string) {}\n  static { A.#count++; }\n  ['computed' + 1]() {}\n  declare readonly q?: number;\n}\n"},
		{"objects with methods and keywords as names", "a.js", "const o = { function: 1, class: 2, import() {}, get x() { return 1; }, async *gen() {}, 'quoted'() {}, [k]: () => ({}), default: 3, new: 4 };\no.class = o.function + o.import();\n"},
		{"types of TypeScript", "a.ts", "declare global { interface Window { x: number } }\ndeclare module 'm' { export function n(): void; }\nexport abstract class S { abstract a(): void; protected abstract b: string }\nfunction assert(x: unknown): asserts x is string {}\nconst c = { a: 1 } satisfies Record<string, number> as const;\nlet d = e!.f!.g as unknown as H<I>;\nenum J { K = 'k', L = K.length }\nnamespace M.N { export const o = 1; }\ntype P = { [Q in keyof R]?: R[Q] extends infer U ? U : never };\n"},
		{"labels, optional chains and exponents", "a.ts", "outer: for (const a of b) { if (a?.c?.[0]?.(1) ?? d) continue outer; e **= 2; f ||= g; h &&= i; j ??= k; }\nconst l = m ? n : o ? p : q;\n"},
		{"comments in odd places", "a.ts", "function /* a */ g /* b */ ( /* c */ x /* d */ ) /* e */ { // f '\n  return x /* ` */ + 1; /* ${ */\n}\n/** @deprecated */ // tail\n"},
		{"a line break after return and before a template", "a.js", "function g() {\n  return\n  `x`\n}\nconst h = function* () { yield\n/re/ }\n"},
		{"a script block of Vue with a template that holds code", "a.vue", "<template>\n  <div :class=\"{ a: b > 1 }\" @click=\"() => { c++ }\">{{ `x${d}` }} it's</div>\n</template>\n<script lang=\"ts\">\nimport { defineComponent } from 'vue';\nconst pattern = /<\\/script/;\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			source := c.source
			lines := strings.Count(source, "\n") + 1
			source += "export function afterTheCase(first: number) {\n  return fetch('/api/after');\n}\n"
			if strings.HasSuffix(c.file, ".vue") {
				source += "</script>\n"
			}
			facts := analyze(t, c.file, source)
			checkFacts(t, c.file, facts)
			after := symbolOf(facts, "afterTheCase")
			if after == nil {
				var names []string
				for _, symbol := range facts.Symbols {
					names = append(names, symbol.Name)
				}
				t.Fatalf("the function after the case is missing; the definitions are %v", names)
			}
			if after.Line != lines || after.EndLine != lines+2 || after.Kind != "function" || !after.Exported {
				t.Errorf("the function after the case is %+v, want the lines %d to %d", *after, lines, lines+2)
			}
			if call := callOf(facts, "http", "GET", "/api/after"); call == nil || call.Symbol != "afterTheCase" || call.Line != lines+1 {
				t.Errorf("the call after the case is %+v among %+v", call, facts.RemoteCalls)
			}
		})
	}
}

func TestScriptRouteElements(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, source string
		screens      map[string]string
	}{
		{"elements of react-router", "import { Routes, Route } from 'react-router-dom';\nimport Users from './Users';\nexport function App() {\n  return (\n    <Routes>\n      <Route path=\"/\" element={<Home />} />\n      <Route path=\"/users\" element={<Layout />}>\n        <Route index element={<Users />} />\n        <Route path=\":id\" element={<RequireUser><Profile /></RequireUser>} />\n      </Route>\n      <Route path=\"*\" element={<NotFound />} />\n    </Routes>\n  );\n}\n",
			map[string]string{"/": "Home", "/users": "Layout", "/users/:id": "Profile"}},
		{"children of a route of wouter", "import { Route, Switch } from 'wouter';\nexport const App = () => (\n  <Switch>\n    <Route path=\"/inbox\" component={Inbox} />\n    <Route path=\"/users/:name\">\n      <UserPage />\n    </Route>\n    <Route path=\"/about\">{() => <About />}</Route>\n  </Switch>\n);\n",
			map[string]string{"/inbox": "Inbox", "/users/:name": "UserPage"}},
		{"records of vue-router", "import { createRouter, createWebHistory } from 'vue-router';\nimport Home from './views/Home.vue';\nconst routes = [\n  { path: '/', name: 'home', component: Home },\n  { path: '/about', component: () => import('./views/About.vue') },\n  { path: '/users/:id', components: { default: User }, children: [{ path: 'posts', component: UserPosts }] },\n];\nexport const router = createRouter({ history: createWebHistory(), routes });\n",
			map[string]string{"/": "Home", "/about": "About", "/users/:id/posts": "UserPosts"}},
		{"the pages of preact-router", "import Router from 'preact-router';\nexport function App() {\n  return (\n    <Router>\n      <Home path=\"/\" />\n      <Profile path=\"/profile/:user\" />\n      <div class=\"x\" path=\"/not-a-screen\" />\n    </Router>\n  );\n}\n",
			map[string]string{"/": "Home", "/profile/:user": "Profile"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			facts := analyze(t, "src/app.tsx", c.source)
			checkFacts(t, "app.tsx", facts)
			for route, symbol := range c.screens {
				wantScreen(t, facts, route, symbol)
			}
			for _, screen := range facts.Screens {
				if !isUpper(screen.Symbol) || screen.Route == "/not-a-screen" {
					t.Errorf("the screen %+v is no component", screen)
				}
			}
		})
	}
}
