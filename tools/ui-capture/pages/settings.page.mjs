// Page script for the settings screen.
export function components(lib) {
  lib.component('Button', { route: '#/settings', selector: 'button.btn.primary', variant: { Kind: 'Primary', Size: 'Default', State: 'Enabled' }, texts: { Label: 0 } });
  lib.component('Button', { route: '#/settings', selector: 'button.btn:text-is("Deny")', variant: { Kind: 'Default', Size: 'Default', State: 'Enabled' }, texts: { Label: 0 } });
  lib.component('TextField', { route: '#/settings', selector: 'input.input.num-field', variant: { Size: 'Default', State: 'Enabled' }, texts: { Value: 0 } });
}
export function screens(lib) {
  lib.screen('Settings', { route: '#/settings', instances: lib.standardInstances });
}
