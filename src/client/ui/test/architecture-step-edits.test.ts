import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { ArchitectureFlowSchema, ArchitectureTourStopSchema } from '@lgtm/api/architecture';
import { h, render, type ComponentChild } from 'preact';
import { FlowStrip, TourStrip, type Editing } from '../src/screens/architecture/guide';

const settle = () => new Promise((done) => setTimeout(done, 20));
const stops = [
  create(ArchitectureTourStopSchema, { itemId: 'a:web', title: 'Where a person works', note: 'Every screen is here.' }),
  create(ArchitectureTourStopSchema, { itemId: 'a:server', title: 'Where requests arrive', note: 'One handler for each address.', correctionId: 'c1' }),
];
const flow = create(ArchitectureFlowSchema, {
  id: 'approve', title: 'Approve an import', origin: 'agent',
  steps: [{ itemId: 'f:web/review.tsx', label: 'Review screen', note: 'The person presses Approve.' }, { itemId: 'f:server/approve.go', label: 'Approval', note: 'The rule decides.' }],
});
const stepper = { total: 2, onStep: () => {}, onClose: () => {} };

describe('editing a stop of the tour and a step of a flow', () => {
  let root: HTMLDivElement;
  const draw = (node: ComponentChild) => render(node, root);
  const button = (text: string) => {
    const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === text || b.getAttribute('aria-label') === text);
    if (!found) throw new Error('No button ' + text);
    return found;
  };
  const type = (el: HTMLInputElement | HTMLTextAreaElement, text: string) => { el.value = text; el.dispatchEvent(new Event('input', { bubbles: true })); };

  beforeEach(() => { root = document.createElement('div'); document.body.append(root); });
  afterEach(() => { render(null, root); root.remove(); });

  it('saves the title and the note of a stop, and closes the form once the server took the edit', async () => {
    const onSave = vi.fn();
    const edit = (more: Partial<Editing> = {}): Editing => ({ onSave, ...more });
    draw(h(TourStrip, { stops, index: 0, onItem: () => {}, onFlow: () => {}, edit: edit(), ...stepper }));
    button('Edit this stop').click();
    await settle();
    const form = root.querySelector<HTMLFormElement>('form[aria-label="Edit stop 1"]')!;
    const title = form.querySelector<HTMLInputElement>('input')!;
    expect(title.value).toBe('Where a person works');
    type(title, ' ');
    await settle();
    expect(button('Save the stop').disabled).toBe(true);
    type(title, 'The screens');
    type(form.querySelector('textarea')!, 'Each screen asks the server.');
    await settle();
    form.requestSubmit();
    expect(onSave).toHaveBeenCalledWith({ title: 'The screens', note: 'Each screen asks the server.', item: null });
    // The form stays open while the edit is saved, and closes after.
    draw(h(TourStrip, { stops, index: 0, onItem: () => {}, onFlow: () => {}, edit: edit({ saving: true }), ...stepper }));
    await settle();
    expect(root.querySelector('form')).not.toBeNull();
    draw(h(TourStrip, { stops, index: 0, onItem: () => {}, onFlow: () => {}, edit: edit(), ...stepper }));
    // The form closes in an effect, which a busy machine runs later than a fixed wait.
    await vi.waitFor(() => expect(root.querySelector('form')).toBeNull());
  });

  it('marks an edited stop, offers to undo it, and says when edits are not applied', async () => {
    const onUndo = vi.fn();
    draw(h(TourStrip, { stops, index: 1, onItem: () => {}, onFlow: () => {}, edit: { onSave: () => {}, onUndo, lost: 2 }, ...stepper }));
    await settle();
    expect(root.textContent).toContain('Edited by you');
    expect(root.textContent).toContain('2 edits of the tour are not applied, because their stops are gone.');
    button('Undo my edit of this stop').click();
    expect(onUndo).toHaveBeenCalled();
  });

  it('saves the note of a step of a flow and keeps its item, and offers no edit without a way to save it', async () => {
    const onSave = vi.fn();
    draw(h(FlowStrip, { flow, index: 1, onItem: () => {}, onOpenSource: () => {}, edit: { onSave }, ...stepper }));
    button('Edit this step').click();
    await settle();
    const form = root.querySelector<HTMLFormElement>('form[aria-label="Edit step 2"]')!;
    expect(form.querySelector('[role="combobox"]')).not.toBeNull();
    const note = form.querySelector('textarea')!;
    expect(note.value).toBe('The rule decides.');
    type(note, 'x'.repeat(401));
    await settle();
    expect(button('Save the step').disabled).toBe(true);
    type(note, 'The rule refuses a late import.');
    await settle();
    form.requestSubmit();
    expect(onSave).toHaveBeenCalledWith({ title: '', note: 'The rule refuses a late import.', item: null });
    draw(h(FlowStrip, { flow, index: 1, onItem: () => {}, onOpenSource: () => {}, ...stepper }));
    await settle();
    expect([...root.querySelectorAll('button')].some((b) => b.textContent === 'Edit this step')).toBe(false);
  });
});
