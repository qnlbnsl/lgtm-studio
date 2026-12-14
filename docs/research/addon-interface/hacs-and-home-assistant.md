# HACS and Home Assistant: how they handle add-ons

These notes support [the add-on interface specification](../../specs/2026-12-14-addon-interface.md).
The pages were read on 2026-12-14.
Each claim is followed by its source.
HACS means the Home Assistant Community Store.

## Two changes in late 2026

HACS is now part of Home Assistant itself.
Since Home Assistant 2026.11 it ships as the "Marketplace" integration, under Settings, then Marketplace.
Source: <https://contributors.home-assistant.io/marketplace/how-it-works>

The Marketplace is described as HACS brought into Home Assistant with as few changes as possible.
Source: <https://contributors.home-assistant.io/marketplace/how-it-works>

The catalog, the file `hacs.json`, the folder layout and the HACS validation action stay the same.
Source: <https://www.hacs.xyz/docs/marketplace/>

Home Assistant's own "add-ons" are now called "apps", under Settings, then Apps.
Source: <https://contributors.home-assistant.io/apps/guides/repository/>

## The repository layout for each category

Every category follows the same base rules.

- The repository is public on GitHub. Source: <https://hacs.xyz/docs/publish/start/>
- It has a description, topics and a README. Source: <https://hacs.xyz/docs/publish/start/>
- The file `hacs.json` sits in the root. Source: <https://hacs.xyz/docs/publish/start/>
- A repository holds one item of one type. Source: <https://contributors.home-assistant.io/marketplace/reference/repository-structure>

| Category | Where the files sit | Where they install | Source |
|---|---|---|---|
| Integration, code that runs in the server | `custom_components/<domain>/`, one integration per repository. | `custom_components/<domain>/` | <https://hacs.xyz/docs/publish/integration/> |
| Dashboard, also called plugin, which covers cards | `.js` files in `dist/` or the root. One file is named after the repository. | `www/community/<repo>/`, added as a dashboard resource. | <https://hacs.xyz/docs/publish/plugin/> |
| Theme | One file at `themes/<name>.yaml`. | The themes folder. | <https://hacs.xyz/docs/publish/theme/> |
| Template | One `.jinja` file in the root, under 5 mebibytes. | `custom_templates/` | <https://contributors.home-assistant.io/marketplace/reference/repository-structure> |
| Python script and AppDaemon app | `python_scripts/<name>.py` and `apps/<name>/`. | The Marketplace no longer installs them. | <https://contributors.home-assistant.io/marketplace/how-it-works> |

A theme may not use YAML tags such as `!include` or `!secret`.
Source: <https://contributors.home-assistant.io/marketplace/reference/repository-structure>

## The manifest `hacs.json`

Only `name` is required.
Source: <https://hacs.xyz/docs/publish/start/>

| Key | Type | Meaning |
|---|---|---|
| `name` | text | The display name. |
| `content_in_root` | true or false | The content sits in the root instead of a subfolder. |
| `zip_release` | true or false | Install from a ZIP file attached to a release. Integrations only. |
| `filename` | text | The file to install, for single-file types. |
| `hide_default_branch` | true or false | Do not offer the default branch as a version. |
| `country` | text or list | Country codes. |
| `homeassistant` | text | The oldest Home Assistant version that works. |
| `hacs` | text | The oldest HACS version that works. |
| `persistent_directory` | text | A folder kept across upgrades. Integrations only. |

Source for the table: <https://hacs.xyz/docs/publish/start/>

The Marketplace ignores a value of the wrong type and logs a warning.
It checks `homeassistant` only for repositories with releases.
It cannot install a repository that has no `hacs.json`.
Source: <https://contributors.home-assistant.io/marketplace/reference/hacs-json>

## The integration manifest and dependencies

An integration also has `manifest.json`.
Its required keys are `domain`, `name`, `codeowners`, `documentation` and `iot_class`.
The `domain` must match the folder name and can never change.
Source: <https://contributors.home-assistant.io/core/integrations/manifest/>

A custom integration must also carry `version`.
Source: <https://contributors.home-assistant.io/core/integrations/manifest/>

Dependencies are two lists.

- `dependencies` lists integrations that must be set up before this one loads.
- `after_dependencies` lists integrations this one can use but does not need.

Source: <https://contributors.home-assistant.io/core/integrations/manifest/>

## The default list and custom repositories

The catalog is the repository `hacs/default`.
It has one file per category, and each file is a JSON list of `owner/repo`.
New entries arrive through a pull request.
Source: <https://hacs.xyz/docs/publish/include/>

To enter the catalog, the HACS action must pass with no ignored checks, and a full GitHub release must exist.
Review takes months.
Source: <https://hacs.xyz/docs/publish/include/>

Users do not read the repository directly.
The catalog is served as generated data from `data-v2.hacs.xyz`.
Source: <https://contributors.home-assistant.io/marketplace/how-it-works>

The data is regenerated every 4 hours, and the Marketplace reads it every 6 hours.
Source: <https://contributors.home-assistant.io/marketplace/guides/releases/index.md>

A person can add a custom repository by its address and its category.
Source: <https://hacs.xyz/docs/faq/custom_repositories/>

A custom repository must meet the same requirements as a catalog repository.
Source: <https://contributors.home-assistant.io/marketplace/how-it-works>

## Validation

The GitHub Action `hacs/action` takes a `category` and a list of checks to `ignore`.
Source: <https://hacs.xyz/docs/publish/action/>

