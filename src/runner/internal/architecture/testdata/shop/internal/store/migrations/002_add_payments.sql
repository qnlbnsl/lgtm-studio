-- Payments of an order.
CREATE TABLE payments (
    id BIGSERIAL PRIMARY KEY,
    order_id BIGINT NOT NULL,
    amount BIGINT NOT NULL
);

ALTER TABLE orders ADD COLUMN paid BOOLEAN NOT NULL DEFAULT FALSE;

INSERT INTO customers (name) VALUES ('first; customer');
