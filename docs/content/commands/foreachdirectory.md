+++
title = "ForEach Directory Command"
weight = 7
+++

The `foreachdirectory` command finds the directories under its working directory and runs its commands once for each of them, one directory at a time or several at once. Use it for monorepos and other multi-module projects.

## Attributes

### Required

- **`type: "foreachdirectory"`**
- **`name`**: Name of the command
- **`mode`**: `serial` to process one directory at a time, or `parallel` to process them at the same time

### Optional

- **`commands`**: The commands to run in each directory.
- **`command_group`**: YAML only. The name of a command group to run, instead of `commands`. Setting both is an error.
- **`depth`**: How many levels of directories to find. `1` finds the directories directly under the working directory, `2` also finds the directories inside those, and so on. `0`, the default, means no limit.
- **`include_hidden`**: Whether to include hidden directories (names starting with `.`) and the directories inside them. Defaults to `false`.
- **`working_directory_strategy`**: Where the commands run. `none` (default) runs them in the `foreachdirectory`'s working directory; `item_relative` runs them in the directory found.
- **`skip_on_not_exist`**: When the working directory doesn't exist, record the command as skipped instead of failing. Defaults to `false`.
- **`max_parallel`**: In `parallel` mode, the maximum number of directories to process at once. `0`, the default, means no limit.
- **`fail_fast`**: In `parallel` mode, when a directory fails, cancel the directories still running or waiting. Defaults to the `--fail-fast` flag.
- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout`, `id` and `depends_on`. `working_directory` is the directory to search. A `timeout` covers finding the directories and processing all of them.

The JSON schema (`porch config schema`) lists `depth`, `include_hidden` and `working_directory_strategy` as required, so set them if your editor validates against it.

## Example

```yaml
name: "Test All Modules"
commands:
  - type: "foreachdirectory"
    name: "Module Tests"
    working_directory: "./packages"
    mode: "parallel"
    depth: 1
    include_hidden: false
    working_directory_strategy: "item_relative"
    commands:
      - type: "shell"
        name: "Test"
        command_line: "npm test" # runs in ./packages/<each directory>
```

## How It Runs

1. When the command runs, porch lists the directories under its working directory, down to `depth` levels. Every directory found is an item, including directories that contain other items: with `depth: 0`, `a`, `a/b` and `a/b/c` are three items.
2. For each item, the commands run as a serial batch named `[<item>]`, with the environment variable `ITEM` set to the item's path relative to the working directory, such as `a/b`.
3. In `serial` mode the items are processed one after another. In `parallel` mode they are processed at the same time, up to `max_parallel`.
4. The command fails if any item failed. When no directories are found, it succeeds without running anything.

In the results and the TUI, the command is shown as `<name> (<mode>)` with one entry per item. Because the items are only known at run time, `porch plan` shows each command under a `foreachdirectory` once, as running once per item (known after apply).

Within one item, the commands behave as in a [serial batch](../serial/): a failure or a `skip_exit_codes` code skips the rest of that item's commands, and a [`copycwdtotemp`](../copycwdtotemp/) command makes the rest of the item run in a temporary copy. The commands can't use `depends_on`; put a [`graph`](../graph/) inside the `foreachdirectory` to use dependencies.

## Working Directory Strategy

With `item_relative`, each item's commands run in that directory:

```yaml
- type: "foreachdirectory"
  name: "Build Each Module"
  working_directory: "./modules"
  mode: "parallel"
  depth: 1
  working_directory_strategy: "item_relative"
  commands:
    - type: "shell"
      name: "Build"
      command_line: "go build ./..." # runs in ./modules/module1, ./modules/module2, ...
```

With `none`, the commands run in the `foreachdirectory`'s working directory, and use `ITEM` to find the directory:

```yaml
- type: "foreachdirectory"
  name: "Process Directories"
  working_directory: "./data"
  mode: "serial"
  depth: 1
  working_directory_strategy: "none"
  commands:
    - type: "shell"
      name: "Process"
      command_line: './process-dir.sh "$ITEM"' # runs in ./data, ITEM is "set1", "set2", ...
```

## Skipping Directories

A command that exits with one of its `skip_exit_codes` skips the rest of the commands for that directory, and the other directories are not affected:

```yaml
- type: "foreachdirectory"
  name: "Build Go Modules"
  working_directory: "./services"
  mode: "parallel"
  depth: 1
  working_directory_strategy: "item_relative"
  commands:
    - type: "shell"
      name: "Check for go.mod"
      command_line: |
        if [ ! -f go.mod ]; then
          echo "No go.mod in $ITEM, skipping" >&2
          exit 100
        fi
      skip_exit_codes: [100]

    - type: "shell"
      name: "Build"
      command_line: "go build ./..."
```

## A Working Directory That May Not Exist

By default, a `foreachdirectory` whose working directory doesn't exist fails. With `skip_on_not_exist: true` it is recorded as skipped instead, and the run doesn't fail. The commands after it in the same serial batch that use the default `runs_on_condition: success` are skipped too.

```yaml
- type: "foreachdirectory"
  name: "Plugin Tests"
  working_directory: "./plugins" # may not exist
  skip_on_not_exist: true
  mode: "serial"
  depth: 1
  working_directory_strategy: "item_relative"
  commands:
    - { type: "shell", name: "Test", command_line: "make test" }
```

## HCL

In an HCL configuration, the commands for each directory are nested `command` blocks. Command groups are not available in HCL. See [HCL Configuration](../../basics/hcl/).

```hcl
command {
  type                       = "foreachdirectory"
  name                       = "Module Tests"
  working_directory          = "./packages"
  mode                       = "parallel"
  depth                      = 1
  include_hidden             = false
  working_directory_strategy = "item_relative"
  max_parallel               = 4

  command {
    type         = "shell"
    name         = "Test"
    command_line = "npm test"
  }
}
```

## Related

- [Path Inheritance](../../basics/path-inheritance/): how working directories are resolved
- [Parallel Command](../parallel/): `max_parallel` and `fail_fast`
- [Flow Control](../../basics/flow-control/): skip codes and run conditions
