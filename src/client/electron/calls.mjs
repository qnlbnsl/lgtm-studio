// The calls of the web contract that this desktop makes. The packaged desktop carries no generated
// code, so calls.test.mjs holds every name here to the generated service descriptors.
const service = name => 'lgtm.v1.' + name;
export const projectService = service('ProjectService');

const call = (name, method) => '/' + service(name) + '/' + method;
export const getServer = call('SessionService', 'GetServer');
export const signIn = call('SessionService', 'SignIn');
export const signOut = call('SessionService', 'SignOut');
export const watchRunners = call('RunnerService', 'WatchRunners');
export const approveRunner = call('RunnerService', 'ApproveRunner');
export const recheckLocalAccounts = call('RunnerService', 'RecheckLocalAccounts');
export const watchAgents = call('AgentService', 'WatchAgents');
export const requestHandoff = call('AgentService', 'RequestHandoff');
export const stopAgent = call('AgentService', 'StopAgent');
export const watchTerminals = call('TerminalService', 'WatchTerminals');
export const watchRepositories = call('ProjectService', 'WatchRepositories');
export const watchTestRuns = call('TestService', 'WatchTestRuns');
export const stopTestRun = call('TestService', 'StopTestRun');
export const getGitStatus = call('GitService', 'GetGitStatus');
export const readBrowserPage = call('BrowserForwardService', 'ReadBrowserPage');

// The voice route is a socket beside the contract, so no descriptor names it.
export const voiceCall = call('Voice', 'Call');
