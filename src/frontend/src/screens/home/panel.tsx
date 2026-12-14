// The "Widgets" panel beside a command center. It lists the widgets on this command center and every other widget the
// person has, each with the add-on it comes from, and adds or removes them. A widget whose add-on is off is not listed.
import { useEffect, useRef, useState } from 'preact/hooks';
import { Icon, href } from '../../lib';
import type { ComponentChildren } from 'preact';
import { t as tx } from '../../texts';
import type { Entry as WidgetEntry } from './widgets';

/** Past this many widgets the panel offers a search. */
const SEARCH_FROM = 12;

export interface PanelProps {
  center: string;
  placed: WidgetEntry[];
  more: WidgetEntry[];
  busy: boolean;
  onAdd: (entry: WidgetEntry) => void;
  onRemove: (key: string) => void;
  onClose: () => void;
}

function Item({ entry, action }: { entry: WidgetEntry; action: ComponentChildren }) {
  return <li class="hc-item" data-key={entry.key}>
    <div class="hc-item-text">
      <b title={entry.name}>{entry.name}</b>
      <small title={entry.from}>{entry.from}</small>
    </div>
    {action}
  </li>;
}

export function WidgetsPanel({ center, placed, more, busy, onAdd, onRemove, onClose }: PanelProps) {
  const close = useRef<HTMLButtonElement>(null);
  const [q, setQ] = useState('');
  const body = useRef<HTMLDivElement>(null);
  // After Add or Remove, focus moves to the same widget's button in the other list, so the keyboard stays in the panel.
  const [follow, setFollow] = useState<string | null>(null);
  useEffect(() => {
    if (!follow) return;
    const button = [...(body.current?.querySelectorAll<HTMLElement>('.hc-item') ?? [])].find((item) => item.dataset.key === follow)?.querySelector('button');
    if (button && !button.hasAttribute('disabled')) { button.focus(); setFollow(null); }
  });
  // The panel takes focus when it opens and gives it back to the button that opened it.
  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    close.current?.focus();
    return () => { if (opener?.isConnected) opener.focus(); };
  }, []);
  const search = placed.length + more.length > SEARCH_FROM;
  const hit = (entry: WidgetEntry) => !q || `${entry.name} ${entry.from}`.toLowerCase().includes(q.toLowerCase());
  const shownPlaced = placed.filter(hit);
  const shownMore = more.filter(hit);
  return <aside class="hc-panel" aria-labelledby="hc-panel-title" onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); onClose(); } }}>
    <div class="hc-panel-head">
      <div class="hc-panel-titles">
        <span class="muted" title={center}>{center}</span>
        <h2 id="hc-panel-title">{tx('home.centers.widgets')}</h2>
      </div>
      <button type="button" class="icon-btn" ref={close} aria-label={tx('home.centers.close_widgets')} onClick={onClose}><Icon name="x" /></button>
    </div>
    {search && <div class="hc-panel-search search">
      <Icon name="search" size={14} />
      <input class="input" placeholder={tx('home.centers.search')} aria-label={tx('home.centers.search_widgets')} value={q} onInput={(e) => setQ(e.currentTarget.value)} />
    </div>}
    <div class="hc-panel-body" aria-busy={busy} ref={body}>
      <h3 class="hc-panel-group">{tx('home.centers.on_this', { n: shownPlaced.length })}</h3>
      <ul class="hc-items">
        {shownPlaced.map((entry) => <Item key={entry.key} entry={entry} action={
          <button type="button" class="btn sm ghost" disabled={busy} aria-label={tx('home.centers.remove', { name: entry.name })} onClick={() => { setFollow(entry.key); onRemove(entry.key); }}>
            {tx('home.centers.remove_short')}
          </button>} />)}
        {!shownPlaced.length && <li class="hc-item muted">{q ? tx('home.centers.no_match') : tx('home.centers.none_yet')}</li>}
      </ul>
      <h3 class="hc-panel-group">{tx('home.centers.more', { n: shownMore.length })}</h3>
      <ul class="hc-items">
        {shownMore.map((entry) => <Item key={entry.key} entry={entry} action={
          <button type="button" class="btn sm" disabled={busy} aria-label={tx('home.centers.add_name', { name: entry.name })} onClick={() => { setFollow(entry.key); onAdd(entry); }}>
            <Icon name="plus" size={14} />{tx('home.centers.add')}
          </button>} />)}
        {!shownMore.length && <li class="hc-item muted">{q ? tx('home.centers.no_match') : tx('home.centers.all_placed')}</li>}
      </ul>
    </div>
    <div class="hc-panel-foot">
      <a class="btn" href={href('/settings?section=addons')}><Icon name="package" size={14} />{tx('home.centers.get_more')}</a>
    </div>
  </aside>;
}
