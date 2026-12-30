# The desktop pages

The sources are under `src/frontend/mockups/pages/desktop/static/`.
The byte-for-byte outputs are under `src/frontend/mockups/site/static/desktop/` with the same relative paths.

| Page relative to those folders | State | Product source | Differences |
| --- | --- | --- | --- |
| launch/desktop-launch-demo.html | Interactive Starting, Ready and Debug | src/client/electron/launch/index.html | Separate demo controls send desktop status updates. |
| launch/desktop-launch.html | Starting | src/client/electron/launch/index.html | Launch changes below. |
| launch/desktop-launch-ready.html | Ready | src/client/electron/launch/index.html | Launch changes below, plus immediate original animation endpoint. |
| launch/desktop-launch-debug.html | Debug label visible | src/client/electron/launch/index.html | Launch changes below, with debug true. |
| logs/desktop-logs.html | Six entries | src/client/electron/service-logs.html | Log changes below. |
| logs/desktop-logs-filtered.html | Three service matches | src/client/electron/service-logs.html | Log changes below, with service search. |
| logs/desktop-logs-no-matches.html | No matching entries | src/client/electron/service-logs.html | Log changes below, with unmatched sample search. |
| logs/desktop-logs-waiting.html | Waiting for new logs | src/client/electron/service-logs.html | Log changes below, with empty rows. |
| logs/desktop-logs-paused.html | Resume button pressed | src/client/electron/service-logs.html | Log changes below, with initial Pause activation. |
| logs/desktop-logs-omitted.html | 24 older entries omitted | src/client/electron/service-logs.html | Log changes below, with removed count 24. |
| logs/desktop-logs-disconnected.html | Log viewer disconnected | src/client/electron/service-logs.html | Log changes below, with failure after initial rows and immediate refresh via Pause/Resume. |
| failure/desktop-failure.html | Website unreachable | src/client/electron/main.mjs explain | Failure changes below. |
| failure/desktop-failure-replaced.html | Installed files replaced | src/client/electron/main.mjs explain | Failure changes below. |
| failure/desktop-failure-moved.html | Installation moved or removed | src/client/electron/main.mjs explain | Failure changes below. |

The launch copies retain the original HTML structure, stylesheet and animation, except for marked adaptations. Each adds a state attribute, comments, and two local scripts. The demo page also loads demo.js and demo.css. The bridge supplies a fixed startup status instead of Electron. The copied preload changes only its Electron require to the stand-in. The ready state paints the original animation endpoint immediately for capture. The content policy allows inline style changes and data fonts. The stylesheet embeds the unchanged font as data so that it works with an opaque sandbox origin. The original font and its licence remain together in inter/. The icon is copied unchanged. The initial native launch window is 576 by 360; the managed browser observations use its desktop viewport of 1440 by 950, so exact native window sizing was read from source rather than observed.

Three additional stand-in changes make the launch pages capturable. The stylesheet gives html and body the full window height so the fixed content and status line have a visible capture boundary without scrolling. The Inter font face lists the served inter/InterVariable-latin.woff2 file first and the embedded data second, retaining the opaque-origin fallback. The bridge makes only the reduced-motion query match when still=1 is present or the demo page carries data-still="true". This makes the original animation immediately paint its finished logo and name. The still=1 query is used only for capture; without it, the starting page plays its original animation.

The log copies retain original HTML markup, styles and controls, adding comments, a state attribute, and two local scripts. The content policy adds local script permission in place of the isolated Electron preload. The copied preload changes only its Electron require. The stand-in supplies six invented records at fixed UTC times, with state-specific initialization. There is no background growth of rows. Search, source and level filters use the original renderer. Pause and Clear use the original event handlers. The native log window is 880 by 560; the managed observations use the desktop viewport.

The failure copies preserve the exact main element, headings, descriptions, button labels, color-scheme meta tag, and title from explain. They add document structure, charset, state attributes, policy comments, a local bridge script, and a hidden feedback paragraph. The button onclick calls the local stand-in instead of navigating to about:blank. Feedback becomes visible only on click. In the real app, Try again reloads the Studio website. Restart Studio asks about running work, closes the app and relaunches the installed executable. Quit Studio asks about running work and closes the app when that executable is absent. The samples only acknowledge each action and stay open.

All stand-ins and content policy changes are marked in comments in the HTML, CSS and JavaScript files. No website style sheet, remote resource, or resource outside the page folder is loaded.

The desktop-launch component comes from `src/client/electron/launch/index.html`.
Its interactive demo is `launch/desktop-launch-demo.html`.
Click Starting, Ready or Debug to send a status through the local bridge to the copied preload.
These buttons are a stand-in for the desktop app, which sends statuses without an app control.
The bar is visibly marked as not part of the app.

The desktop-logs component comes from `src/client/electron/service-logs.html`.
Its interactive demo is `logs/desktop-logs.html`.
Click Pause to show Resume and the paused state.

The desktop-failure component comes from the `explain` function in `src/client/electron/main.mjs`.
Its interactive demo is `failure/desktop-failure.html`.
Click Try again to show local feedback instead of reloading the website.

The interactive launch demo opens with the finished logo so that every button acts at once.
Its `data-still` attribute requests the same finished frame without a capture query.
The animation plays on `launch/desktop-launch.html`.
