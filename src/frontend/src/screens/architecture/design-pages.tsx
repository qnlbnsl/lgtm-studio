// The pages of the Design view that are whole tools: Browser, Previews and Architecture.
//
// This list is the one place where such a page is added to the Design view. The owner decided on 2026-12-15 that
// Architecture is built in, and that a later plugin mechanism needs one known place to contribute a tab. This file
// is that place. It is a plain list. It loads nothing, and it is no plugin mechanism.
//
// A page of this list fills the pane below the row of Design pages. It reads its own data, and it takes no mockup
// record of the Design view. The pages that show mockup records (Screens, Changes, Components, Data and the design
// file) stay in `ServerDesignTab` in ../mocks.tsx, because they share one watch.
//
// Adding a page takes three steps today:
// 1. Add an entry to `DESIGN_PAGES` below.
// 2. Add its identifier to the Design addresses that the router accepts, in ../repo.tsx and ../../app.tsx.
//    The router rejects an address below a page, so a page keeps its state in the query string.
// 3. Add the move to design/flows.md.
// A plugin mechanism would do the first two steps from a manifest.
//
// The list behaves the same in every deployment mode, because `offered` asks the connected server.
import type { ComponentChildren } from 'preact';
import { t } from '../../texts';
import type { Project, Route, State } from '../../types';
import { BrowserPage, previewsOffered } from '../browser';
import { MapTab, mapsOffered } from '../map';

/** What the Design view gives a page: the store, the project or the main checkout of a repository, and the address. */
export interface DesignPageProps {
  s: State;
  place: Project;
  route: Route;
  /** The address of the Design view, such as `/r/<repository>/design`. */
  base: string;
}

export interface DesignPage {
  /** The last part of the page's address, as in `design/<id>`. */
  id: string;
  /** The name in the row of Design pages. It is a function, so that the catalog of texts is read when the row is drawn. */
  label: () => string;
  /** True when the connected server, or the desktop window, can show the page for this place. */
  offered: (place: Project) => boolean;
  render: (props: DesignPageProps) => ComponentChildren;
  /** The pages of one group stand together in the row, with a separator before the first of them. */
  group: 'product' | 'code';
  /** True when the page hides the row of Design pages while the person focuses on it. */
  hidesRowInFocus?: boolean;
}

export const DESIGN_PAGES: readonly DesignPage[] = [
  {
    id: 'browser', group: 'product', label: () => t('mocks.repository_tabs.browser'),
    offered: () => !!window.studioBrowser,
    render: ({ s, place, route }) => <BrowserPage s={s} project={place} route={route} />,
  },
  {
    id: 'previews', group: 'product', label: () => t('browser.preview_settings.previews'),
    offered: () => previewsOffered(),
    render: ({ s, place, route }) => <BrowserPage s={s} project={place} route={route} />,
  },
  {
    id: 'architecture', group: 'code', label: () => t('mocks.repository_tabs.architecture'), hidesRowInFocus: true,
    offered: () => mapsOffered(),
    render: ({ s, place }) => <MapTab s={s} project={place} />,
  },
];

/**
 * A page of the list by its identifier. A Design view that draws its own row of pages, such as the sample of the
 * website, mounts the page through this function, so that every Design view shows the same page.
 */
export const designTool = (id: string): DesignPage | undefined => DESIGN_PAGES.find((page) => page.id === id);

/** The pages of the list that this place can show, in the order of the row. */
export function designPages(place: Project): DesignPage[] {
  return DESIGN_PAGES.filter((page) => page.offered(place));
}
