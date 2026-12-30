// Title: BriefCard product demo
import { mount, Variant } from './demo.jsx';
import { useStore } from '../../../../client/ui/src/lib';
import { BriefCard } from '../../../../client/ui/src/ui';
function App() {
  const s = useStore();
  return <>{['open', 'answered', 'cancelled'].map(name => {
    const r = s.requests.find(r => r.id === 'brief-' + name);
    return <Variant name={name}>{r && <BriefCard s={s} r={r}/>}</Variant>;
  })}</>;
}
mount('BriefCard', App, 'Server questions carry their recommendation, rationale and references on the saved record. Permissions use ServerRequestCard; server requests have no held variant.');
