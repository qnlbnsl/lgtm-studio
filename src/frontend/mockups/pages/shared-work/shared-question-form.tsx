// Title: QuestionForm product demo
import { mount, Variant } from './demo.jsx';
import { useStore } from '../../../../client/ui/src/lib';
import { QuestionForm } from '../../../../client/ui/src/ui';
function App() {
  const s = useStore();
  return <>{['full','compact','multiple','recommended','products'].map(name => {
    const r = s.requests.find(r => r.id === name);
    return <Variant name={name}>{r && <QuestionForm r={r} compact={name === 'compact'}/>}</Variant>;
  })}</>;
}
mount('QuestionForm', App, 'The product-choice checklist offers an explicit None answer. Recommended choices remain explicit selections. All submissions update the saved request.');
