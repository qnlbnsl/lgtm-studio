-- The first tables of the shop. Customers place orders.
CREATE TABLE customers (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS orders (
    id BIGSERIAL PRIMARY KEY,
    customer_id BIGINT NOT NULL REFERENCES customers (id),
    total BIGINT NOT NULL
);

CREATE INDEX orders_by_customer ON orders (customer_id);
