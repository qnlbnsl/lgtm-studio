# Studio’s import wizard and progress dashboard

**Design brief · Decisions of 2026-12-20**

The architecture map completes the basic import.
The owner can start work immediately and add capabilities as the project needs them.
Use Mobbin to explore how to communicate that choice.
The visual design, wording and interaction details are yours to develop.

## What is in this repository?

Open the wizard in place of the Import and Command Center views during initial discovery.
Identify the repository’s structure and what it contains.
A monorepo can contain a library, a website and an iOS app.
A single product can also span several packages.

## How does it work?

Draw the actual architecture map live as Studio discovers entry points, connections and shared dependencies.
Let the owner see what Studio has established and what remains uncertain.
Keep this map as the project’s architecture.

## Which products and components matter?

Derive the inventory from the map.
For a monorepo with several products, ask which products to import.
Skip that question for a single product, even when it has several parts.

Show each selected product’s core components, such as its frontend, application programming interface (API) server and shared libraries.
Make shared dependencies visible and count their work once.

## What would the owner gain by importing more?

Make it clear that the basic import is complete.
Give the owner a clear choice between starting work now and selecting additional imports.
Build the choices from what Studio found in each component.
An API library without screens has no screen previews to import.

Use the sidebar to explain what each choice creates, what it costs to maintain and what remains possible if the owner defers it.

- **Tests.** Studio creates test workflows and indexes which tests cover which files.
  It runs relevant checks as agents change those files, helping catch regressions.
  Running checks takes time, and the index needs updating as coverage changes.
- **User interface.** Studio records selected screens, states and components as design references.
  Agents can compare future work with that baseline and flag unintended differences.
  Interactive previews take longer to prepare and need refreshing after intentional design changes.

## How much time and Claude usage will this take?

Give each option a numerical complexity score on a labelled scale, an elapsed time range and an estimated percentage of the weekly Claude allowance.
Use Opus 5.5 on the $200 monthly plan as the reference assumption.
Update the combined estimate as selections change, accounting for shared work and parallel agents.

The estimating agent will use a separate guide informed by measured imports.
Show what drives the estimate and where confidence is low.
Label sample figures in the design as illustrative.

## How far has the import progressed?

Confirming the selection starts an autonomous import project.
The wizard becomes a compact dashboard that the owner can leave while working.
Distinguish completed, active, blocked and deferred work.

Show progress for the whole project and each selected capability.
Pair each percentage with the work it measures, such as **12 of 20 selected screens verified (60%)**.
Show what is running, what needs attention and the revised time remaining.
Exclude deferred items from the total.
While the total is unknown, report discoveries so far.

## What happens when the owner returns?

Use `/import` as the working command to reopen the wizard or check an active import.
Preserve completed work and flag what has changed.
An owner redesigning sign-in could import just those screens and their dependencies today, then add the rest later.

The flow is the same in [all four deployment modes](../../modes.md).
Discovery runs on the client that holds the repository.
