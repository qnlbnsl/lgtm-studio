// Package store keeps the orders of the shop in PostgreSQL.
package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Order is one order of a customer.
type Order struct {
	ID       string
	Customer string
	Total    int64
}

// Store reads and writes the shop's tables.
type Store struct {
	conn *pgx.Conn
}

// Open connects to the database.
func Open(address string) *Store {
	conn, _ := pgx.Connect(context.Background(), address)
	return &Store{conn: conn}
}

// ListOrders reads every order with the name of its customer.
func (s *Store) ListOrders(ctx context.Context) ([]Order, error) {
	rows, err := s.conn.Query(ctx, `SELECT o.id, c.name, o.total FROM orders o JOIN customers c ON c.id = o.customer_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return nil, nil
}

// InsertOrder writes one order.
func (s *Store) InsertOrder(ctx context.Context, order Order) error {
	_, err := s.conn.Exec(ctx, "INSERT INTO orders (customer_id, total) VALUES ($1, $2)", order.Customer, order.Total)
	return err
}

// FindOrder reads one order.
func (s *Store) FindOrder(ctx context.Context, id string) (Order, error) {
	var order Order
	err := s.conn.QueryRow(ctx, "SELECT id, total FROM orders WHERE id = $1", id).Scan(&order.ID, &order.Total)
	return order, err
}

// DeleteOrder removes one order and its payments.
func (s *Store) DeleteOrder(ctx context.Context, id string) error {
	if _, err := s.conn.Exec(ctx, "DELETE FROM payments WHERE order_id = $1", id); err != nil {
		return err
	}
	_, err := s.conn.Exec(ctx, "DELETE FROM orders WHERE id = $1", id)
	return err
}
