import { website } from '../../host/runtime';
export async function mount(state: string) {
  const { designMockups } = await import('../../records/design-mockups');
  document.documentElement.dataset.state = state;
  await website(designMockups(state));
}
export async function control(selector: string) {
  for (let i = 0; i < 200; i++) {
    const el = document.querySelector<HTMLElement>(selector);
    if (el) return el;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('Missing sample control: ' + selector);
}
export async function clickText(text: string) {
  for (let i = 0; i < 200; i++) {
    const el = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(b => b.textContent?.trim() === text);
    if (el) { el.click(); return; }
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('Missing sample button: ' + text);
}

// Keep Studio's recorded address while open, then restore the product query before interaction.
export async function keepSampleAddress(route: string, query: string, openedSelector: string) {
  const productHash = '#' + route + '?' + query;
  const replaceHash = (hash: string) => {
    const address = new URL(location.href);
    address.hash = hash;
    history.replaceState(history.state, '', address.href);
  };
  for (let i = 0; i < 200; i++) {
    if (location.hash === productHash && document.querySelector(openedSelector)) {
      replaceHash('#' + route);
      const controller = new AbortController();
      const restore = () => {
        replaceHash(productHash);
        controller.abort();
      };
      for (const event of ['pointerdown', 'click', 'keydown']) {
        window.addEventListener(event, restore, { capture: true, signal: controller.signal });
      }
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('Sample state did not open: ' + query);
}
