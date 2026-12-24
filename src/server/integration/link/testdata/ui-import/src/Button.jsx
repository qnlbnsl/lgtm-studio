function Button(label = "1") {
  const button = document.createElement('button')
  button.innerHTML = '<span>' + label + '</span><span>+</span>'
  button.onclick = () => location.assign('CLICK_TARGET')
  return button
}
