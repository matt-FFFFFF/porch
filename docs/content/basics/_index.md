+++
title = "Getting Started"
weight = 1
+++

This section covers the concepts you need to write a porch workflow.

## Configurations

A configuration is either a YAML file or a directory of `*.porch.hcl` files. Pass it to `porch run`, `porch plan` or `porch validate` with `-f`. Give `-f` several times to run several configurations, one after another.

A YAML configuration has these top-level fields:

| Field            | Description                                                                                  |
| ---------------- | -------------------------------------------------------------------------------------------- |
| `name`           | Name of the workflow, shown as the root of the results                                       |
| `description`    | Optional description                                                                         |
| `commands`       | The commands to run                                                                          |
| `command_groups` | Optional named lists of commands that batches can reference with `command_group`             |
| `mask`           | Optional names of environment variables whose values are replaced with `***` in all output |

```yaml
name: "My Workflow"
description: "A simple example workflow"
commands:
  - type: "shell"
    name: "Hello World"
    command_line: "echo 'Hello, World!'"
```

YAML configurations are read strictly: a field porch does not know, such as a misspelt `comand_line`, is an error.

In HCL, each `workflow` block plays the part of a YAML file. See [HCL Configuration](hcl/).

## Commands

Commands are the building blocks of a workflow. Each one has a `type`:

| Type               | What it does                                                                   |
| ------------------ | ------------------------------------------------------------------------------ |
| `shell`            | Runs a command line through the shell                                          |
| `pwsh`             | Runs a PowerShell script                                                       |
| `service`          | Starts a background process, waits until it is ready, stops it when its batch ends |
| `serial`           | Runs its commands one after another                                            |
| `parallel`         | Runs its commands at the same time                                             |
| `graph`            | Starts each of its commands as soon as the commands it depends on have finished |
| `foreachdirectory` | Runs its commands once for each directory it finds                             |
| `copycwdtotemp`    | Copies the working directory to a temporary directory, where the rest of its batch runs |

`serial`, `parallel`, `graph` and `foreachdirectory` are batches: they contain other commands, and can be nested to any depth. See [Commands](../commands/) for the attributes of each type, or run `porch config <type>` for an example.

Every command accepts these attributes:

| Attribute            | Description                                                                                      |
| -------------------- | ------------------------------------------------------------------------------------------------ |
| `type`               | The command type                                                                                 |
| `name`               | Label shown in the results, the TUI and the plan                                                 |
| `id`                 | Identifier for `depends_on` and for reading the command's outputs                                |
| `working_directory`  | Directory to run in, relative to the batch's directory. See [Path Inheritance](path-inheritance/) |
| `env`                | Environment variables, added to those of the batches above it                                    |
| `runs_on_condition`  | `success` (default), `error`, `always` or `exit-codes`. See [Flow Control](flow-control/)        |
| `runs_on_exit_codes` | Exit codes for `runs_on_condition: exit-codes`                                                   |
| `if`                 | Expression that must be true for the command to run                                              |
| `timeout`            | Maximum run time, as a Go duration such as `30s` or `45m`                                        |
| `depends_on`         | Ids of the commands that must finish first, for commands in a `graph` or at the top level        |

## How a workflow runs

The top-level commands of a configuration run one after another, as a `serial` batch in the directory porch was started in. If any top-level command uses `depends_on`, the top level runs as a graph instead (see [Dependencies Between Commands](flow-control/#dependencies-between-commands)).

In a serial batch, a command that fails stops the commands after it, except those whose `runs_on_condition` or `if` lets them run after a failure. A batch fails when any command in it fails, and the run exits non-zero when anything failed.

porch shows the run in the [TUI](../tui/) when stdout is a terminal and `CI` is not set. Otherwise it logs each command as it starts and finishes, and prints the results as a tree when the run ends. See [Output Control](../output/).

To see what a configuration will do before running it, use `porch plan`. See [Plan and Apply](plan-apply/).

## In this section

- [Path Inheritance](path-inheritance/): how working directories are resolved
- [Flow Control](flow-control/): conditions, `if` expressions, exit codes, dependencies and timeouts
- [Passing Data Between Commands](data-flow/): outputs, environment variables and `PATH` entries
- [HCL Configuration](hcl/): variables, locals, `dynamic` blocks and `for_each`
- [Plan and Apply](plan-apply/): preview, validate, save and apply a plan
