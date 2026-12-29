# The mockup list pages

These pages mount the unchanged website on invented local records.
Every source path below is relative to src/frontend/mockups/.
Each page chooses its route without requiring a query string.
The shared workspace and the host frame bridge supply the shell and self-contained frame documents.
The editor document visibly stands in for the OpenPencil editor service.

The table names the components drawn in the Design content, including shared controls from ui.tsx and lib.tsx. The surrounding application shell is common to every page. Empty table rows are native table cells rather than the Empty component. Loading and error text are native paragraphs rather than a Screens table.

| Page | State | Source | Shared product components |
| --- | --- | --- | --- |
| design-changes-compared.html | compared | pages/design-mockups/design-changes-compared.ts | ServerDesignTab, RefreshDesignButton, Icon, Changes, ComparisonFrame, ScaledFrame, ServerDesignFrame |
| design-changes-empty.html | empty | pages/design-mockups/design-changes-empty.ts | ServerDesignTab, RefreshDesignButton, Icon, Changes |
| design-changes.html | change list | pages/design-mockups/design-changes.ts | ServerDesignTab, RefreshDesignButton, Icon, Changes |
| design-components-demo.html | demo | pages/design-mockups/design-components-demo.ts | ServerDesignTab, RefreshDesignButton, Icon, Components, SourceLink, ServerDesignFrame |
| design-components-empty.html | empty | pages/design-mockups/design-components-empty.ts | ServerDesignTab, RefreshDesignButton, Icon, Components |
| design-components.html | component list | pages/design-mockups/design-components.ts | ServerDesignTab, RefreshDesignButton, Icon, Components, SourceLink |
| design-data-differs.html | differs | pages/design-mockups/design-data-differs.ts | ServerDesignTab, RefreshDesignButton, Icon, Data |
| design-data-empty.html | empty | pages/design-mockups/design-data-empty.ts | ServerDesignTab, RefreshDesignButton, Icon, Data |
| design-data.html | all fields | pages/design-mockups/design-data.ts | ServerDesignTab, RefreshDesignButton, Icon, Data |
| design-screen-comment-refused.html | comment-refused | pages/design-mockups/design-screen-comment-refused.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar |
| design-screen-compared.html | compared | pages/design-mockups/design-screen-compared.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar, ComparisonFrame, ScaledFrame |
| design-screen-editor.html | editor | pages/design-mockups/design-screen-editor.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar, Dialog |
| design-screen-frame-error.html | frame-error | pages/design-mockups/design-screen-frame-error.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar |
| design-screen-named-state.html | named-state | pages/design-mockups/design-screen-named-state.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar |
| design-screen-not-found.html | not-found | pages/design-mockups/design-screen-not-found.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Empty |
| design-screen-phone.html | phone | pages/design-mockups/design-screen-phone.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar |
| design-screen-repository.html | repository | pages/design-mockups/design-screen-repository.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, ChangingIn |
| design-screen.html | default screen | pages/design-mockups/design-screen.ts | ServerDesignTab, RefreshDesignButton, Icon, ScreenView, Back, Stage, Canvas, StageZoom, ZoomControls, ServerDesignFrame, Status, SourceLink, CommentItems, Avatar, OwnerAvatar |
| design-screens-approve.html | approve | pages/design-mockups/design-screens-approve.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, Status, CommentItems, Avatar, OwnerAvatar, Dialog |
| design-screens-approved.html | approved | pages/design-mockups/design-screens-approved.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, Status, CommentItems, Avatar, OwnerAvatar |
| design-screens-empty.html | empty | pages/design-mockups/design-screens-empty.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens |
| design-screens-error.html | error | pages/design-mockups/design-screens-error.ts | ServerDesignTab, RefreshDesignButton, Icon |
| design-screens-loading.html | loading | pages/design-mockups/design-screens-loading.ts | ServerDesignTab, RefreshDesignButton, Icon |
| design-screens-repository-flow.html | repository-flow | pages/design-mockups/design-screens-repository-flow.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, ChangingIn, RecordedRepositoryFlows, ServerDesignFrame |
| design-screens-repository.html | repository | pages/design-mockups/design-screens-repository.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, ChangingIn, RecordedRepositoryFlows |
| design-screens-request-changes.html | request-changes | pages/design-mockups/design-screens-request-changes.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, Status, CommentItems, Avatar, OwnerAvatar, Dialog |
| design-screens-thumbnail.html | thumbnail | pages/design-mockups/design-screens-thumbnail.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, Status, CommentItems, Avatar, OwnerAvatar, ScaledFrame, ServerDesignFrame |
| design-screens.html | project list | pages/design-mockups/design-screens.ts | ServerDesignTab, RefreshDesignButton, Icon, Screens, Status, CommentItems, Avatar, OwnerAvatar |

The record factory is records/design-mockups.ts.
The mounting and control helpers are pages/design-mockups/setup.mts.
Generated JavaScript is confined to site/assets/design-mockups/.

The frame-error state deliberately refuses its frame.
The loading and error states deliberately hold or refuse the record watch without an unanswered call.

The three repository pages have a valid invented inventory and checked harness sign-ins.
The shared factory leaves sign-in machine state unspecified; this team's record factory supplies checked states without editing shared.ts.
