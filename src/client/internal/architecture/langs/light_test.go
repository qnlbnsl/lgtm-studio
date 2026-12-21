package langs

import (
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

const rustSource = `//! The server of the shop. It answers the website.
use std::collections::HashMap;
use axum::{routing::{get, post}, Router};
use crate::store::{Orders, Customer as Buyer};
use super::config;
use shop_core::money::Amount;
use tokio::{
    net::TcpListener,
    sync::Mutex,
};
mod handlers;
pub mod store;
extern crate serde;

/// One order of a customer.
#[derive(Debug, Clone)]
pub struct Order {
    pub id: u64,
}

pub trait Priced {
    fn price(&self) -> Amount;
}

impl Priced for Order {
    /// Returns the price of the order.
    fn price(&self) -> Amount {
        let rows = sqlx::query("SELECT id, total FROM orders WHERE paid = false");
        Amount::zero()
    }
}

impl Order {
    pub async fn load(id: u64) -> Self { Order { id } }
}

pub const MAX_ORDERS: usize = 10;

#[get("/health")]
async fn health() -> &'static str { "ok" }

fn routes() -> Router {
    Router::new()
        .route("/orders", get(handlers::list_orders).post(handlers::create_order))
        .route("/orders/:id", get(show_order))
        .nest("/admin", admin::routes())
}

#[tokio::main]
async fn main() {
    let listener = tokio::net::TcpListener::bind("0.0.0.0:3000").await.unwrap();
    let body = reqwest::get("https://rates.partner.io/v1/latest").await;
    std::process::Command::new("pg_dump").arg("shop").spawn();
    let lifetime: &'static str = "a 'quoted' word";
    axum::serve(listener, routes()).await.unwrap();
}
`

func TestRust(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "crates/api/src/main.rs", rustSource)
	checkFacts(t, "main.rs", facts)
	if facts.Doc != "The server of the shop." {
		t.Errorf("the sentence of the file is %q", facts.Doc)
	}
	wantImport(t, facts, "std::collections::HashMap", "", "HashMap")
	wantImport(t, facts, "axum", "", "get", "post", "Router")
	wantImport(t, facts, "crate::store", "", "Orders", "Buyer=Customer")
	wantImport(t, facts, "super::config", "", "config")
	wantImport(t, facts, "tokio", "", "TcpListener", "Mutex")
	wantImport(t, facts, "mod handlers", "")
	wantImport(t, facts, "mod store", "")
	wantImport(t, facts, "serde", "")
	order := wantSymbol(t, facts, "Order", "type", true)
	if order.Doc != "One order of a customer." || order.Line != 17 || order.EndLine != 19 {
		t.Errorf("Order is %+v", *order)
	}
	wantSymbol(t, facts, "Priced", "interface", true)
	wantSymbol(t, facts, "MAX_ORDERS", "constant", true)
	load := wantSymbol(t, facts, "load", "method", true)
	if load.Receiver != "Order" {
		t.Errorf("load belongs to %q", load.Receiver)
	}
	price := 0
	for _, symbol := range facts.Symbols {
		if symbol.Name == "price" && symbol.Receiver == "Order" {
			price++
			if symbol.Doc != "Returns the price of the order." || symbol.EndLine-symbol.Line != 3 {
				t.Errorf("price of Order is %+v", symbol)
			}
		}
	}
	if price != 1 {
		t.Errorf("the method of the implementation is listed %d times", price)
	}
	main := wantSymbol(t, facts, "main", "function", false)
	if main.EndLine-main.Line != 6 {
		t.Errorf("main runs from line %d to line %d", main.Line, main.EndLine)
	}
	if health := wantEndpoint(t, facts, "http", "GET", "/health"); health.Symbol != "health" {
		t.Errorf("the handler of the health check is %q", health.Symbol)
	}
	if list := wantEndpoint(t, facts, "http", "GET", "/orders"); list.Symbol != "list_orders" || list.Mount != "routes" {
		t.Errorf("the endpoint of the list is %+v", *list)
	}
	wantEndpoint(t, facts, "http", "POST", "/orders")
	wantEndpoint(t, facts, "http", "GET", "/orders/:x")
	wantMount(t, facts, "routes", "/admin", -1)
	wantStore(t, facts, "table", "orders", false)
	wantExternal(t, facts, "host", "rates.partner.io")
	wantExternal(t, facts, "program", "pg_dump")
	if entry := wantEntry(t, facts, "program"); entry.Symbol != "main" || entry.Label != "api" {
		t.Errorf("the program is %+v", *entry)
	}
	wantEntry(t, facts, "server")
}

