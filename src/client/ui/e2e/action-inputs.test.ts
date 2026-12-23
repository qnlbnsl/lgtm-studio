import { expect, test } from '@playwright/test';
import { sampleActionFiles, sampleDispatchPath } from '../../../mock-server/src/workflow-sample';
import { dispatchDefault, dispatchValues } from '../src/server/action-inputs';

test('Dispatch fields preserve typed defaults and send typed form values', () => {
  const fields = sampleActionFiles.find(({ path }) => path === sampleDispatchPath)!.dispatchInputs;
  expect(fields.map(dispatchDefault)).toEqual(['', 'preview', 'true', '0', '']);

  const form = new FormData();
  form.set('version', '002');
  form.set('channel', '');
  form.set('dry_run', 'false');
  form.set('replicas', '0');
  form.set('target', '');
  form.set('extra', 'ignored');
  expect(dispatchValues(fields, form)).toEqual({ version: '002', dry_run: false, replicas: 0 });

  form.set('channel', 'stable');
  form.set('target', 'preview');
  form.set('replicas', '-0.5');
  expect(dispatchValues(fields, form)).toEqual({ version: '002', channel: 'stable', dry_run: false, replicas: -0.5, target: 'preview' });
});
