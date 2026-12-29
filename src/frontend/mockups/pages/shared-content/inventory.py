import json,re
from pathlib import Path
root=Path('src/client/ui/src')
rows=[]
def add(slug,name,source,click,states,also=()):
 used=[]
 for p in root.rglob('*.tsx'):
  text=re.sub(r'/\*[\s\S]*?\*/|//[^\n]*', '', p.read_text())
  if p.name!=source and any(re.search(r'<'+re.escape(export)+r'(?=[\s/>])',text) for export in (name,*also)):
   used.append(str(p))
 out=[]
 for state in states:
  for theme,suffix in [('light','field'),('dark','dusk')]:
   d=dict(state,name=state['name']+'-'+suffix,route='/shared-'+slug+'.html?theme='+theme+'#/home')
   out.append(d)
 rows.append(dict(id='shared-'+slug,name=name,source_path=str(root/source),standIn=False,used_by=sorted(used),demo_click=click,states=out))
def s(name,selector,clicks=None,**extra):
 d=dict(name=name,selector='[data-state="'+name+'"] '+selector,**extra)
 if clicks:d['clicks']=clicks
 return d
def custom(name,selector,clicks=None,**extra):
 d=dict(name=name,selector=selector,**extra)
 if clicks:d['clicks']=clicks
 return d
add('menu','Menu','ui.tsx','[data-state="menu-start"] > button',[s('closed','> button'),s('disabled','> button')]+[s('menu-'+x,'.menu',['[data-state="menu-'+x+'"] > button']) for x in ['start','end','top','right']])
sizes=['default','narrow','wide','folder-picker','new-project','track','signin-wide','addons-sheet','model-editor','model-sheet','context','team-review-dialog','sm']
add('dialog','Dialog','ui.tsx','#open-default',[s('dialog-'+x,'.dialog',['#open-'+x]) for x in sizes])
add('toasts','Toasts','ui.tsx','#demo-click',[custom('success','[data-state="notifications"] .toast:not(.error)',['#demo-click']),custom('error','[data-state="notifications"] .toast.error',['#demo-click']),s('notifications','.toasts',['#demo-click'])])
add('resizer','Resizer','ui.tsx','#demo-click',[s(x,'.resizer',['[data-state="'+x+'"] .resizer'],hover='[data-state="'+x+'"] .resizer') for x in ['left','right','list']],also=('ListResizer',))
add('rich','Rich','ui.tsx','[data-state="active"] .cmd button',[s(x,'> .mc-prose') for x in ['active','inert']])
add('cited','Cited','ui.tsx','#demo-click',[s('citation','> p'),s('paragraphs','> .qc-part'),s('single-paragraph','> .qc-part')],also=('Paras',))
add('code-box','CodeBox','ui.tsx','[data-state="text"] .qc-copy',[s(x,'.qc-code') for x in ['text','children']])
add('tool-body','ToolBody','ui.tsx','[data-state="output"] button[aria-expanded]',[s('raw','.tool-line'),s('output','.tool-box'),s('diff','.tool-box'),custom('expanded','[data-state="output"] .tool-box',['[data-state="output"] button[aria-expanded]'])])
add('attachments','Attachments','ui.tsx','[data-state="draft"] .att-img:first-child .att-x',[s(x,'> .att') for x in ['draft','sent','working','original']])
add('diff-view','DiffView','agent-files.tsx','#demo-click',[s(x,'.af-diff') for x in ['changes','unchanged']])
add('code-editor','CodeEditor','editor.tsx','#demo-click',[s(x,'.fx-editor') for x in ['editable','read-only','linked-line','wrapped']])
add('folder-picker','FolderPickerDialog','folder-picker.tsx','#open-folders',[s(x,'.dialog',['#open-'+x]) for x in ['folders','empty','offline','loading','error','cut']])
Path('src/frontend/mockups/captures/shared-content.json').write_text(json.dumps(rows,indent=2)+'\n')
print(f'{len(rows)} components; {sum(len(r["states"]) for r in rows)} states; all source paths exist:',all(Path(r['source_path']).exists() for r in rows))
