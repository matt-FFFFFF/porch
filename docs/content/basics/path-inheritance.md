+++
title = "Path Inheritance"
weight = 2
+++

Every command runs in a working directory. A command inherits the working directory of the batch it is in, and its own `working_directory` changes it relative to that.

## Resolution rules

1. The top level of a configuration runs in the directory porch was started in. This holds for YAML and HCL, wherever the configuration file is.
2. A command without `working_directory` runs in its batch's directory.
3. A relative `working_directory` is joined to the batch's directory.
4. An absolute `working_directory` is used as it is.

The resolved directory then becomes the starting point for the commands inside that command, if it is a batch.

`porch plan` shows the resolved directory of every command as `cwd`. See [Plan and Apply](../plan-apply/).

## Relative paths

```yaml
name: "Build Workflow"
commands:
  - type: "serial"
    name: "Build Steps"
    working_directory: "./project"
    commands:
      - type: "shell"
        name: "Install Dependencies"
        command_line: "npm install"
        # Runs in ./project (inherited)

      - type: "shell"
        name: "Build Subpackage"
        working_directory: "packages/core"
        command_line: "npm run build"
        # Runs in ./project/packages/core

      - type: "shell"
        name: "Run Tests"
        working_directory: ".."
        command_line: "npm test"
        # Runs in . (one level up from ./project)
```

## Absolute paths

An absolute path ignores the batch's directory. The commands after it are not affected:

```yaml
name: "Multi-Project Build"
commands:
  - type: "serial"
    name: "Build All Projects"
    working_directory: "./frontend"
    commands:
      - type: "shell"
        name: "Build Frontend"
        command_line: "npm run build"
        # Runs in ./frontend

      - type: "shell"
        name: "Build Backend"
        working_directory: "/home/user/projects/backend"
        command_line: "go build"
        # Runs in /home/user/projects/backend

      - type: "shell"
        name: "Package Frontend"
        command_line: "tar -czf dist.tar.gz dist/"
        # Runs in ./frontend
```

Absolute paths make a workflow depend on the machine it runs on, so prefer relative paths.

## foreachdirectory

A `foreachdirectory` command looks for directories under its own working directory. With `working_directory_strategy: "item_relative"`, the commands for each directory run in that directory. With `"none"`, they run in the `foreachdirectory` command's directory.

```yaml
name: "Monorepo Tests"
commands:
  - type: "foreachdirectory"
    name: "Test Each Package"
    working_directory: "./packages"
    mode: "parallel"
    depth: 1
    include_hidden: false
    working_directory_strategy: "item_relative"
    commands:
      - type: "shell"
        name: "Run Package Tests"
        command_line: "npm test"
        # Runs in ./packages/<package-name>
```

See [foreachdirectory](../../commands/foreachdirectory/).

## copycwdtotemp

A `copycwdtotemp` command copies its working directory to a new temporary directory. The commands after it in the same batch run in the copy, and relative paths in those commands, and in the batches they contain, are resolved against the copy:

```yaml
name: "Isolated Build"
commands:
  - type: "copycwdtotemp"
    name: "Copy to Temp"
    working_directory: "./src"
    # Copies ./src to a new temporary directory

  - type: "shell"
    name: "Build in Isolation"
    command_line: "make build"
    # Runs in the temporary copy of ./src

  - type: "shell"
    name: "Test Subpackage"
    working_directory: "pkg"
    command_line: "make test"
    # Runs in pkg inside the temporary copy
```

A `copycwdtotemp` command must be directly inside a `serial` batch (including the top level) or a `foreachdirectory` command, so that the commands after it run in order. Because the temporary directory is new on every run, `porch plan` shows the working directory of the commands after it as *(known after apply)*. See [copycwdtotemp](../../commands/copycwdtotemp/).
