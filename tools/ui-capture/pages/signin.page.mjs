// Page script for the sign-in screen. An agent writes this: which element is which component, which route is which screen.
export function components(lib) {
  lib.component('Button', { route: '#/login', selector: 'button.btn.primary.lg', variant: { Kind: 'Primary', Size: 'Large', State: 'Disabled' }, texts: { Label: 0 } });
  lib.component('TextField', { route: '#/login', selector: 'input.input.lg', variant: { Size: 'Large', State: 'Focused', Font: 'Sans' }, texts: { Value: 0 } });
}
export function screens(lib) {
  lib.screen('Sign in', { route: '#/login', instances: lib.standardInstances, names: { '.auth-card': 'Sign in card', 'main.auth': 'Sign in page' } });
}
