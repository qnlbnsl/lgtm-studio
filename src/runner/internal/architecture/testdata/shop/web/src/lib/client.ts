// A small stand-in for a generated client of remote calls.
export function createClient(service: string) {
  return {
    async placeOrder(request: { customer: string }): Promise<void> {
      await fetch(`/shop.v1.${service}/PlaceOrder`, { method: 'POST', body: JSON.stringify(request) });
    },
  };
}
