+++
title = "Commands"
weight = 2
+++

Porch has eight command types. Each page describes one type's attributes and behaviour. `porch config <type>` prints a YAML example of a type, `porch config <type> --hcl` an HCL example, and `porch config schema` the JSON schema of a whole configuration.

## Overview

| Command Type                           | Purpose                                              | Kind      |
| -------------------------------------- | ---------------------------------------------------- | --------- |
| [Shell](shell/)                        | Run a command line through the shell                 | Single    |
| [PowerShell](pwsh/)                    | Run a PowerShell script                              | Single    |
| [Service](service/)                    | Run a background service for the steps after it      | Single    |
| [Serial](serial/)                      | Run commands one after another                       | Container |
| [Parallel](parallel/)                  | Run commands at the same time                        | Container |
| [Graph](graph/)                        | Run commands as a dependency graph                   | Container |
| [ForEach Directory](foreachdirectory/) | Run commands once for each directory found           | Container |
| [Copy to Temp](copycwdtotemp/)         | Copy the working directory to a temporary directory  | Utility   |

Single commands run one process. Container commands hold other commands in `commands` (or, in YAML, a `command_group`) and decide when each one runs. A container can hold any command type, including other containers.

The top-level `commands` of a configuration, and the commands of an HCL `workflow`, run as a serial batch. When any of them uses `depends_on`, they run as a graph instead. See [Flow Control](../basics/flow-control/#dependencies-between-commands).

## Common Attributes

Every command type has these attributes:

| Attribute            | Description |
| -------------------- | ----------- |
| `type`               | Required. The command type. |
| `name`               | Required. The name shown in the results, the TUI and the logs. |
| `working_directory`  | Directory to run in. A relative path is resolved against the working directory of the batch the command is in. See [Path Inheritance](../basics/path-inheritance/). |
| `env`                | Environment variables, as a map. A container passes its `env` to its children; a child's own value wins. Values can use `${{ ... }}` placeholders, see [Passing Data Between Commands](../basics/data-flow/). |
| `runs_on_condition`  | When to run, based on the result of the previous command in a serial batch, or of the dependencies in a graph: `success` (default), `error`, `always` or `exit-codes`. See [Flow Control](../basics/flow-control/). |
| `runs_on_exit_codes` | With `runs_on_condition: exit-codes`, the exit codes of the previous command that let this one run. |
| `if`                 | Expression that must be true for the command to run, otherwise it is skipped. See [If Expressions](../basics/flow-control/#if-expressions). |
| `timeout`            | Maximum time the command or batch may run, as a Go duration such as `30s` or `45m`. Not allowed on a `service`. See [Timeouts and Cancellation](../advanced/stopping-commands/). |
| `id`                 | Identifies the command, so that commands in the same graph can list it in `depends_on`, and later commands can read its outputs as `commands.<id>.outputs.<name>`. |
| `depends_on`         | Ids of sibling commands that must finish before this one starts. Only allowed on the direct children of a [`graph`](graph/) command, and on top-level commands. |

In HCL, a `command` block can also set `enabled = false` to leave the command out. See [HCL Configuration](../basics/hcl/#disabling-a-command).

YAML commands are decoded strictly: an attribute that the command type doesn't have is an error.
