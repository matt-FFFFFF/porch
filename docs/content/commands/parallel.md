+++
title = "Parallel Command"
weight = 5
+++

The `parallel` command starts all of its commands at once, or as many as `max_parallel` allows, and waits for all of them to finish.

## Attributes

### Required

- **`type: "parallel"`**
- **`name`**: Name of the batch

### Optional

- **`commands`**: The commands to run.
- **`command_group`**: YAML only. The name of a command group to run, instead of `commands`. Setting both is an error.
- **`max_parallel`**: Maximum number of commands to run at once. `0`, the default, means no limit.
- **`fail_fast`**: When a command fails, cancel the commands still running or waiting. Defaults to the `--fail-fast` flag.
- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout`, `id` and `depends_on`. A `timeout` covers the whole batch.

The commands in a parallel batch can't use `depends_on`, and a [`copycwdtotemp`](../copycwdtotemp/) command can't be one of them.

## Example

```yaml
name: "Checks"
commands:
  - type: "parallel"
    name: "Run All Checks"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "go test ./..."

      - type: "shell"
        name: "Lint"
        command_line: "golangci-lint run"

      - type: "shell"
        name: "Security Scan"
        command_line: "gosec ./..."
```

## How a Parallel Batch Runs

1. All commands start at once, up to `max_parallel` at a time if it is set. `porch run --max-processes N` also limits how many processes run at once across the whole run.
2. There is no previous command, so the commands' `runs_on_condition` is not checked. An `if` expression is.
3. The commands run independently. A failure or a `skip_exit_codes` code in one command doesn't affect the others, unless `fail_fast` is set.
4. The commands don't see each other's outputs or exported environment variables. The commands after the batch see all of them. See [Passing Data Between Commands](../../basics/data-flow/).
5. The batch waits for every command, and fails if any of them failed.

The children inherit the batch's working directory and `env`:

```yaml
- type: "parallel"
  name: "Cross-Platform Builds"
  working_directory: "./cmd/app"
  env:
    CGO_ENABLED: "0"
  commands:
    - type: "shell"
      name: "Linux Build"
      command_line: "go build -o dist/app-linux ."
      env:
        GOOS: "linux"

    - type: "shell"
      name: "macOS Build"
      command_line: "go build -o dist/app-darwin ."
      env:
        GOOS: "darwin"
```

## Limiting Concurrency

Use `max_parallel` to stop a wide batch from overloading the machine. The other commands wait until a running one finishes:

```yaml
- type: "parallel"
  name: "Integration Suites"
  max_parallel: 2
  commands:
    - { type: "shell", name: "Suite A", command_line: "make itest-a" }
    - { type: "shell", name: "Suite B", command_line: "make itest-b" }
    - { type: "shell", name: "Suite C", command_line: "make itest-c" } # starts when A or B finishes
```

## Failing Fast

With `fail_fast: true`, the first failing command cancels the others. Running commands are sent SIGTERM, then SIGKILL after the grace period (`--kill-grace-period`, default `10s`), and are marked **cancelled**. Commands still waiting for a `max_parallel` slot are marked cancelled without starting. The batch fails because of the command that failed.

```yaml
- type: "parallel"
  name: "Checks"
  fail_fast: true
  commands:
    - { type: "shell", name: "Lint", command_line: "make lint" } # fails after 5s
    - { type: "shell", name: "Long Tests", command_line: "make test" } # cancelled when Lint fails
```

`porch run --fail-fast` turns fail-fast on for every parallel batch, graph and parallel `foreachdirectory` that doesn't set `fail_fast` itself. See [Timeouts and Cancellation](../../advanced/stopping-commands/).

## After the Batch

The batch's result decides whether the next command in its serial batch runs. To run a step whatever happened in the batch, use `runs_on_condition: always`:

```yaml
name: "Tests"
commands:
  - type: "parallel"
    name: "Test Suites"
    commands:
      - { type: "shell", name: "Suite 1", command_line: "./test1.sh" }
      - { type: "shell", name: "Suite 2", command_line: "./test2.sh" }

  - type: "shell"
    name: "Generate Report"
    command_line: "./test-report.sh"
    runs_on_condition: "always"
```

## Nested Batches

Put a serial batch inside a parallel one to run independent pipelines side by side:

```yaml
- type: "parallel"
  name: "Services"
  commands:
    - type: "serial"
      name: "Frontend"
      commands:
        - { type: "shell", name: "Build", command_line: "npm run build" }
        - { type: "shell", name: "Test", command_line: "npm test" }

    - type: "serial"
      name: "Backend"
      commands:
        - { type: "shell", name: "Build", command_line: "go build ./..." }
        - { type: "shell", name: "Test", command_line: "go test ./..." }
```

When some commands depend on others but not in a simple chain, use a [graph](../graph/) instead.

## HCL

In an HCL configuration, the commands of a batch are nested `command` blocks, and `max_parallel`, `fail_fast` and `timeout` are attributes of the batch's `command` block. See [HCL Configuration](../../basics/hcl/).

```hcl
command {
  type         = "parallel"
  name         = "Checks"
  max_parallel = 2
  fail_fast    = true
  timeout      = "30m"

  command {
    type         = "shell"
    name         = "Lint"
    command_line = "make lint"
  }

  command {
    type         = "shell"
    name         = "Test"
    command_line = "make test"
  }
}
```

## Related

- [Serial Command](../serial/): run commands one after another
- [Graph Command](../graph/): run commands as a dependency graph
- [ForEach Directory](../foreachdirectory/): run commands in many directories at once
- [Timeouts and Cancellation](../../advanced/stopping-commands/)
