import { useEffect, useState } from 'preact/hooks';
import { cancelOrder, listOrders, type Order } from '../lib/api';

// Orders shows every order with a button that cancels it.
export function Orders() {
  const [orders, setOrders] = useState<Order[]>([]);
  useEffect(() => {
    void listOrders().then(setOrders);
  }, []);
  return (
    <ul>
      {orders.map((order) => (
        <li key={order.id}>
          {order.customer}: {order.total}
          <button onClick={() => cancelOrder(order.id)}>Cancel</button>
        </li>
      ))}
    </ul>
  );
}
