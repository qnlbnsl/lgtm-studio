The table lists the components and controls actually drawn in the Design content of each state.
The surrounding application shell is common to every page.
The no-file, no-previews and failure panels use native markup, not the Empty component from ui.tsx.
The single-preview records draw a native title span rather than Menu.
The file pickers draw Menu triggers; their popup lists appear only when opened.

| Page | State | Source path | Shared product components |
| --- | --- | --- | --- |
| design-file.html | Recorded flows | src/frontend/mockups/pages/design-product/design-file.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls, FlowSheet; category and screen menus, refresh, editor, source disclosure, flow buttons and zoom controls |
| design-file-flow-open.html | Opened flow sample | src/frontend/mockups/pages/design-product/design-file-flow-open.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls, FlowSheet, ServerDesignFrame; opened flow frame and zoom controls |
| design-file-components.html | Component matrix | src/frontend/mockups/pages/design-product/design-file-components.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls; native component matrix table and demo-path paragraph |
| design-file-palette.html | Palette tokens | src/frontend/mockups/pages/design-product/design-file-palette.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls; native token comparison table |
| design-file-no-file.html | No design file | src/frontend/mockups/pages/design-product/design-file-no-file.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls; Create and Import buttons, native No flows paragraph |
| design-file-warnings.html | Uncommitted changes and missing font | src/frontend/mockups/pages/design-product/design-file-warnings.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls, FlowSheet; native uncommitted badge and missing-font status |
| design-file-editor.html | Editor dialog | src/frontend/mockups/pages/design-product/design-file-editor.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls, FlowSheet, Dialog, ServerDesignFrame; modal close button and interactive editor frame |
| design-file-loading.html | Waiting for the design record | src/frontend/mockups/pages/design-product/design-file-loading.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon; disabled Create and Import buttons and native Loading status paragraph |
| design-file-error.html | Refused design record | src/frontend/mockups/pages/design-product/design-file-error.ts | ServerDesignTab, ServerRepoDesign, PickMenu, Menu, RefreshDesignButton, Icon, ServerDesignCanvas, Canvas, ZoomControls; Create and Import buttons, native error alert and No flows paragraph |
| design-browser.html | Empty address start | src/frontend/mockups/pages/design-product/design-browser.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; tab strip, address form, disabled navigation/Pick/Inspect, size buttons and native start panel |
| design-browser-page.html | Opened native page | src/frontend/mockups/pages/design-product/design-browser-page.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; tab strip, address form, navigation, size buttons, Pick/Inspect and native stage |
| design-browser-page-loading.html | Native page loading | src/frontend/mockups/pages/design-product/design-browser-page-loading.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; Stop loading button, disabled Pick, busy native stage and loading status |
| design-browser-invalid.html | Refused address | src/frontend/mockups/pages/design-product/design-browser-invalid.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; address form, disabled Pick/Inspect and native invalid-address alert panel |
| design-browser-failed.html | Native page failed | src/frontend/mockups/pages/design-product/design-browser-failed.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; address form, disabled Pick/Inspect and native load-failure alert panel |
| design-browser-phone.html | Phone viewport | src/frontend/mockups/pages/design-product/design-browser-phone.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; Phone size button selected and constrained native stage |
| design-browser-inspecting.html | Inspect dimensions | src/frontend/mockups/pages/design-product/design-browser-inspecting.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon, Dimension, Grips; Inspect pressed, width/height inputs, rotate, Fit pane and four resize grips |
| design-browser-picking.html | Element picking | src/frontend/mockups/pages/design-product/design-browser-picking.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; Pick button pressed and native picking instruction status |
| design-browser-shared.html | Shared native page | src/frontend/mockups/pages/design-product/design-browser-shared.ts | ServerDesignTab, BrowserPage, AddressBrowser, Icon; Stop sharing button beside Pick/Inspect and native stage |
| design-previews.html | Running preview | src/frontend/mockups/pages/design-product/design-previews.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; running state badge, machine/port label, Full selected, size buttons, Reload, Stop and preview iframe |
| design-previews-tablet.html | Tablet preview | src/frontend/mockups/pages/design-product/design-previews-tablet.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; running badge, Tablet selected, size buttons, Reload, Stop and scaled 820 × 1180 preview iframe |
| design-previews-phone.html | Phone preview | src/frontend/mockups/pages/design-product/design-previews-phone.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; running badge, Phone selected, size buttons, Reload, Stop and scaled 390 × 844 preview iframe |
| design-previews-starting.html | Starting preview | src/frontend/mockups/pages/design-product/design-previews-starting.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; starting state badge, native Starting panel and spinning loader beside command |
| design-previews-stopped.html | Stopped preview | src/frontend/mockups/pages/design-product/design-previews-stopped.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; stopped state badge, native not-running panel and Run command button |
| design-previews-failed.html | Failed preview | src/frontend/mockups/pages/design-product/design-previews-failed.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; errored state badge, native startup-failure panel, sample error text and Run command button |
| design-previews-shared-site.html | Already running shared site | src/frontend/mockups/pages/design-product/design-previews-shared-site.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; running state badge, machine/port label, Full selected, size buttons, Reload, Stop and preview iframe |
| design-previews-empty.html | No previews | src/frontend/mockups/pages/design-product/design-previews-empty.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; native No previews panel with monitor icon |
| design-previews-loading.html | Waiting for previews | src/frontend/mockups/pages/design-product/design-previews-loading.ts | ServerDesignTab, BrowserPage, PreviewView; empty native .bw container with aria-busy=true |
| design-previews-error.html | Refused preview records | src/frontend/mockups/pages/design-product/design-previews-error.ts | ServerDesignTab, BrowserPage, PreviewView, Icon; native record-error panel with warning icon |

The desktop bridge in setup.mts is a stand-in for the native Browser.
Its stage is intentionally empty because the native view is outside the website.
The editor document visibly identifies itself as an OpenPencil editor service stand-in.
Flow and editor documents use the host sampleFrame bridge.
Preview documents use self-contained data addresses.
The running preview pages omit "Open in a new tab" because their sample frames use data addresses.
All pages start without a query string.
The phone and tablet preview pages select their size through the real controls, which update the product fragment query.
The loading pages hold their watches open without an initial snapshot.
The error and failed pages intentionally display the recorded sample failure.
The component matrix uses the unchanged product drawing, which presents its demo path as text.
The pane of design-browser-inspecting is 300 pixels wide because of a product fault: src/client/ui/src/css/base.css:464 sets max-width: 300px on every .inspect element, including the inspecting Browser canvas; the sample shows the product as it is.
