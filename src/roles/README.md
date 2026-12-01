# Role instructions for agents

This folder holds the role instructions that LGTM Studio gives an agent when the agent starts.
Each file is plain Markdown, and each file describes one role.
The instructions describe conduct.
They do not grant permissions, because the server decides what an agent may do.

## The files in this folder

| File | The agent that receives it |
|---|---|
| `lead.md` | The project lead, which runs the build loop and starts the other agents. |
| `planner.md` | A planner, which writes one plan. |
| `test-writer.md` | A test writer, which writes the tests of a work item before its code exists. |
| `builder.md` | A builder, which writes the code until the frozen tests pass. |
| `reviewer.md` | A reviewer, which reviews a plan, tests or code that another agent wrote. |

Each file stands alone.
An agent receives one file, and no shared base comes before it.

## How the owner replaces a file

A file with the same name in the owner's roles folder replaces the file here.
The replacement applies to that one role.
The other roles keep the files of this folder.
The place of the owner's roles folder is decided together with the delivery.

## How a file reaches the agent

The design of sprint 7 decides how a file reaches the agent.
That design settles when the text is sent, how it returns after a resume or a compaction, how large it may be, and how the owner's files are read safely.
Until that design exists, these files are a draft, and no program reads them.

## How to write these files

- Keep each file short: instructions and rules, without history.
- Describe a tool of LGTM Studio by what it does, because the tools of the Go server get their names in the sprint 7 design.
- Name no person, no private project, no vendor's harness, no home folder path and no network address.
- Follow the writing style of `AGENTS.md`.
