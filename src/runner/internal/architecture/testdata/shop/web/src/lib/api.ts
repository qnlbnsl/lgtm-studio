// The calls of the website to the shop's server.
import { createClient } from './client';

export interface Order {
  id: string;
  customer: string;
  total: number;
}

export const clients = { orders: createClient('OrderService') };

export async function listOrders(): Promise<Order[]> {
  const response = await fetch('/api/orders');
  return response.json();
}

export async function createOrder(order: Order): Promise<void> {
  await fetch('/api/orders', { method: 'POST', body: JSON.stringify(order) });
}

export async function cancelOrder(id: string): Promise<void> {
  await fetch(`/api/orders/${id}`, { method: 'DELETE' });
}

export async function placeOrder(customer: string): Promise<void> {
  await clients.orders.placeOrder({ customer });
}
