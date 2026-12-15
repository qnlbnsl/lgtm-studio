// Command seed fills a development database with sample customers.
package main

import (
	"context"

	"example.com/shop/internal/store"
)

func main() {
	db := store.Open("postgres://localhost/shop")
	_ = db.InsertOrder(context.Background(), store.Order{Customer: "sample"})
}
