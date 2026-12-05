import { expect, test } from '@playwright/test';
import { t } from '../src/texts/index';

test('the design approval texts have a whole sentence for one screen and for several', () => {
  expect(t('mocks.approve_all.count_screens_become_the_reference_for', { count: 1, name: 'Drawing project' }))
    .toBe('1 screen becomes the reference for Drawing project. The project moves to Plan, and the project lead starts a Planning team.');
  expect(t('mocks.approve_all.count_screens_become_the_reference_for', { count: 2, name: 'Drawing project' }))
    .toBe('2 screens become the reference for Drawing project. The project moves to Plan, and the project lead starts a Planning team.');
  expect(t('mocks.approve.design_note', { count: 1 })).toMatch(/^The screen is now the reference\. /);
  expect(t('mocks.approve.design_note', { count: 3 })).toMatch(/^The 3 screens are now the reference\. /);
});
