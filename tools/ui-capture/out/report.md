# UI capture test run

This report records one test run of copying Studio's own website into an OpenPencil design file.

## How to run it

Start a throwaway container from the editor image with the out folder mounted at `/work` and the entry point set to `sleep`, and name it `uicap-op`.
Start the website with sample data, then run `node run.mjs pages/signin.page.mjs pages/settings.page.mjs` and `node check.mjs` in this folder.

## Results

| Item | Kind | Nodes | Changed pixels |
| --- | --- | --- | --- |
| Button, Primary, Large, Disabled | component | 2 | 2.1 percent |
| Button, Primary, Default, Enabled | component | 2 | 11.1 percent |
| Button, Default, Default, Enabled | component | 2 | 9.1 percent |
| TextField, Large, Focused | component | 2 | 0.8 percent |
| TextField, Default, Enabled | component | 2 | 4.1 percent |
| Sign in | screen | 23 | 0.58 percent |
| Settings | screen | 304 | 3.9 percent |

Capture and drawing took 23 seconds. The check took 15 seconds.
The comparison uses a colour distance like pixelmatch with threshold 0.1, and an item counts as checked at 2 percent or less.
The remaining differences are mostly anti-aliasing on text and corners.
