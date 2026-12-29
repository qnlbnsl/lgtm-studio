import { workspace as sharedWorkspace } from './shared';
import { create } from '@bufbuild/protobuf';
import { RequestService, RequestSchema, RequestState, RequestOutcome, RequestAction, RequestDecision, RequestAnswerer, PermissionAskedSchema, RequestAnswerSchema } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { PreviewService } from '@lgtm/api/preview';
import { AgentService, AgentSchema, AgentRole, AgentState, AgentFailureReason, HarnessDescriptionSchema } from '@lgtm/api/agents';
import { WorkService } from '@lgtm/api/work';
import { ProjectService } from '@lgtm/api/projects';
import { FileService } from '@lgtm/api/checkouts';
import { SignInService, SignInSchema, SignInMachineState, SignInMachineSchema, RegistryCheckFailure } from '@lgtm/api/signins';
import { SettingsService } from '@lgtm/api/settings';
import { UsageService } from '@lgtm/api/usage';
import { TerminalService } from '@lgtm/api/terminals';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { displayRequest } from '../../../client/ui/src/server/requests';
export function question(id: string, multiple = false) {
  return create(RequestSchema, { id, projectId: 'console', agentId: 'console-lead', state: RequestState.OPEN, askedAt: timestampFromMs(Date.now()-60000),
    body: { case: 'question', value: { message: 'Choose the sample layout.', questions: [{ header: 'Layout', text: 'Where should the sample thread open?', multiple, ownText: true, options: [{ label: 'Beside the project', description: 'Keep the project visible.' }, { label: 'In its own page', description: 'Use the full width.' }] }] } } });
}
function createPermission(): any { return create(PermissionAskedSchema,{title:'Read the sample working tree', action:RequestAction.EXECUTE, subject:{case:'command',value:'git status'},folder:'/sample/work'}); }

const composerNames = ['normal', 'center', 'working', 'stopped', 'failed'];
const chatNames = ['full', 'compact', 'closed', 'promoting', 'without-composer'];
export function workspace() {
 const server = sharedWorkspace();
 server.answer(SignInService.method.listRegistryAgents, () => ({}));
 for (const id of ['full','compact','multiple','recommended','products']) {
   const r = question(id, id === 'multiple' || id === 'products');
   if (id === 'recommended') r.recommendation = 'Beside the project';
   if (id === 'products' && r.body.case === 'question') { r.body.value.importChoice='products'; r.body.value.suggestedOptions=[0]; }
   server.save(RequestService.method.watchRequests, r);
 }
 for (const kind of ['brief','card']) for (const state of kind==='brief'?['open','answered','cancelled']:['question','answered','cancelled','permission']) {
   const r=question(kind+'-'+state);
   if(kind==='brief') { r.recommendation='Beside the project'; r.rationale='The sample project stays visible while the thread is read.'; r.references=['src/sample/thread.tsx','sample/layout-notes.md']; }
   if(state==='permission') r.body={case:'permission',value:createPermission()};
   if(state==='answered'||state==='cancelled') {
     r.state=RequestState.CLOSED; r.closedAt=timestampFromMs(Date.now()-30000);
     r.outcome=state==='answered'?RequestOutcome.ANSWERED:RequestOutcome.WITHDRAWN;
     if(state==='answered') r.answer=create(RequestAnswerSchema,{by:RequestAnswerer.OWNER,answer:{case:'answers',value:{answers:[{options:[0],none:false}]}}});
   }
   server.save(RequestService.method.watchRequests,r);
 }
 server.answer(RequestService.method.answerRequest, ({requestId,answer}) => {
   const wireAnswer=answer.case==='accept'?{case:'accepted',value:true}:answer;
   server.change(RequestService.method.watchRequests, requestId, {
     state:RequestState.CLOSED, closedAt:timestampFromMs(Date.now()),
     outcome:answer.case==='decision'?(answer.value===RequestDecision.ALLOW?RequestOutcome.ALLOWED:RequestOutcome.DENIED):RequestOutcome.ANSWERED,
     answer:create(RequestAnswerSchema,{by:RequestAnswerer.OWNER,answer:wireAnswer}),
   });
   return {request:server.list<any>(RequestService.method.watchRequests).find(r=>r.id===requestId)};
 });
 const base=server.list<any>(AgentService.method.watchAgents).find(a=>a.id==='console-lead')!;
 for(const name of composerNames) server.save(AgentService.method.watchAgents,create(AgentSchema,{
   ...base,id:'composer-'+name,name:'Sample '+name,role:AgentRole.BUILDER,startedByAgentId:'console-lead',threadRevision:0n,
   state:name==='working'?AgentState.WORKING:name==='stopped'?AgentState.STOPPED:name==='failed'?AgentState.FAILED:AgentState.IDLE,
   activeTurn:name==='working'?1n:undefined,canResume:name==='stopped'||name==='failed',
   failure:name==='failed'?{reason:AgentFailureReason.START_TIMED_OUT,beforeStart:true}:undefined,
 }));
 for(const name of chatNames) server.save(AgentService.method.watchAgents,create(AgentSchema,{
   ...base,id:'chat-agent-'+name,chatId:'sample-chat-'+name,name:'Sample conversation',threadRevision:0n,state:name==='closed'?AgentState.STOPPED:AgentState.IDLE,canResume:name==='closed',activeTurn:undefined,
 }));
 server.answer(AgentService.method.resumeAgent,({agentId})=>{server.change(AgentService.method.watchAgents,agentId,{state:AgentState.IDLE,canResume:false,failure:undefined});return {turn:1n};});
 server.answer(AgentService.method.cancelReply,({agentId})=>{server.change(AgentService.method.watchAgents,agentId,{state:AgentState.IDLE,activeTurn:undefined});return {};});
 server.answer(AgentService.method.sendMessage,({agentId})=>{server.change(AgentService.method.watchAgents,agentId,{state:AgentState.WORKING,activeTurn:1n});return {turn:1n,item:1n};});
 for(const kind of ['off','refused','errored','unknown'])server.save(SignInService.method.watchSignIns,create(SignInSchema,{
   id:'standing-'+kind,name:'Sample '+kind,harness:'codex',enabled:kind!=='off',registryId:kind==='errored'?'sample-runtime':'',machines:[{runnerId:'studio',state:kind==='refused'||kind==='errored'?SignInMachineState.REFUSED:SignInMachineState.NOT_CHECKED,checkFailure:kind==='errored'?RegistryCheckFailure.RUNTIME:RegistryCheckFailure.UNSPECIFIED}],
 }));
 server.answer(SignInService.method.updateSignIn,({signInId,enabled})=>{server.change(SignInService.method.watchSignIns,signInId,{enabled});return {signIn:server.list<any>(SignInService.method.watchSignIns).find(s=>s.id===signInId)};});
 server.answer(SignInService.method.checkSignIn,({signInId})=>{server.change(SignInService.method.watchSignIns,signInId,{machines:[create(SignInMachineSchema,{runnerId:'studio',state:SignInMachineState.WORKS,description:create(HarnessDescriptionSchema,{signedIn:true}),checkedAt:timestampFromMs(Date.now())})]});return {};});
 resetTriggers();
 server.answer(FileService.method.repositorySetup,({checkout,action,actionTriggers})=>{
   const name=checkout?.place.case==='folderId'?checkout.place.value.replace('sample-',''):'approve';
   const before=triggerSnapshot(name);
   const next={...before,inventory:{...before.inventory}};
   if(action==='save_triggers')next.inventory.actionTriggers=actionTriggers;
   if(action==='approve_trigger')next.approvedTriggers=actionTriggers.map(trigger=>({trigger,revision:'abcdef1234567890',setupChanged:false}));
   if(action==='withdraw_trigger')next.approvedTriggers=[];
   triggerSnapshots.set(name,next);return next;
 });
 // Preview roles are offered for this demo, without creating a preview or running a test.
 server.use(router => { router.rpc(SessionService.method.getServer, () => ({ product:'lgtm-studio', version:'0.0.0-test', contract:WEB_CONTRACT, signedIn:true,
 services:[PreviewService,AgentService,WorkService,ProjectService,FileService,RequestService,SignInService,SettingsService,UsageService,TerminalService].map(s=>s.typeName) })); return [SessionService.method.getServer]; });
 return server;
}
export const merge = (conflicts: number | null, ok = true) => ({ source: 'demo/layout', target: 'main', evidence: { tests: {ok, value: '', sub: 'Sample checks'}, review: {ok, value: '', sub: 'Sample review'}, commits: 2, files: 3, add: 42, del: 8, conflicts } });
export const triggerData: any = { state: 'ready', mainCheckout: true, inventory: { summary: 'Sample setup', branch: 'main', head: 'abcdef1234567890', changed: false, studioWorkflows: [{path: '.lgtm/workflows/sample.json'}], actionTriggers: [] } };

