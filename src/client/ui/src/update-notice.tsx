// The desktop's offer of a newer LGTM Studio. The owner takes it or puts it off.
import { useEffect, useState } from 'preact/hooks';
import { desktop, type DesktopUpdate } from './desktop';
import { Icon } from './lib';
import { t } from './texts';

export function UpdateNotice() {
  const [offer, setOffer] = useState<DesktopUpdate>();
  useEffect(() => {
    if (!window.studioDesktop) return;
    let heard = false;
    const stop = window.studioDesktop.listen(({ update }) => { heard = true; setOffer(update); });
    // A window that opened after the offer reads it once.
    void desktop('list').then(({ update }) => { if (!heard) setOffer(update as DesktopUpdate | undefined); });
    return stop;
  }, []);
  if (!offer) return null;
  return <div class="toast">
    <Icon name="download" size={15} />
    <span>{t(offer.installed ? 'app.update.installed' : 'app.update.available', { version: offer.version })}</span>
    <button type="button" class="btn sm primary" onClick={() => void desktop('update')}>{t(offer.installed ? 'app.update.restart' : 'app.update.download')}</button>
    <button type="button" class="btn sm" onClick={() => void desktop('later')}>{t('app.update.later')}</button>
  </div>;
}
