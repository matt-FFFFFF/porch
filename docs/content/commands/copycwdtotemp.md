+++
title = "Copy to Temp Command"
weight = 8
+++

The `copycwdtotemp` command copies its working directory to a new temporary directory. The commands after it in the same batch then run in the copy, so they can change files, build or run destructive tests without touching the original.

## Attributes

### Required

- **`type: "copycwdtotemp"`**
- **`name`**: Name of the command

### Optional

- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout` and `id`. `working_directory` is the directory to copy; it defaults to the batch's working directory.

## Where It Can Be Used

The commands after a `copycwdtotemp` must run in a known order, so it must be a direct child of:

- a [`serial`](../serial/) batch,
- a [`foreachdirectory`](../foreachdirectory/) command, where each item gets its own copy, or
- the top level of a configuration (or of an HCL `workflow`), as long as no top-level command uses `depends_on`.

Anywhere else, such as in a `parallel` or `graph` command, porch reports an error when it loads the configuration. To run a parallel batch or a graph in a copy, put it after the `copycwdtotemp` in a serial batch.

## How It Works

1. Porch creates a directory named `porch_` followed by 8 random characters in the system temporary directory (`$TMPDIR` on macOS and Linux, or `/tmp` when it is not set; `%TMP%` or `%TEMP%` on Windows).
2. It copies everything in the working directory into it, including hidden files and directories. File permissions are kept, and symbolic links are copied as links.
3. The rest of the batch runs in the copy. A relative `working_directory` on a later command is resolved against the copy; an absolute one is used as it is.

The change of directory stays inside the batch: the commands after the batch run in the original directory. `porch plan` shows the working directory of the commands after a `copycwdtotemp` as known after apply.

Porch does not delete the copy when the run ends.

## Example

```yaml
name: "Isolated Testing"
commands:
  - type: "serial"
    name: "Test in a Copy"
    commands:
      - type: "copycwdtotemp"
        name: "Copy Source"
        working_directory: "./src" # copies ./src

      - type: "shell"
        name: "Generate Fixtures"
        command_line: "./generate-fixtures.sh" # writes into the copy

      - type: "parallel"
        name: "Tests"
        commands:
          - { type: "shell", name: "Unit", command_line: "go test ./..." }
          - { type: "shell", name: "Race", command_line: "go test -race ./..." }

  - type: "shell"
    name: "Report"
    command_line: "pwd" # runs in the original directory
```

## Getting Files Out of the Copy

To use files built in the copy after the batch, export the copy's path through `PORCH_ENV` (macOS and Linux), and copy the files out:

```yaml
name: "Build in a Copy"
commands:
  - type: "serial"
    name: "Build"
    commands:
      - { type: "copycwdtotemp", name: "Copy" }
      - type: "shell"
        name: "Make"
        command_line: |
          make build && echo "BUILD_DIR=$PWD" >> "$PORCH_ENV"

  - type: "shell"
    name: "Collect and Clean Up"
    command_line: 'mkdir -p ./dist && cp -R "$BUILD_DIR/dist/." ./dist/ && rm -rf "$BUILD_DIR"'
```

See [Passing Data Between Commands](../../basics/data-flow/).

## With ForEach Directory

In a `foreachdirectory`, each item copies its own working directory:

```yaml
- type: "foreachdirectory"
  name: "Test Each Module in Isolation"
  working_directory: "./modules"
  mode: "parallel"
  depth: 1
  working_directory_strategy: "item_relative"
  commands:
    - type: "copycwdtotemp"
      name: "Copy Module" # copies ./modules/<item>

    - type: "shell"
      name: "Test"
      command_line: "npm test" # runs in the module's copy
```

## HCL

```hcl
command {
  type = "serial"
  name = "Test in a Copy"

  command {
    type              = "copycwdtotemp"
    name              = "Copy Source"
    working_directory = "./src"
  }

  command {
    type         = "shell"
    name         = "Test"
    command_line = "go test ./..."
  }
}
```

## Related

- [Path Inheritance](../../basics/path-inheritance/): how working directories are resolved
- [Serial Command](../serial/): run commands one after another
