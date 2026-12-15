"""The worker of the shop. It sends reminders for unpaid orders."""
import time

import requests

from tasks import unpaid_orders

API = "http://localhost:8080"


def remind(order_id):
    """Ask the server for one order and send its reminder."""
    order = requests.get(f"{API}/api/orders/{order_id}").json()
    requests.post("https://hooks.chatter.dev/services/notify", json=order)


def main():
    while True:
        for order_id in unpaid_orders():
            remind(order_id)
        time.sleep(60)


if __name__ == "__main__":
    main()