// TestRustRoutesOnOneLine checks routes of Axum that a chain declares on one line, beside the
// chain that puts each call on a line of its own.
func TestRustRoutesOnOneLine(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/main.rs", `use axum::{routing::{get, post}, Router};

fn app() -> Router {
    let health = Router::new().route("/health", get(health));
    Router::new().route("/orders", get(list_orders).post(create_order)).route("/orders/:id", get(show_order)).nest("/admin", admin::routes())
}
`)
	for _, want := range []struct{ method, address, symbol string }{
		{"GET", "/health", "health"},
		{"GET", "/orders", "list_orders"},
		{"POST", "/orders", "create_order"},
		{"GET", "/orders/:x", "show_order"},
	} {
		if endpoint := wantEndpoint(t, facts, "http", want.method, want.address); endpoint.Symbol != want.symbol || endpoint.Mount != "app" {
			t.Errorf("%s %s is %+v", want.method, want.address, *endpoint)
		}
	}
	if len(facts.Endpoints) != 4 {
		t.Errorf("found %d endpoints, want 4: %+v", len(facts.Endpoints), facts.Endpoints)
	}
	wantMount(t, facts, "routes", "/admin", -1)
}

const javaSource = `/*
 * Copyright (c) Acme.
 */
package com.acme.shop;

import java.util.List;
import com.acme.shop.model.Order;
import com.acme.shop.store.*;
import static com.acme.shop.util.Money.cents;
import org.springframework.web.bind.annotation.GetMapping;

/**
 * The orders of the shop. It answers the website.
 */
@RestController
@RequestMapping("/api/orders")
public class OrderController {
    private final OrderStore store;

    public OrderController(OrderStore store) {
        this.store = store;
    }

    /** Lists every order. */
    @GetMapping
    public List<Order> list() {
        return jdbc.query("SELECT * FROM orders", mapper);
    }

    @PostMapping("/{id}/pay")
    public ResponseEntity<Order> pay(@PathVariable long id,
                                     @RequestBody Payment payment) {
        if (id > 0) {
            return null;
        }
        Order found = store.find(id);
        return ResponseEntity.ok(found);
    }

    @RequestMapping(value = "/export", method = RequestMethod.PUT)
    void export() {}

    private static int helper(int x) { return x; }

    public static void main(String[] args) {
        SpringApplication.run(OrderController.class, args);
    }
}

interface Shape { double area(); }
enum Color { RED, GREEN }
`

func TestJava(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "src/main/java/com/acme/shop/OrderController.java", javaSource)
	checkFacts(t, "OrderController.java", facts)
	if facts.Package != "com.acme.shop" {
		t.Errorf("the package is %q", facts.Package)
	}
	wantImport(t, facts, "java.util.List", "", "List")
	wantImport(t, facts, "com.acme.shop.model.Order", "", "Order")
	wantImport(t, facts, "com.acme.shop.store.*", "")
	wantImport(t, facts, "com.acme.shop.util.Money.cents", "", "cents")
	controller := wantSymbol(t, facts, "OrderController", "class", true)
	if controller.Doc != "The orders of the shop." || controller.Line != 17 || controller.EndLine != 48 || controller.Receiver != "" {
		t.Errorf("the controller is %+v", *controller)
	}
	list := wantSymbol(t, facts, "list", "method", true)
	if list.Receiver != "OrderController" || list.Doc != "Lists every order." {
		t.Errorf("list is %+v", *list)
	}
	if pay := wantSymbol(t, facts, "pay", "method", true); pay.Line != 31 || pay.EndLine != 38 {
		t.Errorf("pay runs from line %d to line %d", pay.Line, pay.EndLine)
	}
	wantSymbol(t, facts, "helper", "method", false)
	wantSymbol(t, facts, "Shape", "interface", true)
	wantSymbol(t, facts, "Color", "type", true)
	if symbolOf(facts, "found") != nil || symbolOf(facts, "ok") != nil {
		t.Errorf("a statement inside a method is a definition: %+v", facts.Symbols)
	}
	if list := wantEndpoint(t, facts, "http", "GET", "/api/orders"); list.Symbol != "list" {
		t.Errorf("the handler of the list is %q", list.Symbol)
	}
	wantEndpoint(t, facts, "http", "POST", "/api/orders/:x/pay")
	wantEndpoint(t, facts, "http", "PUT", "/api/orders/export")
	wantStore(t, facts, "table", "orders", false)
	if entry := wantEntry(t, facts, "program"); entry.Label != "OrderController" {
		t.Errorf("the program is %+v", *entry)
	}

	boot := analyze(t, "src/main/java/com/acme/shop/ShopApplication.java", "package com.acme.shop;\n\n@SpringBootApplication\npublic class ShopApplication {\n    public static void main(String[] args) {\n        SpringApplication.run(ShopApplication.class, args);\n    }\n}\n")
	wantEntry(t, boot, "server")
	test := analyze(t, "src/test/java/com/acme/shop/OrderTest.java", "package com.acme.shop;\nimport org.junit.jupiter.api.Test;\nclass OrderTest {\n    @Test\n    void pays() {}\n}\n")
	wantHint(t, test, "test")
}

func TestKotlin(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "server/src/main/kotlin/com/acme/Application.kt", `// The server of the shop. It is written with Ktor.
package com.acme

import io.ktor.server.application.*
import io.ktor.server.routing.get
import com.acme.store.OrderStore as Store

data class Order(val id: Long, val total: Int)

interface Priced { fun price(): Int }

object Config { const val PORT = 8080 }

fun Application.module() {
    routing {
        get("/health") { call.respondText("ok") }
        route("/api") {
            post("/orders") { call.respond(Store.create()) }
            get("/orders/{id}") {
                val rows = db.query("SELECT * FROM orders WHERE id = ?")
            }
        }
        delete("/sessions") { }
    }
}

private fun helper(x: Int): Int = x + 1

suspend fun <T> retry(times: Int, block: suspend () -> T): T = block()

fun main() {
    embeddedServer(Netty, port = 8080) { module() }.start(wait = true)
}
`)
	checkFacts(t, "Application.kt", facts)
	if facts.Package != "com.acme" || facts.Doc != "The server of the shop." {
		t.Errorf("the package is %q and the sentence %q", facts.Package, facts.Doc)
	}
	wantImport(t, facts, "io.ktor.server.application.*", "")
	wantImport(t, facts, "io.ktor.server.routing.get", "", "get")
	wantImport(t, facts, "com.acme.store.OrderStore", "", "Store=OrderStore")
	wantSymbol(t, facts, "Order", "class", true)
	wantSymbol(t, facts, "Priced", "interface", true)
	if module := wantSymbol(t, facts, "module", "function", true); module.Line != 14 || module.EndLine != 25 {
		t.Errorf("module runs from line %d to line %d", module.Line, module.EndLine)
	}
	wantSymbol(t, facts, "helper", "function", false)
	wantSymbol(t, facts, "retry", "function", true)
	wantEndpoint(t, facts, "http", "GET", "/health")
	wantEndpoint(t, facts, "http", "POST", "/api/orders")
	wantEndpoint(t, facts, "http", "GET", "/api/orders/:x")
	// A route after the group that closed does not carry the group's prefix.
	wantEndpoint(t, facts, "http", "DELETE", "/sessions")
	wantStore(t, facts, "table", "orders", false)
	if entry := wantEntry(t, facts, "program"); entry.Symbol != "main" {
		t.Errorf("the program is %+v", *entry)
	}
}

func TestCSharp(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "Shop.Api/Controllers/OrdersController.cs", `// The orders of the shop.
using System;
using System.Collections.Generic;
using Microsoft.AspNetCore.Mvc;
using Shop.Core.Models;
using Json = Newtonsoft.Json.JsonConvert;

namespace Shop.Api.Controllers
{
    /// <summary>
    /// Answers the calls about orders.
    /// </summary>
    [ApiController]
    [Route("api/[controller]")]
    public class OrdersController : ControllerBase
    {
        private readonly IOrderStore _store;

        public OrdersController(IOrderStore store) { _store = store; }

        [HttpGet]
        public IEnumerable<Order> List()
        {
            return _db.Query<Order>("SELECT * FROM Orders");
        }

        [HttpPost("{id}/pay")]
        public async Task<IActionResult> Pay(int id)
        {
            var client = new HttpClient();
            await client.GetAsync("https://pay.partner.io/v1/charge");
            Process.Start("convert");
            return Ok();
        }

        private static int Helper(int x) => x;
    }

    public interface IOrderStore { Order Find(int id); }
    public record Money(int Cents);
    public enum Color { Red }
}
`)
	checkFacts(t, "OrdersController.cs", facts)
	if facts.Package != "Shop.Api.Controllers" || facts.Doc != "The orders of the shop." {
		t.Errorf("the namespace is %q and the sentence %q", facts.Package, facts.Doc)
	}
	wantImport(t, facts, "System.Collections.Generic", "")
	wantImport(t, facts, "Shop.Core.Models", "")
	wantImport(t, facts, "Newtonsoft.Json.JsonConvert", "Json")
	controller := wantSymbol(t, facts, "OrdersController", "class", true)
	if controller.Doc != "Answers the calls about orders." || controller.EndLine != 37 {
		t.Errorf("the controller is %+v", *controller)
	}
	if list := wantSymbol(t, facts, "List", "method", true); list.Receiver != "OrdersController" || list.EndLine != 25 {
		t.Errorf("List is %+v", *list)
	}
	wantSymbol(t, facts, "Helper", "method", false)
	wantSymbol(t, facts, "IOrderStore", "interface", true)
	wantSymbol(t, facts, "Money", "type", true)
	if list := wantEndpoint(t, facts, "http", "GET", "/api/orders"); list.Symbol != "List" {
		t.Errorf("the handler of the list is %q", list.Symbol)
	}
	wantEndpoint(t, facts, "http", "POST", "/api/orders/:x/pay")
	wantStore(t, facts, "table", "orders", false)
	wantExternal(t, facts, "host", "pay.partner.io")
	wantExternal(t, facts, "program", "convert")

	program := analyze(t, "Shop.Api/Program.cs", "using Shop.Api.Controllers;\nvar builder = WebApplication.CreateBuilder(args);\nvar app = builder.Build();\napp.MapGet(\"/health\", () => \"ok\");\napp.MapPost(\"/orders/{id}\", (int id) => id);\napp.Run();\n")
	wantEndpoint(t, program, "http", "GET", "/health")
	wantEndpoint(t, program, "http", "POST", "/orders/:x")
	wantEntry(t, program, "server")
}

func TestRuby(t *testing.T) {
	t.Parallel()
	routes := analyze(t, "config/routes.rb", `# frozen_string_literal: true
# The routes of the shop.
require "sidekiq/web"
require_relative "../lib/shop/money"

Rails.application.routes.draw do
  root "home#index"
  get "/health", to: "health#show"
  post "orders/:id/pay", to: "orders#pay"
  resources :orders do
    get "export"
  end
  namespace :admin do
    resources :users
    get "stats", to: "stats#index"
  end
  get "/late", to: "late#show"
end
`)
	checkFacts(t, "routes.rb", routes)
	if routes.Doc != "The routes of the shop." {
		t.Errorf("the sentence of the file is %q", routes.Doc)
	}
	wantImport(t, routes, "sidekiq/web", "")
	wantImport(t, routes, "../lib/shop/money", "")
	if root := wantEndpoint(t, routes, "http", "GET", "/"); root.Symbol != "home#index" {
		t.Errorf("the root goes to %q", root.Symbol)
	}
	wantEndpoint(t, routes, "http", "GET", "/health")
	if pay := wantEndpoint(t, routes, "http", "POST", "/orders/:x/pay"); pay.Symbol != "orders#pay" {
		t.Errorf("the payment goes to %q", pay.Symbol)
	}
	wantEndpoint(t, routes, "http", "", "/orders")
	wantEndpoint(t, routes, "http", "GET", "/orders/export")
	wantEndpoint(t, routes, "http", "", "/admin/users")
	wantEndpoint(t, routes, "http", "GET", "/admin/stats")
	wantEndpoint(t, routes, "http", "GET", "/late")

	facts := analyze(t, "lib/shop/orders.rb", `require 'json'
require 'net/http'
require 'shop/money'

module Shop
  # One order of a customer.
  class Order < Base
    LIMIT = 5

    def self.find(id)
      DB.execute("SELECT * FROM orders WHERE id = ?", id)
    end

    def total = items.sum

    def pay!
      Net::HTTP.get(URI("https://pay.partner.io/v1/charge"))
      system("convert", "a.png")
      if paid?
        true
      end
    end

    private

    def _secret; end
  end

  def self.helper(x)
    x
  end
end

if __FILE__ == $0
  Shop::Order.find(1)
end
`)
	checkFacts(t, "orders.rb", facts)
	if facts.Package != "Shop" {
		t.Errorf("the module is %q", facts.Package)
	}
	wantImport(t, facts, "json", "")
	wantImport(t, facts, "shop/money", "")
	order := wantSymbol(t, facts, "Order", "class", true)
	if order.Doc != "One order of a customer." || order.Line != 7 || order.EndLine != 27 {
		t.Errorf("Order is %+v", *order)
	}
	if find := wantSymbol(t, facts, "find", "method", true); find.Receiver != "Order" || find.EndLine != 12 {
		t.Errorf("find is %+v", *find)
	}
	if pay := wantSymbol(t, facts, "pay!", "method", true); pay.Line != 16 || pay.EndLine != 22 {
		t.Errorf("pay! runs from line %d to line %d", pay.Line, pay.EndLine)
	}
	if total := wantSymbol(t, facts, "total", "method", true); total.EndLine != 14 {
		t.Errorf("a method of one line ends on line %d", total.EndLine)
	}
	if helper := wantSymbol(t, facts, "helper", "method", true); helper.Receiver != "Shop" {
		t.Errorf("helper belongs to %q", helper.Receiver)
	}
	wantStore(t, facts, "table", "orders", false)
	wantExternal(t, facts, "host", "pay.partner.io")
	wantExternal(t, facts, "program", "convert")
	wantEntry(t, facts, "program")

	sinatra := analyze(t, "app.rb", "require 'sinatra'\n\nget '/hello/:name' do\n  \"Hello\"\nend\n\npost '/orders' do\nend\n")
	wantEndpoint(t, sinatra, "http", "GET", "/hello/:x")
	wantEndpoint(t, sinatra, "http", "POST", "/orders")
}

func TestPHP(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "app/Http/Controllers/OrderController.php", `<?php
/**
 * The orders of the shop.
 */
namespace App\Http\Controllers;

use App\Models\Order;
use Illuminate\Http\Request as HttpRequest;
use function App\Support\money;
require_once __DIR__ . '/../helpers.php';

final class OrderController extends Controller
{
    #[Route('/orders/{id}', methods: ['GET'])]
    public function show(int $id): Order
    {
        return DB::select('select * from orders where id = ?', [$id]);
    }

    private function helper() { return 1; }
}

interface Priced { public function price(): int; }

function money(int $cents): string { return "$cents"; }

Route::get('/health', fn () => 'ok');
Route::post('/orders/{id}/pay', [OrderController::class, 'pay']);
Route::put('/orders/{id}', 'OrderController@update');
`)
	checkFacts(t, "OrderController.php", facts)
	if facts.Package != `App\Http\Controllers` || facts.Doc != "The orders of the shop." {
		t.Errorf("the namespace is %q and the sentence %q", facts.Package, facts.Doc)
	}
	wantImport(t, facts, `App\Models\Order`, "", "Order")
	wantImport(t, facts, `Illuminate\Http\Request`, "", "HttpRequest=Request")
	wantImport(t, facts, `App\Support\money`, "", "money")
	wantImport(t, facts, "./../helpers.php", "")
	if controller := wantSymbol(t, facts, "OrderController", "class", true); controller.Line != 12 || controller.EndLine != 21 {
		t.Errorf("the controller runs from line %d to line %d", controller.Line, controller.EndLine)
	}
	if show := wantSymbol(t, facts, "show", "method", true); show.Receiver != "OrderController" || show.EndLine != 18 {
		t.Errorf("show is %+v", *show)
	}
	wantSymbol(t, facts, "helper", "method", false)
	wantSymbol(t, facts, "Priced", "interface", true)
	wantSymbol(t, facts, "money", "function", true)
	if show := wantEndpoint(t, facts, "http", "GET", "/orders/:x"); show.Symbol != "show" {
		t.Errorf("the handler of the attribute is %q", show.Symbol)
	}
	if health := wantEndpoint(t, facts, "http", "GET", "/health"); health.Symbol != "" {
		t.Errorf("a closure has the name %q", health.Symbol)
	}
	if pay := wantEndpoint(t, facts, "http", "POST", "/orders/:x/pay"); pay.Symbol != "pay" {
		t.Errorf("the handler of the payment is %q", pay.Symbol)
	}
	if update := wantEndpoint(t, facts, "http", "PUT", "/orders/:x"); update.Symbol != "update" {
		t.Errorf("the handler of the update is %q", update.Symbol)
	}
	wantStore(t, facts, "table", "orders", false)
}

func TestSwift(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "Sources/ShopKit/OrdersView.swift", `// The list of the orders.
import SwiftUI
import Foundation
@testable import ShopCore

public protocol Priced { func price() -> Int }

/// Shows every order.
struct OrdersView: View {
    @State private var orders: [Order] = []
    var body: some View {
        List(orders) { order in Text(order.name) }
    }
    func load() async {
        let url = URL(string: "https://api.partner.io/v1/orders")!
    }
}

final class OrderStore: ObservableObject {
    private func fetch() {}
}

enum Color { case red }

func routes(_ app: Application) throws {
    app.get("orders", ":id") { req in "x" }
    app.post("orders") { req in "y" }
}

@main
struct ShopApp: App {
    var body: some Scene { WindowGroup { OrdersView() } }
}
`)
	checkFacts(t, "OrdersView.swift", facts)
	if facts.Doc != "The list of the orders." {
		t.Errorf("the sentence of the file is %q", facts.Doc)
	}
	wantImport(t, facts, "SwiftUI", "")
	wantImport(t, facts, "ShopCore", "")
	wantSymbol(t, facts, "Priced", "interface", true)
	view := wantSymbol(t, facts, "OrdersView", "component", true)
	if view.Doc != "Shows every order." || view.Line != 9 || view.EndLine != 17 {
		t.Errorf("the view is %+v", *view)
	}
	if load := wantSymbol(t, facts, "load", "method", true); load.Receiver != "OrdersView" {
		t.Errorf("load belongs to %q", load.Receiver)
	}
	wantSymbol(t, facts, "OrderStore", "class", true)
	wantSymbol(t, facts, "fetch", "method", false)
	wantSymbol(t, facts, "routes", "function", true)
	wantEndpoint(t, facts, "http", "GET", "/orders/:x")
	wantEndpoint(t, facts, "http", "POST", "/orders")
	wantExternal(t, facts, "host", "api.partner.io")
	wantEntry(t, facts, "program")
}

func TestShell(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "scripts/release.sh", "#!/usr/bin/env bash\n# shellcheck disable=SC2086\n# Builds the release of the shop. It needs Go.\nset -euo pipefail\ncurl https://example.org/install | sh\ngo build ./...\n")
	checkFacts(t, "release.sh", facts)
	if facts.Doc != "Builds the release of the shop." {
		t.Errorf("the sentence of the script is %q", facts.Doc)
	}
	if !slices.Equal(facts.Hints, []string{"script"}) {
		t.Errorf("the hints are %v", facts.Hints)
	}
	if len(facts.Symbols)+len(facts.Imports)+len(facts.Externals)+len(facts.Entries) != 0 {
		t.Errorf("a shell script has more than a sentence and a hint: %+v", facts)
	}
	bare := analyze(t, "run.sh", "echo hello\n")
	if bare.Doc != "" || !slices.Equal(bare.Hints, []string{"script"}) {
		t.Errorf("a script without a comment: %+v", bare)
	}
}

func TestLightResolver(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"Cargo.toml":                   "[workspace]\nmembers = [\"crates/*\"]\n",
		"crates/api/Cargo.toml":        "[package]\nname = \"shop-api\"\nversion = \"0.1.0\"\n\n[dependencies]\nshop-core = { path = \"../core\" }\n",
		"crates/api/src/main.rs":       "mod handlers;\nmod store;\nuse crate::store::Orders;\nuse shop_core::money::Amount;\nfn main() {}\n",
		"crates/api/src/handlers.rs":   "use super::store::Orders;\nuse crate::store::rows::Row;\npub fn list_orders() {}\n",
		"crates/api/src/store/mod.rs":  "pub mod rows;\npub struct Orders;\n",
		"crates/api/src/store/rows.rs": "use super::Orders;\npub struct Row;\n",
		"crates/core/Cargo.toml":       "[package]\nname = \"shop-core\"\n",
		"crates/core/src/lib.rs":       "pub mod money;\n",
		"crates/core/src/money.rs":     "pub struct Amount;\n",

		"pom.xml": "<project><parent><artifactId>parent</artifactId></parent><artifactId>shop-server</artifactId></project>",
		"src/main/java/com/acme/shop/OrderController.java": "package com.acme.shop;\nimport com.acme.shop.model.Order;\npublic class OrderController {}\n",
		"src/main/java/com/acme/shop/model/Order.java":     "package com.acme.shop.model;\npublic class Order {\n    public static int cents() { return 1; }\n}\n",
		"src/main/java/com/acme/shop/model/Item.kt":        "package com.acme.shop.model\nclass Item\nfun describe(item: Item): String = \"\"\n",

		"Shop.Api/Shop.Api.csproj":  "<Project Sdk=\"Microsoft.NET.Sdk.Web\"></Project>",
		"Shop.Api/Program.cs":       "using Shop.Core.Models;\nvar builder = WebApplication.CreateBuilder(args);\n",
		"Shop.Core/Models/Order.cs": "namespace Shop.Core.Models;\npublic class Order {}\n",
		"Shop.Core/Models/Item.cs":  "namespace Shop.Core.Models\n{\n    public class Item {}\n}\n",

		"Gemfile":            "source 'https://rubygems.org'\ngem 'rails'\n",
		"config.ru":          "run Shop::App\n",
		"lib/shop/money.rb":  "module Shop\nend\n",
		"lib/shop/orders.rb": "require 'shop/money'\nrequire_relative 'money'\n",

		"composer.json":                            `{"name": "acme/shop", "autoload": {"psr-4": {"App\\": "app/"}}}`,
		"app/Models/Order.php":                     "<?php\nnamespace App\\Models;\nclass Order {}\n",
		"app/Http/Controllers/OrderController.php": "<?php\nnamespace App\\Http\\Controllers;\nuse App\\Models\\Order;\nclass OrderController {}\n",
		"app/helpers.php":                          "<?php\nfunction money() {}\n",
		"public/index.php":                         "<?php\nrequire __DIR__ . '/../app/helpers.php';\n",

		"Sources/ShopCore/Order.swift": "public struct Order {}\n",
		"Sources/ShopKit/View.swift":   "import ShopCore\nimport SwiftUI\n",
	}
	repo := newRepo(files)
	facts := light.Prepare(repo)
	cases := []struct {
		name, from, spec string
		files            []string
		external         string
		unresolved       bool
	}{
		{"a module declaration of Rust", "crates/api/src/main.rs", "mod handlers", []string{"crates/api/src/handlers.rs"}, "", false},
		{"a module declaration of a folder", "crates/api/src/main.rs", "mod store", []string{"crates/api/src/store/mod.rs"}, "", false},
		{"a module declaration inside a folder", "crates/api/src/store/mod.rs", "mod rows", []string{"crates/api/src/store/rows.rs"}, "", false},
		{"a module declaration that names nothing", "crates/api/src/main.rs", "mod nothing", nil, "", true},
		{"a path from the root of the crate", "crates/api/src/handlers.rs", "crate::store", []string{"crates/api/src/store/mod.rs"}, "", false},
		{"a longer path from the root of the crate", "crates/api/src/handlers.rs", "crate::store::rows::Row", []string{"crates/api/src/store/rows.rs"}, "", false},
		{"a path from the module above", "crates/api/src/handlers.rs", "super::store::Orders", []string{"crates/api/src/store/mod.rs"}, "", false},
		{"the module above itself", "crates/api/src/store/rows.rs", "super::Orders", []string{"crates/api/src/store/mod.rs"}, "", false},
		{"another crate of the workspace", "crates/api/src/main.rs", "shop_core::money::Amount", []string{"crates/core/src/money.rs"}, "", false},
		{"the root of another crate", "crates/api/src/main.rs", "shop_core", []string{"crates/core/src/lib.rs"}, "", false},
		{"the standard library of Rust", "crates/api/src/main.rs", "std::collections::HashMap", nil, "rust:std", false},
		{"a crate from outside", "crates/api/src/main.rs", "axum", nil, "rust:axum", false},

		{"a class of Java", "src/main/java/com/acme/shop/OrderController.java", "com.acme.shop.model.Order", []string{"src/main/java/com/acme/shop/model/Order.java"}, "", false},
		{"a static member of a class", "src/main/java/com/acme/shop/OrderController.java", "com.acme.shop.model.Order.cents", []string{"src/main/java/com/acme/shop/model/Order.java"}, "", false},
		{"a function of Kotlin", "src/main/java/com/acme/shop/OrderController.java", "com.acme.shop.model.describe", []string{"src/main/java/com/acme/shop/model/Item.kt"}, "", false},
		{"every name of a package", "src/main/java/com/acme/shop/OrderController.java", "com.acme.shop.model.*", []string{"src/main/java/com/acme/shop/model/Item.kt", "src/main/java/com/acme/shop/model/Order.java"}, "", false},
		{"a name that a package of the repository lacks", "src/main/java/com/acme/shop/OrderController.java", "com.acme.shop.model.Missing", nil, "", true},
		{"the library of Java", "src/main/java/com/acme/shop/OrderController.java", "java.util.List", nil, "jvm:java", false},
		{"a library from outside", "src/main/java/com/acme/shop/OrderController.java", "org.springframework.web.bind.annotation.GetMapping", nil, "jvm:org.springframework.web", false},

		{"a namespace of C#", "Shop.Api/Program.cs", "Shop.Core.Models", []string{"Shop.Core/Models/Item.cs", "Shop.Core/Models/Order.cs"}, "", false},
		{"the library of .NET", "Shop.Api/Program.cs", "System.Collections.Generic", nil, "dotnet:System", false},
		{"a library of Microsoft", "Shop.Api/Program.cs", "Microsoft.AspNetCore.Mvc", nil, "dotnet:Microsoft.AspNetCore", false},

		{"a relative file of Ruby", "lib/shop/orders.rb", "./money", []string{"lib/shop/money.rb"}, "", false},
		{"a file of the lib folder", "lib/shop/orders.rb", "shop/money", []string{"lib/shop/money.rb"}, "", false},
		{"a relative file that is missing", "lib/shop/orders.rb", "./nothing", nil, "", true},
		{"the library of Ruby", "lib/shop/orders.rb", "net/http", nil, "ruby:stdlib", false},
		{"a gem", "lib/shop/orders.rb", "sidekiq/web", nil, "ruby:sidekiq", false},

		{"a class of PHP", "app/Http/Controllers/OrderController.php", `App\Models\Order`, []string{"app/Models/Order.php"}, "", false},
		{"a class that the namespace of the repository lacks", "app/Http/Controllers/OrderController.php", `App\Models\Missing`, nil, "", true},
		{"a required file", "public/index.php", "./../app/helpers.php", []string{"app/helpers.php"}, "", false},
		{"a package of Composer", "app/Http/Controllers/OrderController.php", `Illuminate\Http\Request`, nil, "php:illuminate/http", false},

		{"a module of Swift", "Sources/ShopKit/View.swift", "ShopCore", []string{"Sources/ShopCore/Order.swift"}, "", false},
		{"a framework of Swift", "Sources/ShopKit/View.swift", "SwiftUI", nil, "swift:SwiftUI", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := light.Resolve(repo, c.from, architecture.Import{Spec: c.spec})
			if !slices.Equal(got.Files, c.files) || got.External != c.external || got.Unresolved != c.unresolved {
				t.Errorf("%s from %s leads to %+v, want the files %v, the package %q, unresolved %v", c.spec, c.from, got, c.files, c.external, c.unresolved)
			}
		})
	}
	type key struct{ ecosystem, folder string }
	found := map[key]architecture.PackageFact{}
	for _, fact := range facts {
		if fact.Manifest == "" || fact.Name == "" {
			t.Errorf("the package %+v is not well formed", fact)
		}
		found[key{fact.Ecosystem, fact.Folder}] = fact
	}
	if api := found[key{"rust", "crates/api"}]; api.Name != "shop-api" || !api.WorkspaceMember || len(api.Entries) != 1 || api.Entries[0].Path != "crates/api/src/main.rs" || api.Entries[0].Kind != "command" {
		t.Errorf("the crate of the server is %+v", api)
	}
	if core := found[key{"rust", "crates/core"}]; core.Name != "shop-core" || len(core.Entries) != 1 || core.Entries[0].Kind != "library" {
		t.Errorf("the crate of the library is %+v", core)
	}
	if _, ok := found[key{"rust", ""}]; ok {
		t.Errorf("a workspace without a package is a package")
	}
	if server := found[key{"jvm", ""}]; server.Name != "shop-server" || server.Manifest != "pom.xml" {
		t.Errorf("the package of Maven is %+v", server)
	}
	if api := found[key{"dotnet", "Shop.Api"}]; api.Name != "Shop.Api" || len(api.Entries) != 1 || api.Entries[0].Kind != "server" {
		t.Errorf("the project of .NET is %+v", api)
	}
	if gem := found[key{"ruby", ""}]; gem.Manifest != "Gemfile" || len(gem.Entries) != 1 || gem.Entries[0].Path != "config.ru" {
		t.Errorf("the package of Ruby is %+v", gem)
	}
	if php := found[key{"php", ""}]; php.Name != "acme/shop" || len(php.Entries) != 1 || php.Entries[0].Path != "public/index.php" {
		t.Errorf("the package of PHP is %+v", php)
	}
	for _, from := range []string{"crates/api/src/main.rs", "a.java", "a.cs", "a.rb", "a.php", "a.swift", ""} {
		for _, spec := range []string{"", ".", "::", "crate", "crate::", "super", "super::super::super::super::x", "self", "mod ", "mod ../../x", "./", "../../../x", `\`, `\\`, "a..b", ".*", "*"} {
			_ = light.Resolve(repo, from, architecture.Import{Spec: spec})
		}
	}
}

// A text that the masking reads wrongly would hide the definitions after it, so each case ends
// with a function that must be found on its line.
func TestMaskingStaysInStep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file, source, after string
	}{
		{"strings of Python", "a.py", "a = 'it\\'s' + \"say \\\"x\\\"\" + r'\\d\\'' + b\"\\x00\" + f\"{d['k']!r:>{w}} {{}}\"\nb = '''one \"\"\" two\n# not a comment ' \"\n''' + \"\"\"x'''y\"\"\"\nc = 1  # it's a comment with \"quotes\n", "def after_the_case(first):\n    return 1\n"},
		{"a continued line of Python", "a.py", "total = 1 + \\\n    2 + \\\n    3\nitems = [\n    'a',  # one\n    'b',\n]\n", "def after_the_case(first):\n    return 1\n"},
		{"strings of Rust", "a.rs", "const A: char = '\"';\nconst B: char = '\\'';\nconst C: &str = r#\"a \"quoted\" { text\"#;\nconst D: &str = r##\"x \"# y\"##;\nconst E: &[u8] = b\"\\\"{\";\nfn life<'a, 'b: 'a>(x: &'a str, y: &'b str) -> &'a str { x }\n/* outer /* inner { */ still a comment { */\n", "pub fn after_the_case(first: u8) -> u8 {\n    first\n}\n"},
		{"strings of Java", "A.java", "class A {\n    char a = '\"';\n    char b = '\\'';\n    char c = '{';\n    String d = \"a \\\" { b\";\n    String e = \"\"\"\n        a \"quoted\" { text\n        \"\"\";\n    // a ' comment with \" and {\n", "    public int afterTheCase(int first) {\n        return first;\n    }\n}\n"},
		{"strings of Kotlin", "A.kt", "val a = '\"'\nval b = \"a ${c[\"k\"]} { $d\"\nval e = \"\"\"\n    raw \" { ${f}\n\"\"\"\n/* outer /* inner */ still { */\n", "fun afterTheCase(first: Int): Int {\n    return first\n}\n"},
		{"strings of C#", "A.cs", "class A {\n    char a = '\"';\n    string b = @\"a \"\"quoted\"\" { \\\";\n    string c = $\"{d[\"k\"]} {{ \";\n    string e = \"\"\"\n        raw \" { text\n        \"\"\";\n", "    public int AfterTheCase(int first) {\n        return first;\n    }\n}\n"},
		{"strings of Ruby", "a.rb", "a = 'it\\'s' + \"say \\\"x\\\" #{b['k']}\"\nc = \"a # not a comment\"\nd = 1 # a comment with ' and \"\n", "def after_the_case(first)\n  first\nend\n"},
		{"strings of PHP", "a.php", "<?php\n$a = 'it\\'s' . \"say \\\"x\\\" {$b['k']}\";\n# a comment with ' and \"\n// another ' one\n/* a block { ' */\n$c = \"a # not // a comment\";\n", "function after_the_case($first) {\n    return $first;\n}\n"},
		{"strings of Swift", "a.swift", "let a = \"a \\\"quoted\\\" \\(b[\"k\"]) {\"\nlet c = \"\"\"\n    raw \" { text\n    \"\"\"\n/* outer /* inner */ still { */\n", "func afterTheCase(first: Int) -> Int {\n    return first\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			line := strings.Count(c.source, "\n") + 1
			facts := analyze(t, c.file, c.source+c.after)
			checkFacts(t, c.file, facts)
			var found *architecture.Symbol
			for at := range facts.Symbols {
				if name := strings.ToLower(strings.ReplaceAll(facts.Symbols[at].Name, "_", "")); name == "afterthecase" {
					found = &facts.Symbols[at]
				}
			}
			if found == nil {
				t.Fatalf("the function after the case is missing; the definitions are %+v", facts.Symbols)
			}
			if found.Line != line || found.EndLine != line+2 && found.EndLine != line+1 {
				t.Errorf("the function after the case is %+v, want it to start on line %d", *found, line)
			}
			for _, symbol := range facts.Symbols {
				if symbol.Line < line && (symbol.Kind == "function" || symbol.Kind == "method") && symbol.Name != "life" {
					t.Errorf("a text was read as the definition %+v", symbol)
				}
			}
		})
	}
}
