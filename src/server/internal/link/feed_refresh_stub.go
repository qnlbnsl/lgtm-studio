package link

import "context"

// UseFeedRefresh is a staged declaration of item 4 of the Link plan, so that the parts that read it compile.
// It reports false until item 4 sets its private context marker.
func UseFeedRefresh(context.Context) bool { return false }
