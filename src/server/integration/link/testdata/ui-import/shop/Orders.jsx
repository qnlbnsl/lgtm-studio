if (location.pathname === '/') {
  document.body.append(Button(''))
  document.body.insertAdjacentHTML('beforeend',
    '<a id="orders" href="/receipt" style="display:block;width:96px;height:48px;background:#184080"></a>' +
    '<div data-name="duplicate" style="width:16px;height:16px;background:#184080"></div>'.repeat(2))
}
else if (location.pathname === '/button') document.body.append(Button())
else if (location.pathname === '/receipt') document.body.insertAdjacentHTML('beforeend',
  '<div id="status"></div>' +
  '<img width="16" height="16" alt="Receipt" src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=">' +
  '<svg width="16" height="16"><path d="M0 0 H16 V16 H0 Z" fill="#116622"/></svg>')
