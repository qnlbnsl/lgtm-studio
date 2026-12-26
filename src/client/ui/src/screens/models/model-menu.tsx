import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { ModelEditorChoice, ModelGuideCell, ModelSelection } from '@lgtm/api/model_defaults';
import { Icon } from '../../lib';
import { modelName } from '../../model-policy';
import { harnessName, nearestEffort, sameModel } from './projection';
import { t } from '../../texts';

export function HarnessTag({ harness }: { harness: string }) {
  return <span class="model-harness" title={harnessName(harness)} aria-hidden="true">{({ claude: 'CC', codex: 'CX', antigravity: 'AG', cursor: 'CU' } as Record<string, string>)[harness] ?? harness.slice(0, 2).toUpperCase()}</span>;
}
export function ModelMenu({ selection, choices, guide, index, readOnly, disabled, onChange }: {
  selection?: ModelSelection; choices: ModelEditorChoice[]; guide: ModelGuideCell[]; index: number;
  readOnly: boolean; disabled: boolean; onChange: (selection: ModelSelection) => void;
}) {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ left: number; top: number; width: number; maxHeight: number }>();
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const id = useId();
  const models = new Map<string, ModelEditorChoice[]>();
  for (const choice of choices) if (choice.selection) {
    const key = `${choice.selection.harness}/${choice.selection.modelId}`;
    models.set(key, [...models.get(key) ?? [], choice]);
  }
  if (selection && !models.has(`${selection.harness}/${selection.modelId}`)) models.set(`${selection.harness}/${selection.modelId}`, []);
  const entries = [...models.entries()];
  const harnesses = [...new Set(entries.map(([key]) => key.split('/')[0]!))];
  const close = (focus = false) => { setOpen(false); setPos(undefined); if (focus) trigger.current?.focus(); };
  useLayoutEffect(() => {
    if (!open || !menu.current || !trigger.current) return;
    const place = () => {
      const button = trigger.current!.getBoundingClientRect();
      const panel = trigger.current!.closest<HTMLElement>('.model-panel, .model-sheet');
      const bounds = panel?.getBoundingClientRect();
      const viewport = visualViewport;
      const leftEdge = Math.max(bounds?.left ?? 0, viewport?.offsetLeft ?? 0) + 8;
      const rightEdge = Math.min(bounds?.right ?? innerWidth, (viewport?.offsetLeft ?? 0) + (viewport?.width ?? innerWidth)) - 8;
      const width = Math.min(320, rightEdge - leftEdge, Math.max(180, rightEdge - button.left));
      const left = Math.max(leftEdge, Math.min(button.left, rightEdge - width));
      const topEdge = Math.max(8, viewport?.offsetTop ?? 0);
      const footer = panel?.querySelector<HTMLElement>('.model-save-bar, .dialog-foot')?.getBoundingClientRect();
      const bottomEdge = Math.min((viewport?.offsetTop ?? 0) + (viewport?.height ?? innerHeight), footer?.top ?? innerHeight) - 8;
      const below = Math.max(0, bottomEdge - button.bottom - 4);
      const above = Math.max(0, button.top - topEdge - 4);
      const height = Math.min(440, menu.current!.scrollHeight + 2);
      const upward = height > below && above > below;
      const maxHeight = Math.min(440, upward ? above : below);
      setPos({ left, width, maxHeight, top: upward ? button.top - Math.min(height, maxHeight) - 4 : button.bottom + 4 });
    };
    place();
    const observer = new ResizeObserver(place);
    observer.observe(menu.current);
    observer.observe(trigger.current);
    const scroll = (event: Event) => { if (!menu.current?.contains(event.target as Node)) place(); };
    addEventListener('resize', place);
    document.addEventListener('scroll', scroll, true);
    visualViewport?.addEventListener('resize', place);
    return () => { observer.disconnect(); removeEventListener('resize', place); document.removeEventListener('scroll', scroll, true); visualViewport?.removeEventListener('resize', place); };
  }, [open]);
  useLayoutEffect(() => {
    if (!open || !pos || !menu.current) return;
    const selected = menu.current.querySelector<HTMLElement>('[aria-checked="true"]:not(:disabled)') ?? menu.current.querySelector<HTMLElement>('[role="menuitemradio"]:not(:disabled)');
    (selected ?? menu.current).focus();
  }, [open, !!pos]);
  useEffect(() => {
    if (!open) return;
    const away = (event: PointerEvent) => {
      if (!menu.current?.contains(event.target as Node) && !trigger.current?.contains(event.target as Node)) close();
    };
    const key = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); event.stopImmediatePropagation(); close(true); return; }
      if (event.key === 'Tab') { close(true); return; }
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
      event.preventDefault(); event.stopImmediatePropagation();
      const items = [...menu.current?.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]:not(:disabled)') ?? []];
      const at = items.indexOf(document.activeElement as HTMLButtonElement);
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 :
        (at + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
      items[next]?.focus();
    };
    document.addEventListener('pointerdown', away, true); document.addEventListener('keydown', key, true);
    return () => { document.removeEventListener('pointerdown', away, true); document.removeEventListener('keydown', key, true); };
  }, [open]);
  const content = selection ? <><HarnessTag harness={selection.harness} /><strong>{modelName(selection.harness, selection.modelId)}</strong></> : <strong>{t('models.model_menu.model_menu.no_model_set')}</strong>;
  if (readOnly) return <div class="model-choice-model">{content}</div>;
  return <>
    <button ref={trigger} type="button" class="model-choice-model" disabled={disabled} aria-haspopup="menu" aria-expanded={open} aria-controls={open ? id : undefined}
      aria-label={selection ? t('models.model_menu.model_menu.choice_index_model_name_on_harness', { index: index + 1, model_name: modelName(selection.harness, selection.modelId), harness_name: harnessName(selection.harness) }) : t('models.model_menu.model_menu.choice_index_no_model_set_change', { index: index + 1 })} onClick={() => setOpen(!open)}>
      {content}<Icon name="chevron-down" size={14} />
    </button>
    {open && <div id={id} ref={menu} class="menu model-menu" role="menu" aria-label={t('models.model_menu.model_menu.model_for_choice_index', { index: index + 1 })} tabIndex={-1}
      style={pos ? { left: `${pos.left}px`, top: `${pos.top}px`, width: `${pos.width}px`, maxHeight: `${pos.maxHeight}px` } : { visibility: 'hidden' }}>
      {harnesses.map((harness) => <div role="group" aria-label={harnessName(harness)} key={harness}>
        <div class="menu-label">{harnessName(harness)}</div>
        {entries.filter(([key]) => key.startsWith(harness + '/')).map(([key, offered]) => {
          const candidate = offered[0]?.selection ?? selection!;
          const allowed = nearestEffort(offered, selection);
          const current = sameModel(candidate, selection);
          const pick = guide.some((g) => sameModel(g.best?.selection, candidate));
          const reason = !offered.length ? t('models.model_menu.model_menu.saved_choice_currently_unavailable') : offered.find((c) => !c.allowed)?.unavailableReason || t('models.model_menu.model_menu.unavailable_for_this_work');
          return <button key={key} type="button" role="menuitemradio" class="menu-item model-menu-item" aria-checked={current} disabled={!allowed}
            aria-label={[modelName(harness, candidate.modelId), candidate.modelId, pick && t('models.model_menu.model_menu.studio_s_pick'), !allowed && reason].filter(Boolean).join(' · ')}
            onClick={() => { if (allowed) { onChange(allowed); close(true); } }}>
            <span class="model-menu-title"><span>{modelName(harness, candidate.modelId)}</span>{pick && <small>{t('models.model_menu.model_menu.studio_s_pick')}</small>}{current && <Icon name="check" size={14} />}</span>
            <span class={allowed ? 'model-menu-id' : 'model-menu-reason'}>{allowed ? candidate.modelId : reason}</span>
          </button>;
        })}
      </div>)}
    </div>}
  </>;
}
