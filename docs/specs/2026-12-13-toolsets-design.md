# Toolsets: the client installs the tools that a checkout requires

This document designs how a client gets the tools that a checkout requires.
The owner asked for it on 2026-12-13, after a first run on a laptop stopped twice on a missing tool.
The choices in the last section were made without the owner and wait for a yes or a change.

## The problem

A client checks before each turn which tools a checkout requires, in `src/client/internal/devenv`.
It reads the checkout's own files, for example `.nvmrc`, `package.json` and `go.mod`.
It then looks for a matching installation on the machine.
When none matches, the turn errors, and the person must install the tool by hand and try again.
The check reports one missing tool for each attempt, so a fresh machine needs several attempts.

## What a toolset is

A toolset is a small description of one well-known tool.
The owner decided on 2026-12-13 that toolsets are plugins: Studio ships a set of them, and more can be added without a change to the client's code.

A toolset says five things:

1. **Its name**, for example `node`.
2. **Where a checkout states the required version.** These are top-level data files only. The client reads them itself and never runs a program of the checkout to interpret them.
3. **Where the tool is downloaded from** for each operating system and processor, and how the download is verified.
4. **How it is unpacked or installed** into the folder that the client gives it.
5. **How the installed version is probed**, for example `node --version`.

A toolset is a language, a runtime or a build tool.
A framework is not a toolset, because a framework is a package of the project and its package manager installs it.
A framework can still bring toolsets with it; the section on Expo says how.

## Where the tools go

The client installs every tool into its own folder, `tools/<name>/<version>` under the client's data folder.
It needs no administrator rights.
It changes nothing in the person's own installations, search path, shell files or version managers.
A tool that the person installed is still found first, as today.
The client's own folder is one more place where the search looks.

An agent's isolation already mounts a selected tool read-only.
A tool from the client's folder is mounted the same way.

## When the client installs

The client reads all requirements of the checkout first and resolves every one.
It collects every tool that is missing and installs them together.
It reports all tools that it could not install in one message, never one per attempt.

The points in time are:

- when a repository is added, so that the first message does not wait for downloads;
- before a turn, an action or a test job, when the requirements changed since then.

An install is a download from the internet.
It runs outside the agent's isolation, as the client itself, with a time limit and a size limit for each tool.
The agent of the checkout has no part in it and cannot name a download address.

## What the person sees

- The step after a repository is added lists the required tools with a state for each: found, installing, installed, or not installable with the reason.
- An agent's thread shows a short notice when tools were installed before a turn.
- The machine's page lists the tools in the client's folder with their sizes and a Remove action.

## The toolsets that Studio ships

The order follows use among developers in the Stack Overflow Developer Survey of 2026 and what the owner's repositories need.

### First build

| Toolset | Version stated in | Source of the download | Verified by |
| --- | --- | --- | --- |
| `node` (with npm) | `.nvmrc`, `.node-version`, `package.json` engines | the Node.js distribution site | its published checksum file |
| `pnpm`, `yarn`, `bun` | `package.json` packageManager | the npm registry, the Bun releases | the registry's integrity value, the release checksums |
| `deno` | `.dvmrc`, `deno.json` | the Deno releases | the release checksums |
| `python` (with `uv`) | `.python-version`, `pyproject.toml` requires-python | the uv releases; uv installs Python | the release checksums |
| `go` | `go.mod`, `go.work` | the Go download site | its published checksums |
| `rust` | `rust-toolchain.toml`, `rust-toolchain` | rustup | rustup's own verification |
| `java` | `.java-version`, `.sdkmanrc` | the Eclipse Temurin builds | the published checksums |
| `gradle`, `maven` | the wrapper's properties file | none: the wrapper downloads its own version and needs only `java` | the wrapper |
| `kotlin` | the Gradle or Maven build | none: the build downloads the compiler and needs only `java` | the build |
| `dotnet` | `global.json` | Microsoft's install script | the script's own verification |

Every toolset also reads `.tool-versions` and `mise.toml`, because many repositories state versions there.

### Second build

| Toolset | Note |
| --- | --- |
| `ruby` | A build from source is slow; use prebuilt archives where they exist. |
| `php` (with Composer) | Prebuilt static builds. |
| `dart` and `flutter` | The Flutter archive carries Dart. The version comes from `.fvmrc` or `pubspec.yaml`. |
| `swift` on Linux | The Swift toolchain installer of the Swift project. |
| `android` | The command-line tools and the platform packages that the build names. The licences need the person's acceptance once. |

### What a client cannot install

The client reports these with the reason and the step that the person takes:

- **Xcode and the Swift toolchain on macOS.** They come from Apple with the person's account and administrator rights.
- **Docker** and other services that need administrator rights.
- **Compilers and libraries of the system**, for C and C++ projects.

### Expo and React Native

Expo and React Native are packages of the project, so `node` and the package manager cover them.
A build for a phone also needs `java` and `android`, or Xcode.
A toolset can therefore be required by a file of a framework: `app.json` with an Expo section, or an `android` folder, requires `java` and `android` for the Android build.
The client states which requirement came from which file.

## What changes in the parts

- **The client.** A toolset engine beside `devenv`: the descriptions, the download with verification, the unpacking, the folder, and a lock so that two jobs do not install one tool twice. `devenv` asks the engine when a tool is missing and reports all missing tools at once. The search for `pnpm` also covers the Homebrew folder (issue 2221).
- **The contract and the server.** The client reports the required tools of a checkout with their states, and the installs it made. The server stores the setting of the last section.
- **The website.** The list after a repository is added, the notice in the thread, and the tools on the machine's page.

## The deployment modes

The design is the same in the four modes of [the modes page](../modes.md).
Each client installs for its own machine, so in the multi node modes every machine that runs a checkout gets its own tools.
On Windows the client installs inside the isolated Linux worker, and the toolsets for Linux apply.

## Choices made without the owner

1. **The client installs without asking.** The reason is that an install touches only the client's own folder. A setting of the machine turns it off, and then the client only reports.
2. **Studio writes its own installers for the first build and does not wrap a version manager such as mise.** The reason is that the first toolsets have simple official archives with published checksums, and the client's rule is to run no program that it did not select. A toolset from outside Studio is a later step with its own design, because its commands would run on the person's machine.
3. **Limits.** One tool may take ten minutes and two gigabytes. The folder of tools has no upper limit yet; the machine's page shows its size.
