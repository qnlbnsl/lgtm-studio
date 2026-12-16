package agent

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"connectrpc.com/connect"

	"example.com/shop/gen/shopv1"
	"example.com/shop/gen/shopv1/shopv1connect"
)

// Reporter tells the server what the warehouse did.
type Reporter struct {
	server string
	orders shopv1connect.OrderServiceClient
}

// NewReporter returns a reporter for the server at an address.
func NewReporter(server string) *Reporter {
	return &Reporter{server: server, orders: shopv1connect.NewOrderServiceClient(http.DefaultClient, server)}
}

// Restock places an order for the warehouse itself.
func (r *Reporter) Restock(ctx context.Context) error {
	_, err := r.orders.PlaceOrder(ctx, connect.NewRequest(&shopv1.PlaceOrderRequest{Customer: "warehouse"}))
	return err
}

// Returned cancels an order that came back.
func (r *Reporter) Returned(ctx context.Context, id string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, fmt.Sprintf("%s/api/orders/%s", r.server, id), nil)
	if err != nil {
		return err
	}
	_, err = http.DefaultClient.Do(request)
	return err
}

// Found creates an order for goods without one.
func (r *Reporter) Found(ctx context.Context) error {
	_, err := http.Post(r.server+"/api/orders", "application/json", strings.NewReader("{}"))
	return err
}

// Lost asks an address that the server does not answer.
func (r *Reporter) Lost(ctx context.Context) error {
	_, err := http.Get(r.server + "/api/missing/things")
	return err
}
