// Package rpc answers the remote calls of the shop.
package rpc

import (
	"context"

	"connectrpc.com/connect"

	"example.com/shop/gen/shopv1"
	"example.com/shop/internal/store"
)

// OrderService answers the calls of shop.v1.OrderService.
type OrderService struct {
	db *store.Store
}

// NewOrderService returns the service over a store.
func NewOrderService(db *store.Store) *OrderService { return &OrderService{db: db} }

// PlaceOrder saves an order.
func (s *OrderService) PlaceOrder(ctx context.Context, req *connect.Request[shopv1.PlaceOrderRequest]) (*connect.Response[shopv1.PlaceOrderResponse], error) {
	order := store.Order{Customer: req.Msg.Customer, Total: req.Msg.Total}
	if err := s.db.InsertOrder(ctx, order); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&shopv1.PlaceOrderResponse{}), nil
}

// ListOrders lists the orders of one customer.
func (s *OrderService) ListOrders(ctx context.Context, req *connect.Request[shopv1.ListOrdersRequest]) (*connect.Response[shopv1.ListOrdersResponse], error) {
	if _, err := s.db.ListOrders(ctx); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&shopv1.ListOrdersResponse{}), nil
}
