package api

import (
	"encoding/json"
	"net/http"

	"example.com/shop/internal/link"
	"example.com/shop/internal/notify"
	"example.com/shop/internal/store"
)

type handlers struct {
	db *store.Store
}

// listOrders answers the list of orders.
func (h *handlers) listOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := h.db.ListOrders(r.Context())
	if err != nil {
		http.Error(w, "the orders cannot be read", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(orders)
}

// createOrder saves a new order and tells the customer.
func (h *handlers) createOrder(w http.ResponseWriter, r *http.Request) {
	var order store.Order
	if err := json.NewDecoder(r.Body).Decode(&order); err != nil {
		http.Error(w, "the order is not valid", http.StatusBadRequest)
		return
	}
	if err := h.db.InsertOrder(r.Context(), order); err != nil {
		http.Error(w, "the order cannot be saved", http.StatusInternalServerError)
		return
	}
	notify.OrderPlaced(r.Context(), order.Customer)
	w.WriteHeader(http.StatusCreated)
}

func (h *handlers) getOrder(w http.ResponseWriter, r *http.Request) {
	order, err := h.db.FindOrder(r.Context(), r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(order)
}

func (h *handlers) cancelOrder(w http.ResponseWriter, r *http.Request) {
	if err := h.db.DeleteOrder(r.Context(), r.PathValue("id")); err != nil {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// reindex asks the warehouse agent to rebuild its index.
func (h *handlers) reindex(w http.ResponseWriter, r *http.Request) {
	link.SendReindex(r.Context(), "orders")
	w.WriteHeader(http.StatusAccepted)
}
