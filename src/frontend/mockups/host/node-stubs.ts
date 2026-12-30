const forbidden = () => { throw new Error('Node test harness is unavailable in the in-page host'); };
export const expect = forbidden;
export const test = Object.assign(forbidden, { extend: () => test, use: forbidden });
export const serveAgentServer = forbidden, controlledAgentWatch = forbidden, serveWebsite = forbidden;
