# The fixture of the runner of actions

The tests of this package run these files with the pinned release of nektos/act, when the machine has it.
They confirm, on that release, what the design of 2026-12-02 says the runner does: expressions, a matrix, `needs`, a step that uses a published action, `env`, time limits and `continue-on-error`.

- `fixture/` is the repository of the tests. Its workflows are in `fixture/.github/workflows/`.
- `greet/` stands in for the published action `example/greet@v1`, through the runner's option `--local-repository`.
- `act-0.2.82-edge.jsonl` is the output of the pinned release for `edge.yml`, which a test reads without the runner.
