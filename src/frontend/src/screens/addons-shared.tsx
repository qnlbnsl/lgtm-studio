// The small pieces that every Add-ons screen draws the same way: the icon of a kind and its name.
import { Icon } from '../lib';
import { t } from '../texts';

/** The icon of a kind of add-on. A kind the website does not know gets the generic plug. */
export function kindIconName(kind: string): string {
  switch (kind) {
    case 'voice': return 'megaphone';
    case 'widget': return 'gauge';
    case 'dashboard': return 'layout-dashboard';
    default: return 'plug';
  }
}

export function KindIcon({ kind, size = 16 }: { kind: string; size?: number }) {
  return <Icon name={kindIconName(kind)} size={size} />;
}

/** The name of a kind of add-on, as the filter and the cards say it. */
export function kindLabel(kind: string): string {
  switch (kind) {
    case 'control': return t('setup.addons.kind_control');
    case 'voice': return t('setup.addons.kind_voice');
    case 'widget': return t('setup.addons.kind_widget');
    case 'dashboard': return t('setup.addons.kind_dashboard');
    default: return kind;
  }
}
