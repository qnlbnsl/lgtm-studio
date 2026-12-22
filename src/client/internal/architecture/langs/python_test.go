package langs

import (
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

const pythonService = `#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
The orders service. It answers the website.

More text here.
"""
from __future__ import annotations

import os, sys
import numpy as np
from typing import Optional
from fastapi import FastAPI, APIRouter
from flask import Flask, Blueprint
from . import models
from .db import session, engine as db_engine
from ..shared.util import (
    slugify,
    now,
)
from app.api.schemas import *
import httpx
import requests
import subprocess

app = FastAPI()
router = APIRouter(prefix="/v1")
flask_app = Flask(__name__)
bp = Blueprint("admin", __name__, url_prefix="/admin")
BASE_URL = "https://api.partner.io/v2"
MAX_ITEMS = 50


class Order(models.Base):
    """One order of a customer."""

    table = "orders"

    def total(self) -> int:
        """Return the total in cents."""
        return np.sum(self.items)

    async def save(self):
        session.execute("INSERT INTO orders (id) VALUES (:id)", {"id": self.id})

    @staticmethod
    def find(order_id: str) -> Optional["Order"]:
        return session.execute(
            """
            SELECT o.id, c.name
            FROM orders o JOIN customers c ON c.id = o.customer
            WHERE o.id = :id
            """
        )


@app.get("/orders/{order_id}")
async def read_order(order_id: str):
    """Read one order."""
    return Order.find(order_id)


@router.post("/orders", status_code=201)
def create_order(body: dict):
    response = httpx.post(f"{BASE_URL}/charges", json=body)
    requests.get("https://hooks.chat.example.net/notify/" + slugify(body["name"]))
    with httpx.Client() as client:
        client.delete(f"/internal/cache/{body['id']}")
    subprocess.run(["convert", "a.png", "b.jpg"])
    os.system("pg_dump shop")
    return now()


@flask_app.route("/legacy/<int:item_id>", methods=["GET", "POST"])
def legacy(item_id):
    return ""


@bp.route("/users")
def users():
    return ""


def _private():
    pass


app.include_router(router, prefix="/api")
flask_app.register_blueprint(bp)

if __name__ == "__main__":
    import uvicorn
    uvicorn.run(app, port=8000)
`

func TestPythonService(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "app/api/main.py", pythonService)
	checkFacts(t, "main.py", facts)
	if facts.Doc != "The orders service." {
		t.Errorf("the sentence of the file is %q", facts.Doc)
	}
	wantImport(t, facts, "__future__", "", "annotations")
	wantImport(t, facts, "os", "os")
	wantImport(t, facts, "sys", "sys")
	wantImport(t, facts, "numpy", "np")
	wantImport(t, facts, "fastapi", "", "FastAPI", "APIRouter")
	wantImport(t, facts, ".", "", "models")
	wantImport(t, facts, ".db", "", "session", "db_engine=engine")
	wantImport(t, facts, "..shared.util", "", "slugify", "now")
	wantImport(t, facts, "app.api.schemas", "", "*")
	wantImport(t, facts, "uvicorn", "uvicorn")
	if got := importOf(facts, "..shared.util"); got != nil && got.Line != 17 {
		t.Errorf("the import over several lines is on line %d, want 17", got.Line)
	}

	order := wantSymbol(t, facts, "Order", "class", true)
	if order.Doc != "One order of a customer." || order.Line != 34 || order.EndLine < 54 {
		t.Errorf("Order is %+v", *order)
	}
	total := wantSymbol(t, facts, "total", "method", true)
	if total.Receiver != "Order" || total.Doc != "Return the total in cents." {
		t.Errorf("total is %+v", *total)
	}
	wantSymbol(t, facts, "save", "method", true)
	wantSymbol(t, facts, "find", "method", true)
	read := wantSymbol(t, facts, "read_order", "function", true)
	if read.Doc != "Read one order." || read.Line != 57 || read.EndLine != 60 {
		t.Errorf("read_order is %+v", *read)
	}
	wantSymbol(t, facts, "_private", "function", false)
	wantSymbol(t, facts, "BASE_URL", "constant", true)

	if read := wantEndpoint(t, facts, "http", "GET", "/orders/:x"); read.Symbol != "read_order" || read.Mount != "" {
		t.Errorf("the endpoint of one order is %+v", *read)
	}
	if create := wantEndpoint(t, facts, "http", "POST", "/v1/orders"); create.Symbol != "create_order" || create.Mount != "router" {
		t.Errorf("the endpoint that creates an order is %+v", *create)
	}
	wantEndpoint(t, facts, "http", "GET", "/legacy/:x")
	wantEndpoint(t, facts, "http", "POST", "/legacy/:x")
	if users := wantEndpoint(t, facts, "http", "GET", "/admin/users"); users.Mount != "bp" {
		t.Errorf("the endpoint of the blueprint is mounted on %q", users.Mount)
	}
	if len(facts.Endpoints) != 5 {
		t.Errorf("found %d endpoints, want 5: %+v", len(facts.Endpoints), facts.Endpoints)
	}
	wantMount(t, facts, "router", "/api", -1)

	if charge := wantCall(t, facts, "http", "POST", "/v2/charges"); charge.Host != "api.partner.io" || charge.Symbol != "create_order" {
		t.Errorf("the call of the charge is %+v", *charge)
	}
	if notify := wantCall(t, facts, "http", "GET", "/notify/:x"); notify.Host != "hooks.chat.example.net" {
		t.Errorf("the call of the notice goes to %q", notify.Host)
	}
	wantCall(t, facts, "http", "DELETE", "/internal/cache/:x")

	wantStore(t, facts, "table", "orders", true)
	wantStore(t, facts, "table", "orders", false)
	wantStore(t, facts, "table", "customers", false)
	wantExternal(t, facts, "host", "api.partner.io")
	wantExternal(t, facts, "program", "convert")
	wantExternal(t, facts, "program", "pg_dump")
	if entry := wantEntry(t, facts, "program"); entry.Line != 91 {
		t.Errorf("the program starts on line %d, want 91", entry.Line)
	}
	wantEntry(t, facts, "server")
	wantHint(t, facts, "script")

	wantUse(t, facts, "total", "numpy", "sum")
	wantUse(t, facts, "save", ".db", "session")
	wantUse(t, facts, "create_order", "..shared.util", "slugify")
	wantUse(t, facts, "create_order", "httpx", "post")
	wantUse(t, facts, "Order", ".", "models")
}

