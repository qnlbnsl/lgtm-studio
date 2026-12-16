"""The queries of the worker."""
import psycopg


def unpaid_orders():
    """Return the identifiers of the orders that nobody paid."""
    with psycopg.connect() as connection:
        rows = connection.execute("SELECT id FROM orders WHERE paid = FALSE").fetchall()
        connection.execute("UPDATE customers SET name = name WHERE id = 0")
    return [row[0] for row in rows]
