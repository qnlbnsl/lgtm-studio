package store

import "testing"

func TestOrderHasACustomer(t *testing.T) {
	order := Order{Customer: "a"}
	if order.Customer == "" {
		t.Fatal("the order lost its customer")
	}
	const query = "SELECT id FROM test_only_table WHERE id = 1"
	_ = query
}
