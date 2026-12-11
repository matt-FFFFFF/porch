+++
title = "Parallel Command"
weight = 4
+++

The `parallel` command executes a list of commands concurrently, allowing independent tasks to run simultaneously for optimal performance.

## Attributes

### Required

- **`type: "parallel"`**: Identifies this as a parallel batch command
- **`name`**: Descriptive name for the command batch

### Optional

- **`working_directory`**: Directory inherited by all child commands
- **`env`**: Environment variables inherited by all child commands
- **`runs_on_condition`**: When to run (`success`, `error`, `always`, `exit-codes`)
- **`runs_on_exit_codes`**: Specific exit codes that trigger execution
- **`commands`**: List of commands to execute (either this or `command_group`)
- **`command_group`**: Reference to a named command group (either this or `commands`)
- **`max_parallel`**: Maximum number of child commands to run at once (`0`, the default, means no limit)
- **`fail_fast`**: When a child fails, cancel the children still running or waiting (defaults to the `--fail-fast` flag)
- **`timeout`**: Maximum time for the whole batch, as a Go duration (e.g. `10m`)

## Basic Example

```yaml
name: "Parallel Tests"
commands:
  - type: "parallel"
    name: "Run All Tests"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "go test ./..."

      - type: "shell"
        name: "Linting"
        command_line: "golangci-lint run"

      - type: "shell"
        name: "Security Scan"
        command_line: "gosec ./..."
```

## Execution Flow

In parallel execution:

1. All commands start simultaneously, up to `max_parallel` at a time if it is set
2. Commands run independently of each other
3. The batch waits for all commands to complete
4. If any command fails, the batch is marked as failed
5. All commands run to completion regardless of individual failures, unless `fail_fast` is set

```yaml
- type: "parallel"
  name: "Quality Checks"
  commands:
    - type: "shell"
      name: "Test Suite 1"
      command_line: "test-suite-1.sh"
      # Starts immediately

    - type: "shell"
      name: "Test Suite 2"
      command_line: "test-suite-2.sh"
      # Starts immediately (concurrent with Suite 1)

    - type: "shell"
      name: "Test Suite 3"
      command_line: "test-suite-3.sh"
      # Starts immediately (concurrent with Suite 1 & 2)
```

## Limiting Concurrency

Use `max_parallel` to stop a wide batch from overloading a small machine. Extra commands wait until a running one finishes:

```yaml
- type: "parallel"
  name: "Integration Suites"
  max_parallel: 2
  commands:
    - { type: "shell", name: "Suite A", command_line: "make itest-a" }
    - { type: "shell", name: "Suite B", command_line: "make itest-b" }
    - { type: "shell", name: "Suite C", command_line: "make itest-c" } # starts when A or B finishes
```

To limit the number of processes across the whole run, including nested batches, use `porch run --max-processes N`.

## Failing Fast

With `fail_fast: true`, the first failing child cancels its siblings. Running siblings are sent SIGTERM, then SIGKILL after the grace period (`--kill-grace-period`, default 10s), and are marked **cancelled** (⊘). Children still waiting for a `max_parallel` slot are marked cancelled without starting. Cancelled commands don't count as failures on their own; the batch fails because of the child that failed.

```yaml
- type: "parallel"
  name: "Checks"
  fail_fast: true
  commands:
    - { type: "shell", name: "Lint", command_line: "make lint" } # fails after 5s
    - { type: "shell", name: "Long Tests", command_line: "make test" } # cancelled when Lint fails
```

`porch run --fail-fast` turns fail-fast on for every parallel batch that doesn't set `fail_fast` itself.

## Use Cases

Parallel execution is ideal for:

- **Independent tests**: Unit tests, integration tests, E2E tests
- **Quality checks**: Linting, security scans, code coverage
- **Multi-platform builds**: Building for different OS/architectures
- **Concurrent operations**: Tasks that don't depend on each other

