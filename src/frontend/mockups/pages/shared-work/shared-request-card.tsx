// Title: ServerRequestCard product demo
import { mount, Variant } from './demo.jsx';
import { useStore } from '../../../../client/ui/src/lib';
import { ServerRequestCard } from '../../../../client/ui/src/thread';
function App() {
  const s = useStore();
  return <>{['question', 'answered', 'cancelled', 'permission'].map(name => {
    const r = s.requests.find(r => r.id === 'card-' + name);
    return <Variant name={name}>{r && <ServerRequestCard s={s} r={r}/>}</Variant>;
  })}</>;
}
mount('ServerRequestCard', App, 'Answers update the saved request and its watch, so the product displays the resulting outcome.');
