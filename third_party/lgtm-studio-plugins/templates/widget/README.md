# My widget

A widget add-on for [LGTM Studio](https://github.com/qnlbnsl/lgtm-studio).
It draws open requests at Small and Medium with no edits.

## Edit first

Everything is in `addon.json`, under `provides.widgets[0].view`:

| Field | What it does |
|---|---|
| `from` | The collection the widget reads: `requests`, `agents`, `projects`, `sprints`, `tasks`, `runs` or `usage`. |
| `where` | The rows it keeps. |
| `M.list.text` | The text of each row at Medium. Names in braces are fields of the collection. |

Then change `id`, `name`, `line` and `by` at the top.

## Try it

In Studio, open Settings, then "Add-ons", then "Add from a folder or Git link", and choose this folder.
After a change, choose "Refresh" in the add-on's panel.

## Share it

Tag a release as `v` followed by the `version` in `addon.json`, then propose it at
<https://github.com/qnlbnsl/lgtm-studio-plugins/issues/new/choose>.
