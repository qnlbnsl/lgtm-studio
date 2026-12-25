// The Products step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// The cards are the options of the Import lead's products question. Choosing answers that question, so the lead's
// workflow does not change. In sample mode the question is a sample request of the project, and the answer stays on it.
// The shell skips this step when the lead records a single product on the discovery assignment.
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { StepProps } from './index';
import { Icon } from '../../lib';
import * as act from '../../actions';
import { questionFeedback } from '../../answer-feedback';
import { t } from '../../texts';
import { reopenProducts } from '../../server/settings';
import { reason } from '../../server/sync';
import { checklistClosed, chosenParts, countedBy, productsOf, productsRequest, sharing, skipsProducts, type Product, type ProductsView } from './products-logic';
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
          const role = product.roles?.[path] ?? placed.get(path)?.role;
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
  if (!view) return <section class="ic-products icp icp-empty" aria-label={t('import_center.products.title')}>
    <h2>{t('import_center.products.title')}</h2>
    {checklistClosed(s, project) ? <ClosedChecklist project={project} />
      : <p class="muted" role="status">{t('import_center.products.waiting')}</p>}
  </section>;
  return <ProductQuestion key={view.request.id} s={s} project={project} next={next} view={view} />;
}

function ClosedChecklist({ project }: Pick<StepProps, 'project'>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const reopen = async () => {
    setBusy(true); setError('');
    try { await reopenProducts(project.id); } catch (e) { setError(reason(e)); }
    setBusy(false);
  };
  return <>
    <p class="muted" role="status">{t('import_center.products.closed')}</p>
    {error && <p class="icp-error" role="alert">{error}</p>}
    <button type="button" class="btn primary" disabled={busy} onClick={reopen}>{t('import_center.products.reopen')}</button>
  </>;
}

// Remount for each request so neither picks nor submission feedback can cross questions.
function ProductQuestion({ s, project, next, view }: StepProps & { view: ProductsView }) {
  const { products, request } = view;
  const [draft, setDraft] = useState<Set<number> | null>(null);
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const mounted = useRef(true);
  useLayoutEffect(() => () => { mounted.current = false; }, []);
  const feedback = questionFeedback(request, true);
  // The server reply can precede the watch, including when Questions sent the answer.
  const saved = view.open ? feedback.answers?.[0] : undefined;
  const chosen = !view.open ? new Set(view.recorded) : saved ? new Set(saved.options) : draft ?? new Set(view.suggested);
  const text = saved?.text ?? view.text;
  const held = sharing(products);
  const repo = s.repos.find((r) => r.id === project.repo);
  const parts = chosenParts(products, chosen);
  const architecture = project.importDiscovery?.find(part => part.part === 'architecture');
  const graph = useProductsGraph(project.repo, [...held.keys()], architecture?.jobId ?? '', repo?.name ?? project.name);
  const sharedAll = [...held.values()].filter((n) => n > 1).length;
  const settled = !view.open || feedback.submitted;
  const locked = !view.open || feedback.locked || sending;
  const toggle = (i: number) => {
    const now = new Set(chosen);
    if (!now.delete(i)) now.add(i);
    setDraft(now);
  };
  const none = view.none || !!saved?.none;
  const go = async (without = false) => {
    if (settled) { next(); return; }
    if (locked || !without && !chosen.size) return;
    setSending(true); setFailed(false);
    let ok: boolean;
    const sent = act.answerQuestions(view.request.id, [without ? { options: [], none: true } : { options: [...chosen].sort((a, b) => a - b) }]);
    ok = sent ? await sent.catch(() => false) : false;
    if (!mounted.current || productsRequest(s, project)?.id !== request.id) return;
    setSending(false);
    if (ok) next(); else setFailed(true);
  };
  const waiting = sending || (!settled && (feedback.locked || chosen.size === 0));
  return <section class="ic-products icp" aria-label={t('import_center.products.title')}>
    <div class="icp-left">
      <div class="icp-scroll">
        <header>
          <h2>{t('import_center.products.header')}</h2>
          <p class="muted">{t('import_center.products.summary', { repo: repo?.name ?? project.name, count: products.length })}{sharedAll > 0 && ' ' + t('import_center.products.shares', { count: sharedAll })}</p>
          {none && <p class="icp-saved">{t('import_center.products.none_chosen')}</p>}
          {text && <p class="icp-saved">{t('import_center.products.saved', { text })}</p>}
        </header>
        <ul class="icp-cards">
          {products.map((product, i) => <ProductCard key={product.label} products={products} product={product} index={i} chosen={chosen} held={held}
            placed={graph.placed} locked={locked} toggle={toggle} />)}
        </ul>
        {products.every(p => p.paths.length > 0) && graph.unassigned.map(path =>
          <div key={path} class="icp-unassigned"><Icon name="archive" size={14} />{t('import_center.products.unassigned', { path })}</div>)}
      </div>
      <footer class="icp-foot">
        <span class="muted icp-sum">{t('import_center.products.selected', { chosen: chosen.size, total: products.length, parts: parts.paths.length, shared: parts.shared })}</span>
        {feedback.feedback ?? (failed && <span class="icp-error" role="alert">{t('import_center.products.not_sent')}</span>)}
        {!settled && <button type="button" class="btn ghost" disabled={locked} onClick={() => go(true)}>{t('import_center.products.none')}</button>}
        <button type="button" class="btn primary" disabled={waiting} onClick={() => go()}>
          {none ? t('import_center.step.extras') : t('import_center.products.continue', { count: chosen.size })}<Icon name="arrow-right" size={14} />
        </button>
      </footer>
    </div>
    {architecture && <ProductsMap key={graph.board?.graphId} graph={graph} paths={parts.paths} />}
  </section>;
}
