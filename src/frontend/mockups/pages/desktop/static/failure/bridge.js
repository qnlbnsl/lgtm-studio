// Stand-in: acknowledge actions locally without navigation or desktop side effects.
function desktopAction(button, action) {
  document.body.dataset.lastAction = action;
  const status = document.getElementById('stand-in-status');
  status.hidden = false;
  status.textContent = 'Desktop bridge stand-in: ' + button.textContent + ' requested. This sample stays open.';
}
