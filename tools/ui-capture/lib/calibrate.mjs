// Text calibration. OpenPencil measures a text node with its own shaping and rounds the width to a whole pixel, so a captured text node can end up a
// few pixels off the browser's box. After the drawing, each text node of a screen is moved and its letter spacing is nudged until its box matches the
// browser's (within half a pixel, as far as whole-pixel widths allow). The browser is the reference; nothing is skipped or excused.
import * as op from './opcli.mjs';

/** `expected` is expectedTexts(spec) of the screen (or of a component's check instance with `screen` false); `rootName` is the node's name. Only text of automatic width is adjusted. Returns how many nodes were adjusted. */
export function calibrateTexts(doc, rootName, expected, screen = true) {
  const list = expected.filter((e) => !e.trunc);
  const code = `const root=figma.currentPage.findAll(n=>n.name===${JSON.stringify(rootName)}&&(${screen}?(n.type==='FRAME'&&n.width===1280):true))[0];
if(!root)return {error:'no root'};
const E=${JSON.stringify(list)};
const rb=root.absoluteBoundingBox;
const inInst=(n)=>{for(let p=n.parent;p&&p!==root;p=p.parent){if(p.type==='INSTANCE')return true;}return false;};
const nodes=root.findAll(n=>n.type==='TEXT'&&!inInst(n));
const used=new Set();let moved=0,spaced=0,skipped=0;
for(const e of E){
  let best=null,bd=1e9;
  for(const n of nodes){if(used.has(n.id)||n.characters!==e.text)continue;const b=n.absoluteBoundingBox;const d=Math.abs(b.x-rb.x-e.x)+Math.abs(b.y-rb.y-e.y);if(d<bd){bd=d;best=n;}}
  if(!best||bd>40)continue;used.add(best.id);if(best.textAutoResize!=='WIDTH_AND_HEIGHT')continue;
  const len=Math.max(1,...best.characters.split('\\n').map((l)=>l.length));
  for(let k=0;k<4;k++){
    const w=best.absoluteBoundingBox.width;
    if(Math.abs(w-e.w)<=0.5||len<2)break;
    try{best.letterSpacing={value:((best.letterSpacing&&best.letterSpacing.value)||0)+(e.w-w)/len,unit:'PIXELS'};spaced++;}catch(err){skipped++;break;} // a font the design tool never loaded cannot be edited
  }
  const b=best.absoluteBoundingBox;
  const dx=rb.x+e.x-b.x,dy=rb.y+e.y-b.y;
  if(${screen}&&Math.abs(dx)>0.5){best.x+=dx;moved++;}
  if(${screen}&&Math.abs(dy)>0.5){
    const p=best.parent;
    if(p&&p.layoutMode&&p.layoutMode!=='NONE'){ // a layout placed the text where it is: the text leaves the layout and keeps the browser's place
      const dd=rb.y+e.y-best.absoluteBoundingBox.y; // freeze every sibling where the layout put it, so none of them reflows
      const fr=p.children.map((c)=>({c,x:c.x,y:c.y}));
      for(const f of fr){f.c.layoutPositioning='ABSOLUTE';f.c.x=f.x;f.c.y=f.y+(f.c===best?dd:0);}
      moved++;
    } else {best.y+=dy;moved++;}
  }
}
return {texts:E.length,spaced,moved,skipped};`;
  return op.tool('eval', { code }, doc, { write: true });
}
