// The Map view: the codebase map of the project, built by an agent with Floorplan.
// The page is an agent's output. It is read from a short-lived address and shown in a sandboxed
// frame, so it can never read the owner's session.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { MapService } from '@lgtm/api/map';
import { Icon, ago, store, update, uid, useKey, useNow } from '../lib';
import * as act from '../actions';
import * as server from '../server/sync';
import { offers } from '../server/api';
import { keyedCall, placeOf } from './browser';
import type { Project, State } from '../types';
import { t } from '../texts';

/** True when the server answers the codebase map of a project or a repository. */
export const mapsOffered = (): boolean => offers(MapService.typeName);

type MapProps = { s: State; project: Project };
export function MapTab(props: MapProps) {
  const scope = server.captureSession();
  const key = useMemo(() => uid('map'), [props.s, props.project.id, scope]);
  return <MapView key={key} {...props} scope={scope} />;
}

function MapView({ s, project, scope }: MapProps & { scope: server.SessionScope | null }) {
  const current = () => store.state === s && !!scope?.isCurrent();
  // A map is a wide drawing, so the view can take the whole window, as the board can.
  const focus = !!s.ui.focus;
  useKey((e) => { if (e.key === 'Escape' && store.state.ui.focus && !store.state.dialog) update((st) => { st.ui.focus = false; }); }, []);
  const [map, setMap] = useState<server.MapView | null>(null);
  const [error, setError] = useState('');
  const [frame, setFrame] = useState<server.MapFrame | null>(null);
  const now = useNow();
  useEffect(() => server.watchMap(project.id, (m) => { setMap(m); setError(''); }, setError), [project.id]);

  // A page is opened once for each version of the map. The address is given back when the view closes.
  const version = map?.state === 'ready' ? map.modifiedAt : 0;
  useEffect(() => {
    setFrame(null);
    if (!version || !scope?.isCurrent()) return undefined;
    let closed = false; let opened: server.MapFrame | null = null;
    const release = (id: string) => { if (scope.isCurrent()) void server.releaseMap(id); };
    server.openMap(project.id).then((f) => {
      if (closed || !current()) release(f.id);
      else { opened = f; setFrame(f); }
    }, (e) => { if (!closed && current()) setError(server.reason(e)); });
    return () => { closed = true; if (opened) release(opened.id); };
  }, [project.id, version]);

  const build = () => {
    void keyedCall(scope, 'build-map:' + project.id, (c, o) => c.maps.buildMap(placeOf(project.id), o))
      .catch((e) => { if (current()) act.toast(server.reason(e), 'error'); });
  };
  if (error && !map) return <div class="map"><div class="map-none"><Icon name="triangle-alert" size={20} class="error-text" /><strong>{error}</strong></div></div>;
  if (!map) return <div class="map" aria-busy="true" />;

  if (map.state === 'none') {
    return <div class="map">
      <div class="map-none" data-empty>
        <Icon name="network" size={22} class="faint" />
        <strong>{map.building ? t('map.map_tab.drawing_the_architecture') : t('map.map_tab.no_architecture_diagram')}</strong>
        {map.building
          ? <span class="map-busy" role="status"><Icon name="loader-circle" size={14} class="auth-spin" />{t('map.map_tab.an_agent_is_reading_the_code')}</span>
          : <button type="button" class="btn primary" onClick={build}>{t('map.map_tab.draw_the_architecture')}</button>}
      </div>
    </div>;
  }

  // The map's own page counts its files and lines, so this line says only how old the map is. The counts are its tip.
  const built = map.facts?.generatedAt || map.modifiedAt;
  const counts = [map.facts?.files !== undefined && t('map.map_tab.files', { count: map.facts.files, n: map.facts.files.toLocaleString('en') }), map.facts?.lines !== undefined && t('map.map_tab.lines', { count: map.facts.lines, n: map.facts.lines.toLocaleString('en') })].filter(Boolean).join(', ');
  return <div class="map">
    <div class="map-bar">
      <span class="map-facts" data-tip={counts || undefined}>{(ago(built, now) === 'now') ? t('map.map_tab.built_just_now') : t('map.map_tab.built_ago', { ago: ago(built, now) })}</span>
      {error && <span class="error-text truncate" role="alert">{error}</span>}
      <span class="grow" />
      <button type="button" class="btn sm" disabled={map.building} onClick={build}>
        {map.building ? <><Icon name="loader-circle" size={14} class="auth-spin" />{t('map.map_tab.updating')}</> : <><Icon name="refresh-cw" size={14} />{t('map.map_tab.update')}</>}
      </button>
      <button type="button" class="btn icon" aria-pressed={focus} aria-label={focus ? t('map.map_tab.leave_focus') : t('map.map_tab.focus_on_the_diagram')} data-tip={focus ? t('map.map_tab.leave_focus_esc') : t('map.map_tab.focus')} data-tip-side="left" onClick={() => update((st) => { st.ui.focus = !st.ui.focus; })}>
        <Icon name={focus ? 'minimize-2' : 'maximize-2'} size={14} />
      </button>
      {frame && !frame.url.startsWith('data:') && <a class="icon-btn" href={frame.url} target="_blank" rel="noopener noreferrer" aria-label={t('map.map_tab.open_the_diagram_in_a_new')} data-tip={t('map.map_tab.open_in_a_new_tab')} data-tip-side="left">
        <Icon name="external-link" size={15} />
      </a>}
    </div>
    {frame && <iframe key={frame.id} class="map-frame" src={frame.url} title={t('map.map_tab.architecture_of_name', { name: project.name })} sandbox="allow-scripts allow-popups" referrerpolicy="no-referrer" />}
  </div>;
}
