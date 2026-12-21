// Page script for the settings screen.
export function components(lib) {
  lib.component('Button', { route: '#/settings', selector: 'button.btn.primary', variant: { Kind: 'Primary', Size: 'Default', State: 'Enabled' }, texts: { Label: 0 } });
  lib.component('Button', { route: '#/settings', selector: 'button.btn.primary', force: 'hover', variant: { Kind: 'Primary', Size: 'Default', State: 'Hover' }, texts: { Label: 0 } });
  lib.component('Button', { route: '#/settings', selector: 'button.btn:text-is("Deny")', variant: { Kind: 'Default', Size: 'Default', State: 'Enabled' }, texts: { Label: 0 } });
  lib.component('TextField', { route: '#/settings', selector: 'input.input.num-field', variant: { Size: 'Default', State: 'Enabled', Font: 'Sans' }, texts: { Value: 0 } });
  lib.component('TextField', { route: '#/settings', selector: 'input.input.mono.svc-font-name', variant: { Size: 'Default', State: 'Enabled', Font: 'Mono' }, texts: { Value: 0 } });
  lib.component('TextField', { route: '#/settings', selector: 'input.input[placeholder="Or type another answer"]', variant: { Size: 'Default', State: 'Placeholder', Font: 'Sans' }, texts: { Value: 0 } });
}
export function screens(lib) {
  lib.screen('Settings', { route: '#/settings', instances: lib.standardInstances, names: { '.sidebar, aside': 'Sidebar' } });
}
