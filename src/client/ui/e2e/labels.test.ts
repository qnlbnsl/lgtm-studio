import { expect, test } from '@playwright/test';
import { labelsIn } from '../src/labels';

// A post names sprints and tasks by label, and the board makes each label a link (issue 1627).
test('a label of the internal project ZZZ is a label, as are the codes of the sequence', () => {
  expect(labelsIn('LS-ZZZ-3 waits for LS-A01-12, AB-B07-1 and LSA-AA01-40.')).toEqual(['LS-ZZZ-3', 'LS-A01-12', 'AB-B07-1', 'LSA-AA01-40']);
  // A repository named "3D Engine" has the letters 3D (review round 1 of the four decisions, finding 7).
  expect(labelsIn('3D-ZZZ-3 and 3D-A01-4.')).toEqual(['3D-ZZZ-3', '3D-A01-4']);
  expect(labelsIn('LS-ZZ-3, LS-A1-2, ls-a01-3 and LS-A01- are not labels.')).toEqual([]);
});