// Additional read-only view fixtures extend the existing workspace.
export const threadRows = (a: any): any[] => [{key:'day',kind:'day',label:'Today'},{key:'mine',kind:'mine',text:{text:'Show the sample result.'},steps:{phase:'Plan',text:'First inspect the records. Then draft the sample. Finally review the result.'}},{key:'agent',kind:'agent',speaker:'sample',agent:a,name:'Sample lead',text:{text:'The sample is ready.'}},{key:'tool',kind:'tool',order:1,title:'Read sample',errored:false,raw:'Sample output\n'.repeat(30)},{key:'note',kind:'note',text:'Sample checkpoint'},{key:'working',kind:'working',text:'Preparing sample',typing:true,agent:a,name:'Sample lead'}];
export const contextAgent = (base: any, name: string, context?: number): any => ({...base,name:'Sample lead',harness:'codex',context:name==='target'?81:context,contextReading:context==null?undefined:{used:context*1000,window:100000},contextTarget:name==='target'?{tokens:80000,source:'project'}:undefined});
export const assignmentState = (s: any, agent: any, review: boolean): any => ({...s,tasks:[...s.tasks,{id:'sample-task',project:'console',owner:agent.id,state:'active',label:'S01-2',title:review?'Review the sample plan':'Build the sample thread'}]});
export const standingFor = (kind: string, rows: any[]): any => {
 const signIn=rows.find(s=>s.id==='standing-'+kind);
 const works=signIn && (kind==='off'?signIn.enabled:signIn.machines.some((m:any)=>m.state===SignInMachineState.WORKS));
 return {kind:works?'works':kind,harness:'codex',runnerId:'studio',multiple:false,usable:!!works,held:!works,...(signIn&&{signIn})};
};
const triggerSnapshots=new Map<string,any>();
function resetTriggers(){
 for(const name of ['approve','withdraw','save','locked']){
  const trigger={event:'studio:task_completed',workflow:'.lgtm/workflows/sample.json'};
  triggerSnapshots.set(name,{...triggerData,inventory:{...triggerData.inventory,changed:name==='locked',actionTriggers:name==='save'?[]:[trigger]},approvedTriggers:name==='withdraw'?[{trigger,revision:'abcdef1234567890',setupChanged:false}]:[]});
 }
}
export const triggerSnapshot=(name:string):any=>triggerSnapshots.get(name);
