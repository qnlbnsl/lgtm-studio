// The start of the shop's website.
import { render } from 'preact';
import { Orders } from './screens/Orders';
import { Checkout } from './screens/Checkout';
import './styles.css';

const routes: Record<string, () => preact.JSX.Element> = {
  '/': Orders,
  '/checkout': Checkout,
};

function App() {
  const Screen = routes[location.pathname] ?? Orders;
  return <Screen />;
}

render(<App />, document.getElementById('app')!);
