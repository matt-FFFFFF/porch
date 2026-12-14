+++
title = "Commands"
weight = 2
+++

Porch provides eight built-in command types for different execution patterns. Each command type serves a specific purpose and has its own configuration options.

## Overview

| Command Type                           | Purpose                                      | Execution Mode |
| -------------------------------------- | -------------------------------------------- | -------------- |
| [Shell](shell/)                        | Execute shell commands                       | Single         |
| [PowerShell](pwsh/)                    | Execute PowerShell scripts                   | Single         |
| [Service](service/)                    | Run a background service for later steps     | Single         |
| [Serial](serial/)                      | Run commands sequentially                    | Container      |
| [Parallel](parallel/)                  | Run commands concurrently                    | Container      |
| [Graph](graph/)                        | Run commands as a dependency graph           | Container      |
| [ForEach Directory](foreachdirectory/) | Execute commands in multiple directories     | Container      |
| [Copy to Temp](copycwdtotemp/)         | Copy working directory to temporary location | Utility        |

## Single Commands

Single commands execute a single task:

- **[Shell](shell/)**: Execute any shell command or script
- **[PowerShell](pwsh/)**: Execute PowerShell scripts (Windows, Linux, macOS)
- **[Service](service/)**: Start a background service, wait until it is ready, and stop it when its batch ends

## Container Commands

Container commands group and control the execution of other commands:

- **[Serial](serial/)**: Execute commands one after another
- **[Parallel](parallel/)**: Execute commands simultaneously
- **[Graph](graph/)**: Start each command as soon as its dependencies have finished
- **[ForEach Directory](foreachdirectory/)**: Execute commands for each directory found

## Utility Commands

Utility commands provide special functionality:

- **[Copy to Temp](copycwdtotemp/)**: Create isolated temporary environments

## Common Attributes

All commands share these common attributes:

- **`type`** (required): The command type
- **`name`** (required): Descriptive name for the command
- **`working_directory`** (optional): Working directory for execution
- **`env`** (optional): Environment variables as key-value pairs
- **`runs_on_condition`** (optional): When to run (`success`, `error`, `always`, `exit-codes`)
- **`runs_on_exit_codes`** (optional): Specific exit codes that trigger execution
- **`id`** (optional): Identifies the command, so commands in the same graph can depend on it
- **`depends_on`** (optional): Ids of sibling commands that must finish first. Only allowed in a [graph](graph/) or at the top level
- **`timeout`** (optional): Maximum time the command or batch may run, as a Go duration (e.g. `30s`, `45m`). See [Timeouts and Cancellation](../advanced/stopping-commands/)

See individual command pages for type-specific attributes and detailed examples.