func TestPythonDjangoAndTasks(t *testing.T) {
	t.Parallel()
	facts := analyze(t, "shop/urls.py", `from django.urls import path, re_path, include
from . import views
from celery import shared_task

urlpatterns = [
    path("orders/", views.order_list, name="orders"),
    path("orders/<int:pk>/", views.OrderDetail.as_view()),
    re_path(r"^reports/(?P<year>[0-9]{4})/$", views.report),
    path("api/", include("shop.api.urls")),
]

@shared_task
def send_mail(to):
    pass
`)
	checkFacts(t, "urls.py", facts)
	if list := wantEndpoint(t, facts, "http", "", "/orders"); list.Symbol != "order_list" || list.Mount != "urls:shop.urls" {
		t.Errorf("the endpoint of the list is %+v", *list)
	}
	if detail := wantEndpoint(t, facts, "http", "", "/orders/:x"); detail.Symbol != "OrderDetail" {
		t.Errorf("the view of one order is %q", detail.Symbol)
	}
	wantEndpoint(t, facts, "http", "", "/reports/:x")
	// The module that include names is an import, so that the join step can find its file.
	wantMount(t, facts, "urls:api.urls", "/api", importIndex(facts, "shop.api.urls"))
	if entry := wantEntry(t, facts, "handler"); entry.Symbol != "send_mail" {
		t.Errorf("the task is %+v", *entry)
	}

	included := analyze(t, "src/shop/api/urls.py", "from django.urls import path\nfrom . import views\nurlpatterns = [path('items/', views.items)]\n")
	if items := wantEndpoint(t, included, "http", "", "/items"); items.Mount != "urls:api.urls" {
		t.Errorf("the routes of the included module are named %q", items.Mount)
	}
}