```yaml
name: "Quality Assurance"
commands:
  - type: "parallel"
    name: "Run All Checks"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "npm run test:unit"

      - type: "shell"
        name: "Integration Tests"
        command_line: "npm run test:integration"

      - type: "shell"
        name: "ESLint"
        command_line: "npm run lint"

      - type: "shell"
        name: "TypeScript Check"
        command_line: "npm run type-check"

      - type: "shell"
        name: "Security Audit"
        command_line: "npm audit"
```

## Error Handling

All commands complete even if some fail:

```yaml
- type: "parallel"
  name: "Best Effort Tests"
  commands:
    - type: "shell"
      name: "Test 1"
      command_line: "test1.sh"
      # Continues even if other tests fail

    - type: "shell"
      name: "Test 2"
      command_line: "test2.sh"
      # Continues even if other tests fail

# Next command runs after all parallel commands complete
- type: "shell"
  name: "Generate Report"
  command_line: "test-report.sh"
  runs_on_condition: "always"
  # Runs whether parallel batch succeeded or failed
```

## Environment and Working Directory

Child commands inherit from the parallel batch:

```yaml
- type: "parallel"
  name: "Cross-Platform Builds"
  working_directory: "./dist"
  env:
    BUILD_VERSION: "1.0.0"
  commands:
    - type: "shell"
      name: "Linux Build"
      command_line: "build-linux.sh"
      env:
        GOOS: "linux"
      # Runs in ./dist with BUILD_VERSION and GOOS

    - type: "shell"
      name: "macOS Build"
      command_line: "build-macos.sh"
      env:
        GOOS: "darwin"
      # Runs in ./dist with BUILD_VERSION and GOOS
```

## Nested Batches

Combine parallel and serial execution:

```yaml
- type: "parallel"
  name: "Multi-Service Pipeline"
  commands:
    - type: "serial"
      name: "Frontend Pipeline"
      commands:
        - type: "shell"
          name: "Build Frontend"
          command_line: "npm run build"
        - type: "shell"
          name: "Test Frontend"
          command_line: "npm test"

    - type: "serial"
      name: "Backend Pipeline"
      commands:
        - type: "shell"
          name: "Build Backend"
          command_line: "go build"
        - type: "shell"
          name: "Test Backend"
          command_line: "go test ./..."
```

## Performance Considerations

Parallel execution provides performance benefits when:

- Tasks are I/O bound (network, disk)
- Tasks are independent (no shared state)
- System has multiple CPU cores

```yaml
# Fast: Parallel independent tasks
- type: "parallel"
  name: "Independent Downloads"
  commands:
    - type: "shell"
      name: "Download A"
      command_line: "wget url-a"
    - type: "shell"
      name: "Download B"
      command_line: "wget url-b"

# Better as serial: Dependent tasks
- type: "serial"
  name: "Dependent Tasks"
  commands:
    - type: "shell"
      name: "Build"
      command_line: "make build"
    - type: "shell"
      name: "Test"
      command_line: "make test" # Needs build output
```

## Best Practices

1. **Use for independent tasks**: Ensure tasks don't depend on each other
2. **Limit concurrency**: Use `max_parallel` or `--max-processes` for resource-intensive tasks
3. **Handle all errors**: Use `runs_on_condition: "always"` for cleanup
4. **Consider system resources**: Balance parallelism with available CPU/memory
5. **Use descriptive names**: Clear names help identify which task failed

## Related

- [Serial Command](serial/) - Execute commands sequentially
- [Flow Control](../basics/flow-control/) - Conditional execution
- [ForEach Directory](foreachdirectory/) - Parallel directory iteration

## HCL

In an HCL configuration, use a `command` block inside a `workflow` block. Nested commands are nested `command` blocks. See [HCL Configuration](../../basics/hcl/).

```hcl
command {
  type = "parallel"
  name = "example-parallel-command"

  command {
    type         = "shell"
    name         = "first-command"
    command_line = "echo 'First command (parallel)'"
  }

  command {
    type         = "shell"
    name         = "second-command"
    command_line = "echo 'Second command (parallel)'"
  }
}
```

`max_parallel`, `fail_fast` and `timeout` are attributes of the `command` block:

```hcl
command {
  type         = "parallel"
  name         = "checks"
  max_parallel = 2
  fail_fast    = true
  timeout      = "30m"
  # ...
}
```
