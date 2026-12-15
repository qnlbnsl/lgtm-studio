from tasks import unpaid_orders


def test_unpaid_orders_is_callable():
    assert callable(unpaid_orders)
