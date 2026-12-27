// What the Products step reads: the products that the Import lead offered in its products question, which parts each holds,
// and which parts several products share. No state and no screen lives here.
//
// The Import lead asks the question with `ask_owner` and `import_choice: products`. Each option is one product, with a
// short label, a reason and the tracked paths of its components. The lead leaves retired and example products unchecked
// through `active_products`, which the question reports as its suggested options.
// When discovery establishes exactly one product, the lead records that on the project's Products assignment.
// In sample mode the same question is a sample request of the project, and an answer is kept on that request.
import type { Project, State } from '../../types';
import type { ServerRequest } from '../../server/requests';

/** One product that the Import lead offers. */
export interface Product {
  /** The label of the option. It is also the product's identity inside its question. */
  label: string;
  /** The reason that the lead gave, as written. */
  reason: string;
  /** The tracked paths of the product's components, as the lead gave them. */
  paths: string[];
  roles?: Record<string, string>;
}

/** The products question of a project and how the owner stands toward it. */
export interface ProductsView {
  /** The request that holds the question. */
  request: ServerRequest;
  products: Product[];
  /** The indexes that the lead suggested. */
  suggested: number[];
  /** The indexes that the owner chose, once the question closed. */
  recorded: number[];
  /** True when the owner chose none of the products. */
  none: boolean;
  /** The text that the owner answered with, when the answer holds one. */
  text: string;
  /** The header of the question. */
  header: string;
  /** True while the question waits for the owner. */
  open: boolean;
}

function asked(request: ServerRequest): boolean {
  const body = request.record.body;
  return body.case === 'question' && body.value.importChoice === 'products';
}

/** The products question of a project: the open one, else the newest that the owner answered. */
export function productsRequest(s: State, project: Project): ServerRequest | undefined {
  const all = s.requests.filter((r) => r.project === project.id && asked(r));
  return all.find((r) => r.status === 'open') ?? all.filter((r) => r.status === 'answered').sort((a, b) => b.createdAt - a.createdAt)[0];
}

function viewOf(request: ServerRequest): ProductsView | null {
  const { record } = request;
  const body = record.body;
  const question = body.case === 'question' ? body.value.questions[0] : undefined;
  if (body.case !== 'question' || !question) return null;
  const open = request.status === 'open';
  const answer = record.answer?.answer;
  const given = answer?.case === 'answers' ? answer.value.answers[0] : undefined;
  return {
    request, open, header: question.header, suggested: [...body.value.suggestedOptions],
    products: question.options.map((o): Product => ({ label: o.label, reason: o.description, paths: [...o.componentPaths] })),
    recorded: open ? [] : [...(given?.options ?? [])], none: !open && !!given?.none, text: open ? '' : given?.text ?? '',
  };
}

/** The checklist closed without an answer, and the lead has asked no other one. */
export function checklistClosed(s: State, project: Project): boolean {
  return !productsRequest(s, project) && !!project.importChoices?.some((c) => c.kind === 'products' && !c.answered)
    && s.requests.some((r) => r.project === project.id && asked(r) && r.status !== 'open');
}

/** What the lead's question holds. Null when the project has none. */
export function productsOf(s: State, project: Project): ProductsView | null {
  const request = productsRequest(s, project);
  return request ? viewOf(request) : null;
}

/** The snapshot names candidates. Only a recorded answer identifies the selected products. */
export function selectedProducts(s: State, project: Project): string {
  const view = productsOf(s, project);
  const labels = view?.recorded.map(i => view.products[i]?.label).filter(Boolean) ?? [];
  return new Intl.ListFormat('en').format(labels);
}

/** Only the lead's explicit determination settles Products without an owner question. */
export function skipsProducts(s: State, project: Project): boolean {
  return !!project.importDiscovery?.some((part) => part.part === 'products' && part.singleProduct)
    && !productsRequest(s, project);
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

/** For a shared path, the first chosen product that holds it. Another chosen product that holds it too shows "Counted once". */
export function countedBy(products: readonly Product[], chosen: ReadonlySet<number>, path: string): number {
  return products.findIndex((p, i) => chosen.has(i) && p.paths.includes(path));
}
