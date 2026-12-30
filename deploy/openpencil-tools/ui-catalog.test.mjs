import assert from 'node:assert/strict';
import test from 'node:test';
import {catalog} from './ui-catalog.mjs';

test('A local index escapes imported names and points to each copy of a cross-file flow',()=>{
  const nodes=[
    {id:1,name:'Settings',children:[2]},
    {id:2,type:'SECTION',name:'Profile <script>',children:[3]},
    {id:3,name:'Ready & saved'},
    {id:4,name:'Home',children:[5]},
    {id:5,type:'SECTION',name:'Menu',children:[6]},
    {id:6,name:'Open'},
  ];
  const getNode=id=>nodes.find(n=>n.id===id);
  const graph={getPages:()=>[nodes[0],nodes[3]], getNode, getChildren:id=>getNode(id).children.map(getNode)};
  const manifest={
    files:['Settings','Home'].map(name=>({name,file:name+'.fig',components:2,bytes:128})),
    flows:[{fromFile:'Home.fig',fromStateId:6,sourceName:'<input>',toFile:'Settings.fig',toStateId:3}],
  };
  const html=catalog(graph,manifest,true);
  assert.match(html,/\.\/all.fig/);
  assert.match(html,/Profile &lt;script&gt; \/ Ready &amp; saved/);
  assert.match(html,/Home.fig">Menu \/ Open<\/a> · &lt;input&gt; → <a download href=".\/Settings.fig/);
  assert.doesNotMatch(html,/Profile <script>/);
  manifest.flows[0].toStateId=100;
  assert.throws(()=>catalog(graph,manifest,true),/Missing a screen/);
});