func TestPythonHintsAndTests(t *testing.T) {
	t.Parallel()
	test := analyze(t, "tests/test_api.py", "import pytest\nfrom app.api.main import app\ndef test_it():\n    assert app\nif __name__ == \"__main__\":\n    pytest.main()\n")
	wantHint(t, test, "test")
	if len(test.Entries) != 0 {
		t.Errorf("a test has the entries %+v", test.Entries)
	}
	generated := analyze(t, "shop/v1/shop_pb2.py", "# -*- coding: utf-8 -*-\n# Generated by the protocol buffer compiler.  DO NOT EDIT!\nimport sys\n")
	wantHint(t, generated, "generated")
	old := analyze(t, "shop/old.py", "\"\"\"Deprecated: use shop.new instead.\"\"\"\nimport sys\n")
	wantHint(t, old, "deprecated")
	plain := analyze(t, "shop/plain.py", "# A plain module.\nimport sys\n\n\ndef run():\n    return sys.argv\n")
	if plain.Doc != "A plain module." || len(plain.Hints) != 0 || len(plain.Entries) != 0 {
		t.Errorf("the plain module has the sentence %q, the hints %v and the entries %v", plain.Doc, plain.Hints, plain.Entries)
	}
	tricky := analyze(t, "shop/tricky.py", "x = '''\ndef fake():\n    pass\nimport nothing\n'''\n# def also_fake():\ndef real(a,\n         b):\n    return \"def inner(): pass\"\n")
	if real := symbolOf(tricky, "real"); len(tricky.Symbols) != 1 || real == nil || real.Doc != "" || real.EndLine != 9 || len(tricky.Imports) != 0 {
		t.Errorf("text inside strings and comments was read as code: %+v %+v", tricky.Symbols, tricky.Imports)
	}
}

