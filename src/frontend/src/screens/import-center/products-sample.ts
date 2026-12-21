// Sample products for the Products step in sample mode, where no server holds the Import lead's question.
// The shape is what `productsOf` makes from a real question. The sample repository holds three products.
// The unit that adds the sample import project may replace this file with its own data.
import type { Product } from './products-logic';

export interface SampleProduct extends Product { suggested: boolean }

export const SAMPLE_PRODUCTS: SampleProduct[] = [
  { label: 'Website', suggested: true, paths: ['apps/web', 'services/api', 'services/worker', 'packages/ui', 'packages/sdk'],
    reason: 'The Vite website in apps/web calls services/api, which hands slow work to services/worker. It draws on packages/ui and packages/sdk.' },
  { label: 'iOS app', suggested: false, paths: ['apps/ios', 'services/api', 'services/worker'],
    reason: 'The SwiftUI app in apps/ios calls the same services/api, and services/worker sends its notifications.' },
  { label: 'SDK library', suggested: true, paths: ['packages/sdk', 'services/api'],
    reason: 'packages/sdk is published as @orbit/sdk and wraps services/api.' },
];
