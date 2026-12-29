// A portable, local index. It works from an extracted folder without a server.
const escape = text => String(text).replaceAll('&','&amp;').replaceAll('<','&lt;')
  .replaceAll('>','&gt;').replaceAll('"','&quot;');
const link = (file,name) => '<a download href="./'+encodeURIComponent(file)+'">'+escape(name)+'</a>';

export function catalog(graph,manifest,whole) {
  const states = new Map();
  const cards = manifest.files.map(file => {
    const page = graph.getPages().find(p=>p.name===file.name);
    const rows = graph.getChildren(page.id).map(section=>{
      if (section.type!=='SECTION') return '<div>'+escape(section.name)+'</div>';
      const children=graph.getChildren(section.id);
      for (const state of children) states.set(state.id,section.name+' / '+state.name);
      const names=children.map(n=>escape(n.name)).join(' · ');
      return '<details><summary>'+escape(section.name)+' <small>'+children.length+'</small></summary><p>'+names+'</p></details>';
    });
    const size = Math.ceil(file.bytes/1024);
    return '<article><h2>'+link(file.file,file.name)+'</h2><p>'+size+' KiB · '+file.components+' components</p>'+rows.join('')+'</article>';
  });
  const routes = manifest.flows.map(flow=>{
    const from=states.get(flow.fromStateId) ?? graph.getNode(flow.fromStateId)?.name;
    const to=states.get(flow.toStateId) ?? graph.getNode(flow.toStateId)?.name;
    if (!from || !to) throw Error('Missing a screen for a cross-file link');
    return '<li>'+link(flow.fromFile,from)+' · '+escape(flow.sourceName)+' → '+link(flow.toFile,to)+'</li>';
  });
  return `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Design files by area</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#f4f7f5;color:#152920;font:16px/1.55 system-ui}
main{max-width:1120px;margin:auto;padding:28px 20px}h1,h2,p{margin:0 0 .6em}
a{color:#075743;text-underline-offset:.2em}input{width:100%;padding:12px 14px;border-radius:8px;border:1px solid #84988e;font:inherit;margin:8px 0 20px}
section{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(300px,100%),1fr));gap:16px;align-items:start;margin-bottom:32px}
article{background:white;border-radius:10px;border:1px solid #ccd8d1;padding:18px}
summary{cursor:pointer;padding:5px 0}small{float:right}details{border-top:1px solid #dce5df}details p,article>p{font-size:14px;color:#40584e}
ul{padding-left:20px}li{margin-bottom:8px}a:focus-visible,summary:focus-visible{outline:3px solid #cc801c}
</style><main><h1>Design files by area</h1>
<p>Choose an area to download its drawing. Open it in OpenPencil. Expand a screen to see its states.</p>
<p>Each area includes the components it uses. Changes to these copies stay in that file.
${whole ? 'Use '+link('all.fig','the complete drawing')+' to edit across areas.' : 'Use the original drawing to edit across areas.'}</p>
<label for="find">Find an area, screen, state or connection</label>
<input type="search" id="find" autocomplete="off"><p role="status" id="status"></p>
<section>${cards.join('')}</section>
<h2>Connections between files</h2>
<p>Each link downloads the drawing that contains the named screen.</p>
<ul>${routes.join('')}</ul>
<script>
const search=document.getElementById('find'),cards=[...document.querySelectorAll('article')],routes=[...document.querySelectorAll('li')];
search.addEventListener('input',()=>{
 const q=search.value.toLowerCase().trim();
 const matches=node=>node.textContent.toLowerCase().includes(q);
 for(const card of cards){
   card.hidden=!matches(card);
   const all=matches(card.querySelector('h2'));
   for(const row of card.querySelectorAll('details')) row.hidden=!all&&!matches(row);
 }
 for(const row of routes) row.hidden=!matches(row);
 document.getElementById('status').textContent=cards.filter(c=>!c.hidden).length+' files and '+routes.filter(r=>!r.hidden).length+' connections';
});
</script></main></html>`;
}
