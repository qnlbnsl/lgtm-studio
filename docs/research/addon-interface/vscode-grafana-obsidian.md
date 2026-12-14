# VS Code, Grafana and Obsidian: how they declare and trust extensions

These notes support [the add-on interface specification](../../specs/2026-12-14-addon-interface.md).
The pages were read on 2026-12-14.
Each claim is followed by its source.

## VS Code: contribution points

An extension's `package.json` requires `name`, `version`, `publisher` and `engines`.
Source: <https://code.visualstudio.com/api/references/extension-manifest>

An extension's identifier is `<publisher>.<name>`.
Source: <https://code.visualstudio.com/api/get-started/extension-anatomy>

A contribution point is a field under `contributes` that adds one kind of thing.
Examples are `commands`, `views`, `configuration`, `themes`, `keybindings` and `menus`.
Newer points include `languageModelTools` and `mcpServerDefinitionProviders`.
Source: <https://code.visualstudio.com/api/references/contribution-points>

`activationEvents` say when the extension's code starts, for example on a command or a language.
Source: <https://code.visualstudio.com/api/references/activation-events>

`engines.vscode` is a version range, such as `^1.51.0`, and cannot be `*`.
Source: <https://code.visualstudio.com/api/references/extension-manifest>

## VS Code: dependencies and packs

`extensionDependencies` lists extensions that must be installed for this one to work.
`extensionPack` lists extensions that install together.
A pack should not depend on its members.
Source: <https://code.visualstudio.com/api/references/extension-manifest>

## VS Code: webviews

A webview is described as "an iframe within VS Code that your extension controls".
Source: <https://code.visualstudio.com/api/extension-guides/webview>

Scripts are off unless the extension sets `enableScripts: true`.
The extension and the page talk only through `postMessage`, which carries data that can be written as JSON.
`localResourceRoots` limits which local files the page can load.
The guide recommends a Content Security Policy that starts from `default-src 'none'`.
Source: <https://code.visualstudio.com/api/extension-guides/webview>

Whether the webview's iframe carries the HTML `sandbox` attribute is unverified.

## VS Code: permissions and trust

The extension host "has the same permissions as VS Code itself".
An extension can read and write files, use the network and run programs.
Source: <https://code.visualstudio.com/docs/configure/extensions/extension-runtime-security>

Since version 1.97, VS Code asks the person to trust a publisher on the first install from that publisher.
Source: <https://code.visualstudio.com/docs/configure/extensions/extension-runtime-security>

The Marketplace scans for malware, keeps a block list, signs every extension and scans for secrets.
VS Code uninstalls a blocked extension on its own.
Source: <https://code.visualstudio.com/docs/configure/extensions/extension-runtime-security>

Workspace Trust lets an extension declare whether it works in an untrusted folder, with `capabilities.untrustedWorkspaces`.
Source: <https://code.visualstudio.com/api/extension-guides/workspace-trust>

## VS Code: templates and packaging

The generator `yo code` offers templates for an extension in TypeScript or JavaScript, a colour theme, a language, snippets, a keymap and an extension pack.
Source: <https://github.com/microsoft/vscode-generator-code>

A generated TypeScript extension contains `src/extension.ts`, `package.json`, `tsconfig.json`, `README.md`, and launch settings that open a test window.
Source: <https://code.visualstudio.com/api/get-started/extension-anatomy>

`vsce package` makes a `.vsix` file, and `vsce publish` publishes it.
Source: <https://code.visualstudio.com/api/working-with-extensions/publishing-extension>

## VS Code: fonts

A product icon theme ships font files, declared with `id`, `src`, `weight` and `style`.
Source: <https://code.visualstudio.com/api/extension-guides/product-icon-theme>

The list of contribution points has no point for an editor or interface font.
Source: <https://code.visualstudio.com/api/references/contribution-points>

That an extension cannot set the editor font is an inference from that absence.
No page says so directly.

## Grafana

Every plugin has `plugin.json`.
Its required fields are `id`, `type`, `name`, `info` and `dependencies`.
`type` is `app`, `datasource`, `panel` or `renderer`.
Source: <https://grafana.com/developers/plugin-tools/reference/plugin-json>

`dependencies.grafanaDependency` is a required version range.
`dependencies.plugins` lists other plugins this one needs.
A plugin may carry a server part, a Go program named for each operating system and processor.
Source: <https://grafana.com/developers/plugin-tools/reference/plugin-json>

Grafana refuses unsigned plugins by default.
Signing writes `MANIFEST.txt`, which holds a checksum of every file under a signature.
Source: <https://grafana.com/docs/grafana/latest/administration/plugin-management/plugin-sign/> and <https://grafana.com/developers/plugin-tools/publish-a-plugin/sign-a-plugin>

## Obsidian

Obsidian reads one index file, `community-plugins.json`, from the repository `obsidianmd/obsidian-releases`.
Its `name`, `author` and `description` fields drive search.
Source: <https://github.com/obsidianmd/obsidian-releases>

On install, Obsidian downloads `main.js`, `manifest.json` and an optional `styles.css` from the GitHub release whose tag equals the manifest's `version`.
Source: <https://github.com/obsidianmd/obsidian-releases>

The manifest requires `id`, `name`, `version`, `minAppVersion`, `description`, `author` and `isDesktopOnly`.
The `id` may hold only lower-case letters and hyphens.
Source: <https://raw.githubusercontent.com/obsidianmd/obsidian-developer-docs/main/en/Reference/Manifest.md>

Only the first version is reviewed.
Later releases reach people straight from GitHub.
Source: <https://raw.githubusercontent.com/obsidianmd/obsidian-developer-docs/main/en/Plugins/Releasing/Submit%20your%20plugin.md>

How the index file is maintained now that submission goes through a web directory is unverified.

## What LGTM Studio takes from this

The right column records Studio's own decisions. The left column is what the sources say.

| They do | Studio's decision |
|---|---|
| VS Code's `contributes` names each kind of thing an extension adds. | `provides` in `addon.json` names each command center, widget, composer button, bot or shipped service. The screen's "What it adds" is generated from it. |
| VS Code and Grafana state a version range of the host. | `studio`, a version range. |
| `extensionDependencies` and Grafana's `dependencies.plugins`. | `needs`. |
| A webview talks to its extension only through messages that can be written as JSON. | Frame widgets, a later step, would talk to Studio only through a message bridge. |
| VS Code extensions run with the person's full rights, and trust rests on the publisher. | Studio declines this. Add-on code never runs in the website's page, and a process runs in a sandbox with no network and no key of its own. |
| `yo code` has a template for each kind. | "New from a template" has one template for each kind that outside authors can publish. |
| Obsidian reads one index file and fetches release files by a tag equal to the version. | The index `addons.json`, and a tag of `v` followed by `version`. |
| Grafana signs a list of file checksums. | The index records a checksum of each release. Signing is a later step. |