Its checks are `archived`, `brands`, `description`, `hacsjson`, `images`, `information`, `issues`, `license` and `topics`.
The `license` check requires an Open Source Initiative licence.
Source: <https://hacs.xyz/docs/publish/action/>

Integrations must also pass `hassfest`, Home Assistant's own manifest checker.
Source: <https://contributors.home-assistant.io/marketplace/reference/validation/>

At install time, the Marketplace allows at most 100 mebibytes and 50,000 files.
After writing, the manifest must load and the module must exist, or the files are rolled back.
Source: <https://contributors.home-assistant.io/marketplace/reference/validation/>

## Versions and updates

With releases, the latest release tag is the version.
Without releases, the version is the first 7 characters of the last commit.
Source: <https://hacs.xyz/docs/publish/start/>

HACS offers the last 5 releases and the default branch.
Source: <https://hacs.xyz/docs/publish/plugin/>

Pre-releases are offered only when the person turns on a "Pre-release" switch for that repository.
Source: <https://contributors.home-assistant.io/marketplace/guides/releases/index.md>

Every installed repository gets an update entry under Settings, then Updates, with the release notes.
Source: <https://contributors.home-assistant.io/marketplace/how-it-works>

Custom repositories are checked every 48 hours.
Source: <https://contributors.home-assistant.io/marketplace/guides/releases/index.md>

The Marketplace has "Install another version".
It offers an older version on its own when the latest needs a newer Home Assistant.
Source: <https://next.home-assistant.io/integrations/marketplace/>

HACS had "Redownload" for the same purpose.
Source: <https://www.hacs.xyz/docs/use/update/>

## Dashboard cards and how they load

A card is a custom element, registered with `customElements.define`.
Source: <https://contributors.home-assistant.io/frontend/custom-ui/card/>

It is loaded as a dashboard resource of type `module`.
Resources load for all dashboards.
Files in `www/` are served at `/local/` without authentication.
Source: <https://contributors.home-assistant.io/frontend/custom-ui/resources/>

The card's interface has these parts.
Source for each: <https://contributors.home-assistant.io/frontend/custom-ui/card/>

- `setConfig(config)` is required, and it throws an error on a bad configuration.
- The property `hass` is set on every state change. It carries the whole state of the home.
- `getCardSize()` gives the height in the masonry view, in units of 50 pixels.
- `getGridOptions()` gives the size in the sections view: `columns`, `rows`, and their minimums and maximums. The grid has 12 columns.

A card adds itself to the card picker by pushing an entry onto `window.customCards`.
It supplies a starting configuration with `getStubConfig`, and an editor with `getConfigForm` or `getConfigElement`.
Source: <https://contributors.home-assistant.io/frontend/custom-ui/card-editor/>

A card is ordinary JavaScript in the page, with no sandbox.
The documentation does not say "unsandboxed".
That word is an inference from the mechanism.

## Trust

The Marketplace shows this warning: "Nothing published in the Marketplace is tested, audited, or supported by the Home Assistant project."
Nothing can be installed until the person accepts it, and only administrators can open the Marketplace.
Source: <https://next.home-assistant.io/integrations/marketplace/>

The file `removed` in `hacs/default` lists removed repositories.
Each entry has `repository`, `removal_type`, `reason` and `link`.
Source: <https://raw.githubusercontent.com/hacs/default/master/removed>

A removed repository keeps working but gets no updates, and the person sees a notice with the reason.
A repository removed as critical is uninstalled at once, and Home Assistant restarts.
Source: <https://contributors.home-assistant.io/marketplace/how-it-works>

## Apps, formerly Supervisor add-ons: the model for a separate process

Each app is a container that the Supervisor manages.
Source: <https://contributors.home-assistant.io/apps/how-apps-work>

Its `config.yaml` requires `name`, `version`, `slug`, `description` and `arch`.
Other keys request power, such as `host_network`, `privileged`, `homeassistant_api` and `full_access`.
Source: <https://contributors.home-assistant.io/apps/reference/configuration/index.md>

An app repository has `repository.yaml` at its root and can live at any Git address.
Source: <https://contributors.home-assistant.io/apps/guides/repository/index.md>

Each app has a security rating from 1 to 8, which starts at 5.
An AppArmor profile adds 1, and `host_network` subtracts 1.
`full_access` forces the rating to 1.
Source: <https://contributors.home-assistant.io/apps/reference/security-rating/index.md>

## What LGTM Studio takes from this

The right column records Studio's own decisions, inspired by the left. It does not claim that Home Assistant behaves that way.

| Home Assistant does | Studio's decision |
|---|---|
| One catalog, generated from a repository and served as data. | One file at a link now, generated from a repository later. |
| One item of one type per repository, with a small manifest at the root. | One add-on per repository, with `addon.json` at the root. |
| A minimum version of Home Assistant. | A minimum version of Studio, `studio`. |
| A release tag is the version. | A tag of `v` followed by the manifest's version marks a release. |
| An install-time size limit and a rollback on a failed check. | The same, with Studio's own limits. |
| A removed list with a reason, and a critical removal that uninstalls at once. | A `removed` list in the index, with a reason. A critical entry turns the add-on off and blocks it, without deleting it. |
| A card is unsandboxed code that sees the whole home. | Rejected. A widget never runs in the website's page. |
| Apps declare the powers they need, and a rating summarises the risk. | An add-on declares what it may do, in a fixed vocabulary that the screen turns into plain words. |
