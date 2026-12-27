// The repository Actions sample used by the website's contract fixture.
import { create } from '@bufbuild/protobuf';
import { ValueSchema } from '@bufbuild/protobuf/wkt';
import { ActionFileSchema, RunState } from '@lgtm/api/actions';

export const sampleCheckPath = '.github/workflows/check.yml';
export const sampleDispatchPath = '.github/workflows/publish.yml';

export const sampleActionFiles = [
  {
    path: sampleCheckPath, name: 'Check',
  },
  {
    path: '.github/workflows/cloud.yml', name: 'Cloud deployment', unsupported: ['jobs.deploy.environment'], manualUnavailable: true,
  },
  {
    path: sampleDispatchPath, name: 'Publish',
    dispatchInputs: [
      { name: 'version', type: 'string', required: true, description: 'The version to publish.' },
      { name: 'channel', type: 'choice', description: 'The release channel.', options: ['preview', 'stable'],
        defaultValue: create(ValueSchema, { kind: { case: 'stringValue', value: 'preview' } }) },
      { name: 'dry_run', type: 'boolean',
        defaultValue: create(ValueSchema, { kind: { case: 'boolValue', value: true } }) },
      { name: 'replicas', type: 'number',
        defaultValue: create(ValueSchema, { kind: { case: 'numberValue', value: 0 } }) },
      { name: 'target', type: 'environment' },
    ],
  },
].map((file) => create(ActionFileSchema, file));

export const sampleActionRuns = [
  { id: 'running-check', path: sampleCheckPath, name: 'Running check', state: RunState.RUNNING },
  { id: 'queued-check', path: sampleCheckPath, name: 'Queued check', state: RunState.QUEUED },
  { id: 'passed-check', path: sampleCheckPath, name: 'Passed check', state: RunState.PASSED },
];
