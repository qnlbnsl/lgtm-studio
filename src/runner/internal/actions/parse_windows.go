package actions

import "os"

// Windows uses the root's confined open and readRegular's file identity
// check. Unix nonblocking and no-follow flags have no Windows equivalent.
const workflowReadFlags = os.O_RDONLY
