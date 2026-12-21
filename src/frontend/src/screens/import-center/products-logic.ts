// What the Products step reads: the products that the Import lead offered in its products question, which parts each holds,
// and which parts several products share. No state and no screen lives here.
//
// The Import lead asks the question with `ask_owner` and `import_choice: products`. Each option is one product, with a
// short label, a reason and the tracked paths of its components. The lead leaves retired and example products unchecked
// through `active_products`, which the question reports as its suggested options.
// When discovery establishes exactly one product, the lead records that on the project's Products assignment.
// In sample mode the same question is a sample request of the project, and an answer is kept on that request.
import type { Project, Request, State } from '../../types';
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
  request: Request;
  products: Product[];
  /** The indexes that the lead suggested. */
  suggested: number[];
  /** The indexes that the owner chose, once the question closed. */
  recorded: number[];
  /** The text that the owner answered with, when the answer holds one. */
  text: string;
  /** The header of the question. */
  header: string;
  /** True while the question waits for the owner. */
  open: boolean;
}

// Read the wire choice directly when the request comes from the server.
const recordOf = (request: Request) => (request as Partial<ServerRequest>).record;
function asked(request: Request): boolean {
  if (request.kind !== 'question') return false;
  const body = recordOf(request)?.body;
  return body ? body.case === 'question' && body.value.importChoice === 'products' : request.importChoice === 'products';
}

/** The products question of a project: the open one, else the newest that the owner answered. */
export function productsRequest(s: State, project: Project): Request | undefined {
  const all = s.requests.filter((r) => r.project === project.id && asked(r));
  return all.find((r) => r.status === 'open') ?? all.filter((r) => r.status === 'answered').sort((a, b) => b.createdAt - a.createdAt)[0];
}

function ofServer(request: Request, record: ServerRequest['record']): ProductsView | null {
  const body = record.body;
  const question = body.case === 'question' ? body.value.questions[0] : undefined;
  if (body.case !== 'question' || !question) return null;
  const open = request.status === 'open';
  const answer = record.answer?.answer;
  const given = answer?.case === 'answers' ? answer.value.answers[0] : undefined;
  return {
    request, open, header: question.header, suggested: [...body.value.suggestedOptions],
    products: question.options.map((o): Product => ({ label: o.label, reason: o.description, paths: [...o.componentPaths] })),
    recorded: open ? [] : [...(given?.options ?? [])], text: open ? '' : given?.text ?? '',
  };
}

function ofSample(request: Request): ProductsView {
  const options = request.options ?? [];
  const open = request.status === 'open';
  const text = open ? '' : request.answerOwnText ?? '';
  const selected = new Set(request.answerOptionIds);
  return {
    request, open, header: request.title, suggested: options.flatMap((o, i) => o.primary ? [i] : []),
    products: options.map((o): Product => ({ label: o.label, reason: o.note ?? '', paths: o.paths ?? [], roles: o.roles })),
    recorded: open ? [] : options.flatMap((o, i) => selected.has(o.id) ? [i] : []), text,
  };
}

/** What the lead's question holds. Null when the project has none. */
export function productsOf(s: State, project: Project): ProductsView | null {
  const request = productsRequest(s, project);
  if (!request) return null;
  const record = recordOf(request);
  return record ? ofServer(request, record) : ofSample(request);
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

/** The answer text of a sample answer, which names the chosen products. */
export const sampleAnswer = (products: readonly Product[], chosen: ReadonlySet<number>): string =>
  products.filter((_, i) => chosen.has(i)).map((p) => p.label).join(', ');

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
