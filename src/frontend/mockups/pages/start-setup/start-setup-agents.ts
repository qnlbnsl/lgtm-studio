// Title: start-setup-agents — default
import { mount } from '../../records/start-setup';
await mount('start-setup-agents', 'default');
if (new URLSearchParams(location.search).get('walk') === 'home') {
  const { walkSetupHome } = await import('../../records/start-setup');
  await walkSetupHome();
  while (location.hash !== '#/home') await new Promise(resolve => setTimeout(resolve, 40));
  document.body.dataset.setupWalk = 'home';
}
