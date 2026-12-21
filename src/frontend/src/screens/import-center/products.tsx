// The Products step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// The cards are the options of the Import lead's products question. Choosing answers that question, so the lead's
// workflow does not change. In sample mode no server holds the question, so the choice stays on the page.
// A repository with one product gets no question, and `skipsProducts` tells the shell to leave this step out.
import { useMemo, useState } from 'preact/hooks';
import type { StepProps } from './index';
import { Icon } from '../../lib';
import * as act from '../../actions';
import { t } from '../../texts';
import { chosenParts, countedBy, productsOf, sharing, skipsProducts, type Product } from './products-logic';
import { ProductsMap } from './products-map';
import '../../css/import-products.css';

export { skipsProducts };

const ICONS = ['monitor', 'smartphone', 'package', 'server', 'layers'];
const last = (path: string) => path.slice(path.lastIndexOf('/') + 1);

function ProductCard({ products, product, index, chosen, held, picked, locked, toggle }: {
  products: readonly Product[]; product: Product; index: number; chosen: ReadonlySet<number>; held: Map<string, number>; picked: boolean; locked: boolean; toggle: (i: number) => void;
}) {
  return <li class={'icp-card' + (picked ? ' on' : '')}>
    <button type="button" class="icp-head" role="checkbox" aria-checked={picked} disabled={locked} onClick={() => toggle(index)}>
      <span class={'icp-check' + (picked ? ' on' : '')} aria-hidden="true">{picked && <Icon name="check" size={12} />}</span>
      <Icon name={ICONS[index % ICONS.length]!} size={16} />
      <b>{product.label}</b>
      {product.paths.length > 0 && <span class="icp-count">{t('import_center.products.parts', { count: product.paths.length })}</span>}
    </button>
    {product.paths.length > 0
      ? <ul class="icp-parts">{product.paths.map((path) => {
        const shared = (held.get(path) ?? 0) > 1;
        const again = shared && picked && countedBy(products, chosen, path) !== index;
        return <li key={path} class="icp-part">
          <span class="icp-role">{last(path)}</span>
          <span class="icp-path">{path}</span>
          {shared && <span class={'icp-tag' + (again ? '' : ' info')}>{again ? t('import_center.products.counted_once') : t('import_center.products.shared', { count: held.get(path)! })}</span>}
        </li>;
      })}</ul>
      : <p class="icp-reason">{product.reason}</p>}
  </li>;
}

export function ProductsStep({ s, project, next }: StepProps) {
  const view = productsOf(s, project);
  const [picks, setPicks] = useState<Set<number> | null>(null);
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const products = view?.products ?? [];
  const chosen = picks ?? new Set(view?.chosen ?? []);
  const held = useMemo(() => sharing(products), [products]);
  const repo = s.repos.find((r) => r.id === project.repo);
  const parts = useMemo(() => chosenParts(products, chosen), [products, [...chosen].join()]);
  const sharedAll = [...held.values()].filter((n) => n > 1).length;
  if (!view) return <section class="ic-products icp" aria-label={t('import_center.products.title')}>
    <h2>{t('import_center.products.title')}</h2>
    <p class="muted" role="status">{t('import_center.products.waiting')}</p>
  </section>;
  const locked = view.answered || sending;
  const toggle = (i: number) => {
    const now = new Set(chosen);
    if (!now.delete(i)) now.add(i);
    setPicks(now);
  };
  const go = async () => {
    if (!view.open) { next(); return; }
    setSending(true); setFailed(false);
    const sent = act.answerQuestions(view.open.id, [{ options: [...chosen].sort((a, b) => a - b) }]);
    const ok = sent ? await sent.catch(() => false) : false;
    setSending(false);
    if (ok) next(); else setFailed(true);
  };
  return <section class="ic-products icp" aria-label={t('import_center.products.title')}>
    <div class="icp-left">
      <div class="icp-scroll">
        <header>
          <h2>{view.header || t('import_center.products.header')}</h2>
          <p class="muted">{t('import_center.products.summary', { repo: repo?.name ?? project.name, count: products.length })}{sharedAll > 0 && ' ' + t('import_center.products.shares', { count: sharedAll })}</p>
        </header>
        <ul class="icp-cards">
          {products.map((product, i) => <ProductCard key={product.label} products={products} product={product} index={i} chosen={chosen} held={held}
            picked={chosen.has(i)} locked={locked} toggle={toggle} />)}
        </ul>
      </div>
      <footer class="icp-foot">
        <span class="muted icp-sum">{t('import_center.products.selected', { chosen: chosen.size, total: products.length, parts: parts.paths.length, shared: parts.shared })}</span>
        {failed && <span class="icp-error" role="alert">{t('import_center.products.not_sent')}</span>}
        <button type="button" class="btn primary" disabled={!chosen.size || sending} onClick={go}>
          {t('import_center.products.continue', { count: chosen.size })}<Icon name="arrow-right" size={14} />
        </button>
      </footer>
    </div>
    <ProductsMap repositoryId={project.repo} paths={parts.paths} />
  </section>;
}