func TestPythonResolver(t *testing.T) {
	t.Parallel()
	repo := newRepo(map[string]string{
		"pyproject.toml":                           "[project]\nname = \"shop-service\"\n\n[project.scripts]\nshop = \"shop.cli:main\"\n",
		"shop/__init__.py":                         "",
		"shop/cli.py":                              "def main():\n    pass\n",
		"shop/api/__init__.py":                     "from .routes import router\n",
		"shop/api/routes.py":                       "",
		"shop/api/models.py":                       "",
		"shop/shared/util.py":                      "",
		"worker/requirements.txt":                  "requests==2.32.3\npsycopg[binary]>=3.2\n# a comment\n-r other.txt\n",
		"worker/worker.py":                         "from tasks import unpaid_orders\nif __name__ == \"__main__\":\n    pass\n",
		"worker/tasks.py":                          "",
		"services/billing/setup.py":                "from setuptools import setup\nsetup(name='billing')\n",
		"services/billing/src/billing/__init__.py": "",
		"services/billing/src/billing/core.py":     "",
	})
	facts := python.Prepare(repo)
	cases := []struct {
		name, from, spec string
		files            []string
		external         string
		unresolved       bool
	}{
		{"a module beside the file", "worker/worker.py", "tasks", []string{"worker/tasks.py"}, "", false},
		{"a relative module", "shop/api/routes.py", ".models", []string{"shop/api/models.py"}, "", false},
		{"the package of the file", "shop/api/routes.py", ".", []string{"shop/api/__init__.py"}, "", false},
		{"a relative module one level up", "shop/api/routes.py", "..shared.util", []string{"shop/shared/util.py"}, "", false},
		{"an absolute module", "worker/worker.py", "shop.api.routes", []string{"shop/api/routes.py"}, "", false},
		{"an absolute package", "worker/worker.py", "shop.api", []string{"shop/api/__init__.py"}, "", false},
		{"a module of a package under src", "worker/worker.py", "billing.core", []string{"services/billing/src/billing/core.py"}, "", false},
		{"a module of the repository that is missing", "worker/worker.py", "shop.missing.thing", nil, "", true},
		{"a relative module that is missing", "shop/api/routes.py", ".nothing", nil, "", true},
		{"the standard library", "worker/worker.py", "os.path", nil, "python:stdlib", false},
		{"a package from outside", "worker/worker.py", "requests", nil, "python:requests", false},
		{"a module of a package from outside", "worker/worker.py", "google.protobuf.message", nil, "python:google", false},
		{"a package whose distribution has another name", "worker/worker.py", "yaml", nil, "python:pyyaml", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := python.Resolve(repo, c.from, architecture.Import{Spec: c.spec})
			if !slices.Equal(got.Files, c.files) || got.External != c.external || got.Unresolved != c.unresolved {
				t.Errorf("%s from %s leads to %+v, want the files %v, the package %q, unresolved %v", c.spec, c.from, got, c.files, c.external, c.unresolved)
			}
		})
	}
	// "from . import models" names a module of the package, not a name of its __init__ file.
	if got := python.Resolve(repo, "shop/api/routes.py", architecture.Import{Spec: ".", Names: []string{"models"}}); !slices.Contains(got.Files, "shop/api/models.py") {
		t.Errorf("from . import models leads to %+v", got)
	}
	byFolder := map[string]architecture.PackageFact{}
	for _, fact := range facts {
		if fact.Ecosystem != "python" || fact.Manifest == "" {
			t.Errorf("the package %+v is not well formed", fact)
		}
		byFolder[fact.Folder] = fact
	}
	if root, ok := byFolder[""]; !ok || root.Name != "shop-service" || root.Manifest != "pyproject.toml" {
		t.Errorf("the package of the root is %+v (found %v)", root, ok)
	} else if len(root.Entries) != 1 || root.Entries[0].Path != "shop/cli.py" || root.Entries[0].Name != "shop" || root.Entries[0].Kind != "command" {
		t.Errorf("the entries of the root are %+v", root.Entries)
	}
	if worker, ok := byFolder["worker"]; !ok || worker.Manifest != "worker/requirements.txt" || worker.Name != "worker" {
		t.Errorf("the package of the worker is %+v (found %v)", worker, ok)
	} else if len(worker.Entries) != 1 || worker.Entries[0].Path != "worker/worker.py" || worker.Entries[0].Kind != "worker" {
		t.Errorf("the entries of the worker are %+v", worker.Entries)
	}
	if billing, ok := byFolder["services/billing"]; !ok || billing.Name != "billing" {
		t.Errorf("the package of billing is %+v (found %v)", billing, ok)
	}
	for _, spec := range []string{"", ".", "..", "....", "a..b", ".\x00", "a b", "ö", "."} {
		_ = python.Resolve(repo, "worker/worker.py", architecture.Import{Spec: spec})
		_ = python.Resolve(repo, "", architecture.Import{Spec: spec})
	}
}

// TestPythonMountsNameTheRouterTheyAreMadeOn checks the router that each mount of Python is made on,
// so that the join step can compose a chain: a FastAPI router included into another router, a
// router included into the application, and a Django module that includes another module.
func TestPythonMountsNameTheRouterTheyAreMadeOn(t *testing.T) {
	t.Parallel()
	api := analyze(t, "app/api/api.py", `from fastapi import APIRouter

from app.api.endpoints import users

api_router = APIRouter()
api_router.include_router(users.router, prefix="/users")
`)
	wantMount(t, api, "router", "/users", importIndex(api, "app.api.endpoints"))
	if len(api.Mounts) != 1 || api.Mounts[0].On != "api_router" {
		t.Errorf("the mounts of the routers are %+v", api.Mounts)
	}
	main := analyze(t, "app/main.py", `from fastapi import FastAPI

from app.api.api import api_router

app = FastAPI()
app.include_router(api_router, prefix="/api/v1")
`)
	wantMount(t, main, "api_router", "/api/v1", importIndex(main, "app.api.api"))
	if len(main.Mounts) != 1 || main.Mounts[0].On != "" {
		t.Errorf("the mounts of the application are %+v", main.Mounts)
	}
	shop := analyze(t, "shop/urls.py", `from django.urls import include, path

urlpatterns = [
    path("api/", include("orders.urls")),
]
`)
	wantMount(t, shop, "urls:orders.urls", "/api", importIndex(shop, "orders.urls"))
	if len(shop.Mounts) != 1 || shop.Mounts[0].On != "urls:shop.urls" {
		t.Errorf("the mounts of the Django module are %+v", shop.Mounts)
	}
}
