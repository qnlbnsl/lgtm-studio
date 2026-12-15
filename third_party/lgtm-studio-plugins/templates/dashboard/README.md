# My dashboard

A dashboard add-on for [LGTM Studio](https://github.com/qnlbnsl/lgtm-studio).
It adds a tab to Home that shows "Needs attention" and two widgets, with no edits.

## Edit first

Everything is in `addon.json`:

| Field | What it does |
|---|---|
| `provides.centers[0].name` | The name of the tab on Home. |
| `provides.centers[0].widgets` | The widgets on the tab and the size of each: `S`, `M` or `L`. |
| `provides.widgets` | The widgets this add-on brings. Each reads one collection through its `view`. |

A placement can name a widget of this add-on, or one of Studio's own, such as `studio/needs-attention`.
Then change `id`, `name`, `line` and `by` at the top.

## Try it

In Studio, open Settings, then "Add-ons", then "Add from a folder or Git link", and choose this folder.
After a change, choose "Refresh" in the add-on's panel.

## Share it

Tag a release as `v` followed by the `version` in `addon.json`, then propose it at
<https://github.com/qnlbnsl/lgtm-studio-plugins/issues/new/choose>.
