// What the Products step reads: the products that the Import lead offered in its products question, which parts each holds,
// and which parts several products share. No state and no screen lives here.
//
// The Import lead asks the question with `ask_owner` and `import_choice: products`. Each option is one product, with a
// short label and a reason that cites tracked paths. The options with no structure beyond that are all the server holds,
// so the parts of a product are the paths that its reason names. The lead leaves retired and example products unchecked
// through `active_products`, which the question reports as its suggested options.
import type { Project, State } from '../../types';
import { isServerRequest } from '../../thread';
import type { ServerRequest } from '../../server/requests';
import { SAMPLE_PRODUCTS } from './products-sample';
import { pathsOf } from './products-paths';

/** One product that the Import lead offers. */
export interface Product {
  /** The label of the option. It is also the product's identity inside its question. */
  label: string;
  /** The reason that the lead gave, as written. */
  reason: string;
  /** The tracked paths that the reason names, in order, without a trailing slash. */
  paths: string[];
}

/** The products of a project and how the owner stands toward them. */
export interface ProductsView {
  products: Product[];
  /** The indexes that the lead suggested, or that the owner answered once the question closed. */
  chosen: number[];
  /** The header of the question. */
  header: string;
  /** The request to answer, or null when the products come from sample data or the question is closed. */
  open: ServerRequest | null;
  /** True once the owner answered. */
  answered: boolean;
}

/** The products question of a project: the open one, else the newest that the owner answered. */
export function productsRequest(s: State, project: Project): ServerRequest | undefined {
  const asked = s.requests.filter((r): r is ServerRequest => r.project === project.id && isServerRequest(r) && r.record.body.case === 'question'
    && r.record.body.value.importChoice === 'products');
  return asked.find((r) => r.status === 'open') ?? asked.filter((r) => r.status === 'answered').sort((a, b) => b.createdAt - a.createdAt)[0];
}

/** What the lead's question holds. Null when the project has none. */
export function productsOf(s: State, project: Project): ProductsView | null {
  if (!s.server.agentMode) return { products: SAMPLE_PRODUCTS, chosen: SAMPLE_PRODUCTS.flatMap((p, i) => p.suggested ? [i] : []), header: '', open: null, answered: false };
  const request = productsRequest(s, project);
  const body = request?.record.body;
  if (!request || body?.case !== 'question') return null;
  const form = body.value;
  const question = form.questions[0];
  if (!question) return null;
  const products = question.options.map((o): Product => ({ label: o.label, reason: o.description, paths: pathsOf(o.description) }));
  const open = request.status === 'open';
  const answer = request.record.answer?.answer;
  const picked = !open && answer?.case === 'answers' ? answer.value.answers[0]?.options ?? [] : form.suggestedOptions;
  return { products, chosen: [...picked], header: question.header, open: open ? request : null, answered: !open };
}

/**
 * Whether the step is left out. A repository with one product gets no question, even when that product has several
 * parts, so a project without a products question skips the step once discovery has finished.
 * While a discovery part is still pending or working, the lead may yet ask, so the step stays.
 */
export function skipsProducts(s: State, project: Project): boolean {
  if (!s.server.agentMode) return SAMPLE_PRODUCTS.length < 2;
  if (productsRequest(s, project)) return false;
  return !(project.importDiscovery ?? []).some((part) => part.state === 'pending' || part.state === 'working');
}

/** How many products hold each path. */
export function sharing(products: readonly Product[]): Map<string, number> {
  const count = new Map<string, number>();
  for (const product of products) for (const path of product.paths) count.set(path, (count.get(path) ?? 0) + 1);
  return count;
}

/** The distinct paths of the chosen products, and how many of those several products hold. */
export function chosenParts(products: readonly Product[], chosen: ReadonlySet<number>): { paths: string[]; shared: number } {
  const held = sharing(products);
  const paths = [...new Set(products.flatMap((p, i) => chosen.has(i) ? p.paths : []))];
  return { paths, shared: paths.filter((path) => (held.get(path) ?? 0) > 1).length };
}

/**
 * For a shared path, the first chosen product that holds it. Another chosen product that holds it too shows "Counted once".
 */
export function countedBy(products: readonly Product[], chosen: ReadonlySet<number>, path: string): number {
  return products.findIndex((p, i) => chosen.has(i) && p.paths.includes(path));
}
