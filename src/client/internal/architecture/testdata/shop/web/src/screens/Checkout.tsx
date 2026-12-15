import { useState } from 'preact/hooks';
import { createOrder, placeOrder } from '../lib/api';

// Checkout takes the name of a customer and places an order.
export function Checkout() {
  const [customer, setCustomer] = useState('');
  const submit = async () => {
    await createOrder({ id: '', customer, total: 0 });
    await placeOrder(customer);
    localStorage.setItem('shop.lastCustomer', customer);
  };
  return (
    <form onSubmit={submit}>
      <input value={customer} onInput={(event) => setCustomer(event.currentTarget.value)} />
      <button type="submit">Place order</button>
    </form>
  );
}
