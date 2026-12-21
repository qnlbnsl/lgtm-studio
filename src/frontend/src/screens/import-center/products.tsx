// The Products step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// The cards are the options of the Import lead's products question. Choosing answers that question, so the lead's
// workflow does not change. In sample mode the question is a sample request of the project, and the answer stays on it.
// A repository with one product is recorded as a question with that one option, and `skipsProducts` tells the shell to
// leave this step out once the owner answered it.
import { useMemo, useState } from 'preact/hooks';
import type { StepProps } from './index';
import { Icon } from '../../lib';
import * as act from '../../actions';
import { questionFeedback } from '../../answer-feedback';
import { t } from '../../texts';
import { chosenParts, countedBy, productsOf, sampleAnswer, sharing, skipsProducts, type Product } from './products-logic';
import { ProductsMap, useProductsGraph, type Placed } from './products-map';
import '../../css/import-products.css';

export { skipsProducts };

const ICONS = ['monitor', 'smartphone', 'package', 'server', 'layers'];

function ProductCard({ products, product, index, chosen, held, placed, locked, toggle }: {
  products: readonly Product[]; product: Product; index: number; chosen: ReadonlySet<number>; held: Map<string, number>;
  placed: ReadonlyMap<string, Placed>; locked: boolean; toggle: (i: number) => void;
}) {
  const picked = chosen.has(index);
  const title = `icp-title-${index}`, parts = `icp-parts-${index}`;
  return <li>
    <label class={'icp-card' + (picked ? ' on' : '') + (locked ? ' locked' : '')}>
      <input type="checkbox" class="icp-input" checked={picked} disabled={locked} aria-labelledby={title} aria-describedby={parts} onChange={() => toggle(index)} />
      <span class="icp-head">
        <span class={'icp-check' + (picked ? ' on' : '')} aria-hidden="true">{picked && <Icon name="check" size={12} />}</span>
        <Icon name={ICONS[index % ICONS.length]!} size={16} />
        <b id={title}>{product.label}</b>
        {product.paths.length > 0 && <span class="icp-count">{t('import_center.products.parts', { count: product.paths.length })}</span>}
      </span>
      <span class="icp-parts" id={parts}>
        {product.reason && <span class="icp-reason">{product.reason}</span>}
        {product.paths.map((path) => {
          const shared = (held.get(path) ?? 0) > 1;
          const again = shared && picked && countedBy(products, chosen, path) !== index;
          const role = placed.get(path)?.role;
          return <span key={path} class="icp-part">
            {role && <span class="icp-role">{role}</span>}
            <span class="icp-path">{path}</span>
            {shared && <span class={'icp-tag' + (again ? '' : ' info')}>{again ? t('import_center.products.counted_once') : t('import_center.products.shared', { count: held.get(path)! })}</span>}
          </span>;
        })}
      </span>
    </label>
  </li>;
}

export function ProductsStep({ s, project, next }: StepProps) {
  const view = productsOf(s, project);
  // A pick belongs to the request that it was made on. Another request, or a closed one, shows its own record.
  const [draft, setDraft] = useState<{ id: string; picks: Set<number> } | null>(null);
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const products = view?.products ?? [];
  const chosen = useMemo(() => !view ? new Set<number>() : !view.open ? new Set(view.recorded)
    : draft?.id === view.request.id ? draft.picks : new Set(view.suggested), [view, draft]);
  const held = useMemo(() => sharing(products), [products]);
  const repo = s.repos.find((r) => r.id === project.repo);
  const parts = useMemo(() => chosenParts(products, chosen), [products, [...chosen].join()]);
  const graph = useProductsGraph(project.repo, useMemo(() => [...new Set(products.flatMap((p) => p.paths))], [products]), !s.server.agentMode);
  const sharedAll = [...held.values()].filter((n) => n > 1).length;
  if (!view) return <section class="ic-products icp" aria-label={t('import_center.products.title')}>
    <h2>{t('import_center.products.title')}</h2>
    <p class="muted" role="status">{t('import_center.products.waiting')}</p>
  </section>;
  const feedback = questionFeedback(view.request, true);
  const locked = !view.open || feedback.locked || sending;
  const toggle = (i: number) => {
    const now = new Set(chosen);
    if (!now.delete(i)) now.add(i);
    setDraft({ id: view.request.id, picks: now });
  };
  const go = async () => {
    if (!view.open) { next(); return; }
    setSending(true); setFailed(false);
    let ok: boolean;
    if (s.server.agentMode) {
      const sent = act.answerQuestions(view.request.id, [{ options: [...chosen].sort((a, b) => a - b) }]);
      ok = sent ? await sent.catch(() => false) : false;
    } else {
      act.answerRequest(view.request.id, null, sampleAnswer(products, chosen));
      ok = true;
    }
    setSending(false);
    if (ok) next(); else setFailed(true);
  };
  const waiting = view.open && chosen.size === 0;
  return <section class="ic-products icp" aria-label={t('import_center.products.title')}>
    <div class="icp-left">
      <div class="icp-scroll">
        <header>
          <h2>{t('import_center.products.header')}</h2>
          <p class="muted">{t('import_center.products.summary', { repo: repo?.name ?? project.name, count: products.length })}{sharedAll > 0 && ' ' + t('import_center.products.shares', { count: sharedAll })}</p>
          {!view.open && view.text && <p class="icp-saved">{t('import_center.products.saved', { text: view.text })}</p>}
        </header>
        <ul class="icp-cards">
          {products.map((product, i) => <ProductCard key={product.label} products={products} product={product} index={i} chosen={chosen} held={held}
            placed={graph.placed} locked={locked} toggle={toggle} />)}
        </ul>
      </div>
      <footer class="icp-foot">
        <span class="muted icp-sum">{t('import_center.products.selected', { chosen: chosen.size, total: products.length, parts: parts.paths.length, shared: parts.shared })}</span>
        {feedback.feedback ?? (failed && <span class="icp-error" role="alert">{t('import_center.products.not_sent')}</span>)}
        <button type="button" class="btn primary" disabled={waiting || sending || !!feedback.pending} onClick={go}>
          {t('import_center.products.continue', { count: chosen.size })}<Icon name="arrow-right" size={14} />
        </button>
      </footer>
    </div>
    <ProductsMap graph={graph} paths={parts.paths} />
  </section>;
}
