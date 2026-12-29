// Demo stand-in: send later statuses through the same bridge as the desktop app.
for (const state of ['starting', 'ready', 'debug']) {
  document.getElementById(`demo-${state}`).addEventListener('click', () => {
    // Demo stand-in: repeat the mark event in case it preceded the preload listener.
    if (state === 'ready') window.dispatchEvent(new Event('mark-visible'));
    window.desktopStandIn.setStatus(state);
  });
}
