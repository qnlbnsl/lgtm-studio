# Checks of the real Claude Code terminal program

These scripts start the real terminal program of the pinned Claude Code version and record what it does.
They answer what LGTM Studio's interactive keeper must expect from the program.
The findings of the first runs are in `docs/research/2026-12-05-real-claude-code-findings.md`.

## What the checks need and what they never do

- The checks run by hand only, and no test suite runs them.
- They need the pinned program file, which is the companion `claude` of the adapter archive that `src/client/internal/runner/adapter_pins.go` pins.
- They need Python 3, the `unshare` program, and the Go toolchain of the repository.
- They need no sign-in, and they use no token.
- Each check runs in a network namespace that holds only the loopback interface, so no request can leave the machine.
- `drv.py` proves the isolation itself before any program starts: the check stops unless the process sees the loopback interface and no other one. No variable of the environment counts as proof.
- The checks start only the copy of the program in the run's folder, and `drv.py` checks the copy's digest again before it starts it.
- The program talks to `mockapi.py`, which is a local substitute of the model's Messages interface on a loopback port.
- Each check uses a throwaway home folder, a throwaway profile and a made-up key.
- No check reads or changes a real profile of any harness.

## How to run the checks

1. Set `REAL_CHECK_PROGRAM` to the path of the pinned program file.
2. Run `bash scripts/real-program-check/run.sh` with the names of the checks, or with no name to run all of them.
3. Read `SUMMARY.txt` in the run's folder, which `run.sh` names at its end.
4. The run fails when a requested check failed or left no result file.

`python3 checks.py list` in this folder lists every check with one line about it.

## Settings of a run

- `REAL_CHECK_PROGRAM` is the program file, and it is required.
- `REAL_CHECK_SHA256` is the expected digest of the program file. Its default is the digest that `adapter_pins.go` pins for Linux on x64. When the pin changes, both change.
- `REAL_CHECK_OUT` is the folder that receives the run. Its default is a new temporary folder. Its resolved path must lie outside the repository, because the runs hold recordings and logs.
- Each run gets a new folder of its own, `run.XXXXXX`, inside that folder. Nothing that was there before is changed or deleted.
- `REAL_CHECK_JOBS` is the number of checks that run side by side. Its default is 4.

## What a run leaves behind

- The run's folder holds a copy of these scripts, `logs/`, `SUMMARY.txt` and one folder `runs/<check>/` for each check.
- `runs/<check>/result.json` holds what the check observed. A requirement of the keeper is an observation with `holds`, and a requirement that does not hold fails the check with `check_failed`.
- `runs/<check>/hooks.jsonl` holds the input of every hook.
- `runs/<check>/api/` holds every request that reached the substitute.
- `runs/<check>/term.bytes` holds every byte of the program's terminal.
- `runs/<check>/screen-states.txt` holds what the repository's own screen reader, `src/client/internal/screen`, reads from that recording.
- The text files of a run name the output folder `<out>` and the account `<account>`.
- A recording `term.bytes` keeps its length, so it holds the account's name as a row of the letter x.
- `run.sh` deletes its copy of the program at the end, and no process of the checks keeps running.
- `run.sh` refuses a check that the table does not name, or a check named twice, before it writes anything. Each check's folder is new in the run, and no folder from before is deleted.

## The files in this folder

- `run.sh` installs the program, builds the screen replay, runs the checks in the namespace and cleans up.
- `checks.py` holds the checks.
- `drv.py` starts the program in a pseudo-terminal, records it, and holds the throwaway profile.
- `mockapi.py` is the substitute of the model's interface.
- `hook.sh` is the hook command, and it records each hook's input.
- `mcp_probe.py` is a small server of the Model Context Protocol (MCP) for the checks of tools.
- `summary.py` prints `SUMMARY.txt`.
- `checks.py --screen <check> ...` checks the requirements on the screen reader against the replays, after `run.sh` made them.
- `screenreplay/main.go` feeds a recording into the repository's screen reader. `run.sh` builds it in a temporary module, so the repository's module does not build it.
