// Package api answers the web addresses of the shop.
package api

import (
	"net/http"

	"example.com/shop/internal/store"
)

const adminPrefix = "/admin"

// Register puts every web address of the shop on the mux.
func Register(mux *http.ServeMux, db *store.Store) {
	h := &handlers{db: db}
	mux.HandleFunc("GET /api/orders", h.listOrders)
	mux.HandleFunc("POST /api/orders", h.createOrder)
	mux.HandleFunc("GET /api/orders/{id}", h.getOrder)
	mux.HandleFunc("DELETE /api/orders/{id}", h.cancelOrder)
	mux.HandleFunc(adminPrefix+"/reindex", h.reindex)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}
