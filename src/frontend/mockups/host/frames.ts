import { gap } from './runtime';
const prefix = 'https://frames.invalid/';
const documents = new Map<string, string>();
let installed = false;
export function sampleFrame(name: string, html: string) {
  documents.set(encodeURIComponent(name), html);
  installFrames();
  return prefix + encodeURIComponent(name);
}
export function installFrames() {
  if (installed) return;
  installed = true;
  const src = Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype, 'src')!;
  const setAttribute = Element.prototype.setAttribute;
  function address(value: string) {
    if (!value.startsWith(prefix)) {
      if (!/^(data:|blob:|about:)/i.test(value)) gap('frame ' + value);
      return value;
    }
    const name = value.slice(prefix.length);
    let html = documents.get(name);
    if (html === undefined) {
      gap('frame ' + decodeURIComponent(name));
      html = '<!doctype html><p>Unanswered sample frame</p>';
    }
    return 'data:text/html;charset=utf-8,' + encodeURIComponent(html);
  }
  Object.defineProperty(HTMLIFrameElement.prototype, 'src', { ...src, set(value: string) { src.set!.call(this, address(String(value))); } });
  Element.prototype.setAttribute = function(name: string, value: string) {
    return setAttribute.call(this, name, this instanceof HTMLIFrameElement && name.toLowerCase() === 'src' ? address(String(value)) : value);
  };
}
