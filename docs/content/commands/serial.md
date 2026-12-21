+++
title = "Serial Command"
weight = 4
+++

The `serial` command runs its commands one after another, in the order they are listed. Each command starts when the one before it has finished, and whether it runs depends on that command's result.

The top-level `commands` of a configuration run as a serial batch, unless one of them uses `depends_on`.

## Attributes

### Required

- **`type: "serial"`**
- **`name`**: Name of the batch

### Optional

- **`commands`**: The commands to run.
- **`command_group`**: YAML only. The name of a command group to run, instead of `commands`. Setting both is an error.
- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout`, `id` and `depends_on`. A `timeout` covers the whole batch.

The commands in a serial batch can't use `depends_on`. To use dependencies inside a serial batch, put a [`graph`](../graph/) in it.

## Example

```yaml
name: "Build Pipeline"
commands:
  - type: "serial"
    name: "Build Steps"
    working_directory: "./app"
    env:
      NODE_ENV: "production"
    commands:
      - type: "shell"
        name: "Install Dependencies"
        command_line: "npm ci"

      - type: "shell"
        name: "Build"
        command_line: "npm run build"

      - type: "shell"
        name: "Test"
        working_directory: "tests" # runs in ./app/tests
        command_line: "npm test"
```

The children inherit the batch's working directory and `env`. A relative `working_directory` on a child is resolved against the batch's. See [Path Inheritance](../../basics/path-inheritance/).

## How a Serial Batch Runs

1. The commands run in order.
2. Before each command starts, its `runs_on_condition` is checked against the result of the command before it. With the default, `success`, a command is skipped when the one before it failed. A skipped command doesn't change what the next command sees, so one failure skips every later command that uses `success`.
3. A command whose exit code is in its `skip_exit_codes` skips the later commands that use `success` or `error`. The batch still succeeds.
4. Each command sees the outputs and environment variables that the commands before it exported. See [Passing Data Between Commands](../../basics/data-flow/).
5. After a [`copycwdtotemp`](../copycwdtotemp/) command, the rest of the batch runs in the temporary copy.
6. The batch fails if any of its commands failed.

When the batch is stopped (a `timeout`, `fail_fast` elsewhere, or Ctrl-C), the commands that haven't started are recorded as not run, including those with `runs_on_condition: always`.

## Error Handling

```yaml
- type: "serial"
  name: "Build with Error Handling"
  commands:
    - type: "shell"
      name: "Build"
      command_line: "make build"

    - type: "shell"
      name: "Test"
      command_line: "make test" # skipped if Build fails

    - type: "shell"
      name: "Cleanup on Error"
      command_line: "make clean"
      runs_on_condition: "error" # runs if Test failed, or if Build failed and Test was skipped

    - type: "shell"
      name: "Always Notify"
      command_line: "./notify.sh"
      runs_on_condition: "always"
```

An `if` expression that calls `failure()`, `success()`, `cancelled()` or `always()` replaces `runs_on_condition` and looks at the whole run, not only the previous command. See [Flow Control](../../basics/flow-control/).

## Nested Batches

```yaml
- type: "serial"
  name: "Complete Pipeline"
  commands:
    - type: "shell"
      name: "Setup"
      command_line: "./setup.sh"

    - type: "parallel"
      name: "Quality Checks"
      commands:
        - { type: "shell", name: "Tests", command_line: "make test" }
        - { type: "shell", name: "Lint", command_line: "make lint" }

    - type: "shell"
      name: "Deploy"
      command_line: "./deploy.sh" # runs only if every check passed
```

## Command Groups

In YAML, a named group of commands can be reused with `command_group`:

```yaml
name: "Workflow with Command Groups"

command_groups:
  - name: "build-steps"
    commands:
      - { type: "shell", name: "Install", command_line: "npm ci" }
      - { type: "shell", name: "Build", command_line: "npm run build" }

commands:
  - type: "serial"
    name: "Execute Build"
    command_group: "build-steps"
```

## HCL

In an HCL configuration, the commands of a batch are nested `command` blocks. Command groups are not available in HCL. See [HCL Configuration](../../basics/hcl/).

```hcl
command {
  type = "serial"
  name = "Build Steps"

  command {
    type         = "shell"
    name         = "Install Dependencies"
    command_line = "npm ci"
  }

  command {
    type         = "shell"
    name         = "Build"
    command_line = "npm run build"
  }
}
```

## Related

- [Parallel Command](../parallel/): run commands at the same time
- [Graph Command](../graph/): run commands as a dependency graph
- [Flow Control](../../basics/flow-control/): run conditions and error handling
