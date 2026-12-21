+++
title = "Flow Control"
weight = 3
+++

porch decides whether each command runs from the results of the commands before it, its `if` expression and its dependencies. Exit codes can mark a command as succeeded, skipped or failed, and timeouts stop commands that run too long.

## Conditional Execution

Every command can set `runs_on_condition` to say when it runs, based on the result of the command before it in a serial batch, or of its dependencies in a graph.

### Run Conditions

There are four run conditions:

| Condition    | Description                                             |
| ------------ | ------------------------------------------------------- |
| `success`    | Run only if all previous commands succeeded (default)   |
| `error`      | Run only if a previous command failed                   |
| `always`     | Run regardless of previous command results              |
| `exit-codes` | Run only if previous command exited with specific codes |

### Example: Basic Conditions

```yaml
name: "Conditional Workflow"
commands:
  - type: "shell"
    name: "Primary Task"
    command_line: "make build"
    # runs_on_condition defaults to "success"

  - type: "shell"
    name: "Success Handler"
    command_line: "echo 'Build succeeded, deploying...'"
    runs_on_condition: "success"

  - type: "shell"
    name: "Error Handler"
    command_line: "echo 'Build failed, cleaning up...'"
    runs_on_condition: "error"

  - type: "shell"
    name: "Always Cleanup"
    command_line: "rm -rf temp/"
    runs_on_condition: "always"
```

### Exit Code Conditions

For fine-grained control, use `exit-codes` condition with `runs_on_exit_codes`:

```yaml
name: "Exit Code Handling"
commands:
  - type: "shell"
    name: "Check Database"
    command_line: "db-check.sh"

  - type: "shell"
    name: "Handle Warning"
    command_line: "echo 'Database has warnings'"
    runs_on_condition: "exit-codes"
    runs_on_exit_codes: [1, 2] # Run on warning codes

  - type: "shell"
    name: "Handle Critical Error"
    command_line: "echo 'Critical database error'"
    runs_on_condition: "exit-codes"
    runs_on_exit_codes: [3, 4, 5] # Run on critical codes
```

A command that is skipped does not change the result the next command is checked against. Here, when "Handle Warning" is skipped, "Handle Critical Error" is still checked against the exit code of "Check Database". When "Handle Warning" runs, "Handle Critical Error" is checked against its exit code, 0, and is skipped.

## If Expressions

A command with an `if` field runs only when the expression is true. Otherwise it is recorded as **skipped**, with the expression as the reason, in the results tree, the JSON results and the progress events. A command skipped this way does not skip the rest of its batch.

```yaml
- type: "shell"
  name: "Go tests"
  if: "exists('go.mod') && env.SKIP_TESTS != 'true'"
  command_line: "go test ./..."
```

Expressions use the [expr language](https://expr-lang.org/docs/language-definition) and can read:

| Expression                     | Value                                                                                   |
| ------------------------------ | --------------------------------------------------------------------------------------- |
| `env.NAME`                     | An environment variable the command will see, or `""` when it is not set               |
| `commands.<id>.outputs.<name>` | An output of an earlier command, or `""` (see [Passing Data]({{% relref "data-flow" %}})) |
| `exists('path')`               | Whether a file or directory exists, relative to the command's working directory        |
| `success()`                    | No command in the whole run has failed or been cancelled so far                         |
| `failure()`                    | A command somewhere in the run has failed                                               |
| `cancelled()`                  | A command in the run was cancelled, or porch was interrupted                            |
| `always()`                     | Always true                                                                             |

The expression may also be written as `${{ ... }}`, as in GitHub Actions. An expression that can't be evaluated fails the command, and one with a syntax error is reported when the configuration is loaded.

### How `if` and `runs_on_condition` combine

- An `if` that calls `success()`, `failure()`, `cancelled()` or `always()` **replaces** `runs_on_condition`. Unlike `runs_on_condition`, those functions see the whole run, not just the previous command in the batch. That lets a cleanup step run "if anything in this run has failed so far":

  ```yaml
  - type: "shell"
    name: "Collect logs"
    if: "failure()"
    command_line: "./collect-logs.sh"
  ```

- Any other `if` is checked after `runs_on_condition`, so both must allow the command to run.
- In a `parallel` batch only `if` is checked, since there is no previous command.
- In a `graph`, a command whose dependency was skipped is skipped too, unless its `if` calls a status function.

## Skip Controls

A command can end its batch early, without failing, by exiting with one of its **skip exit codes**. Use this for optional steps.

### Skip Exit Codes

Define exit codes that should skip remaining commands using `skip_exit_codes`:

```yaml
name: "Optional Steps"
commands:
  - type: "serial"
    name: "Build Pipeline"
    commands:
      - type: "shell"
        name: "Check Prerequisites"
        command_line: |
          if [ -z "$DEPLOY_KEY" ]; then
            echo "DEPLOY_KEY not set. Skipping deployment." 1>&2
            exit 99
          fi
        skip_exit_codes: [99]

      - type: "shell"
        name: "Deploy"
        command_line: "deploy.sh"
        # This will be skipped if previous command exits with 99
```

When a command exits with a skip code:

1. The command counts as successful, and the results show the skip as its reason
2. The remaining commands in the same batch are skipped
3. The batch counts as successful, so the commands after the batch run as usual
4. The run does not fail

### Practical Skip Example

```yaml
name: "Feature Flag Workflow"
commands:
  - type: "shell"
    name: "Check Feature Flag"
    command_line: |
      if [ "$ENABLE_FEATURE_X" != "true" ]; then
        echo "Feature X is disabled. Skipping tests." 1>&2
        exit 100
      fi
    skip_exit_codes: [100]

  - type: "shell"
    name: "Run Feature X Tests"
    command_line: "npm run test:feature-x"
    # Skipped if feature flag is not set

  - type: "shell"
    name: "Deploy Feature X"
    command_line: "deploy-feature-x.sh"
    # Also skipped if feature flag is not set
```

### Skipping Only the Current Command

A command that exits with code **78** is recorded as skipped, but unlike `skip_exit_codes` the rest of its batch still runs, as if the command had not run. In a graph, the commands that depend on it run as if it had succeeded.

```yaml
- type: "shell"
  name: "Publish docs"
  command_line: |
    if [ -z "$DOCS_TOKEN" ]; then
      echo "No DOCS_TOKEN, skipping" >&2
      exit 78
    fi
    ./publish-docs.sh
```

`success_exit_codes` and `skip_exit_codes` take precedence if they list 78.

## Success Exit Codes

By default, only exit code `0` indicates success. You can customize this using `success_exit_codes`:

```yaml
name: "Custom Success Codes"
commands:
  - type: "shell"
    name: "Run Tool"
    command_line: "my-tool.sh"
    success_exit_codes: [0, 1, 2]
    # Exits 0, 1, or 2 are considered successful
    skip_exit_codes: [3]
    # Exit 3 skips remaining commands
    # Any other exit code is a failure
```

### Exit Code Priorities

When a command exits, porch checks its exit code in this order:

1. **Success codes** (`success_exit_codes`): If matched, continue normally
2. **Skip codes** (`skip_exit_codes`): If matched, skip remaining commands
3. **Exit code 78**: Mark only this command as skipped
4. **Default**: Any other exit code is treated as a failure

## Error Handling

### Serial Batch Errors

In serial execution, an error stops subsequent commands unless they have `runs_on_condition: "error"` or `runs_on_condition: "always"`:

```yaml
name: "Error Handling in Serial"
commands:
  - type: "serial"
    name: "Build and Test"
    commands:
      - type: "shell"
        name: "Build"
        command_line: "make build"

      - type: "shell"
        name: "Test"
        command_line: "make test"
        # Skipped if Build fails

      - type: "shell"
        name: "Cleanup on Error"
        command_line: "make clean"
        runs_on_condition: "error"
        # Only runs if Build or Test fails

      - type: "shell"
        name: "Always Log"
        command_line: "save-log.sh"
        runs_on_condition: "always"
        # Always runs
```

### Parallel Batch Errors

In a parallel batch, all commands run at the same time and the batch fails if any of them fails. By default, the others run to the end; set `fail_fast: true` on the batch, or pass `--fail-fast`, to cancel them as soon as one fails:

```yaml
name: "Parallel Error Handling"
commands:
  - type: "parallel"
    name: "Run All Tests"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "npm run test:unit"

      - type: "shell"
        name: "Integration Tests"
        command_line: "npm run test:integration"

      - type: "shell"
        name: "E2E Tests"
        command_line: "npm run test:e2e"
    # All three run concurrently
    # If any fail, the batch reports an error
    # Add fail_fast: true to cancel the others as soon as one fails

  - type: "shell"
    name: "Generate Report"
    command_line: "test-report.sh"
    runs_on_condition: "always"
    # Runs regardless of test results
```

## Dependencies Between Commands

Give a command an `id`, and list ids in another command's `depends_on`, to start that command as soon as the ones it needs have finished. This works:

- inside a [`graph` command](../../commands/graph/), and
- on the top-level `commands` of a configuration, or the commands of an HCL `workflow`.

When no top-level command uses `depends_on`, the top level runs one command after another. When any of them does, the top level runs as a graph: commands without `depends_on` start at once, and the others start when their dependencies are done.

```yaml
name: "Jobs"
commands:
  - type: "serial"
    name: "Job 1"
    id: "job1"
    depends_on: ["job3"] # starts when Job 3 is done
    commands: [...]
  - type: "serial"
    name: "Job 2"
    depends_on: ["job1", "job4"] # starts when Job 1 and Job 4 are done
    commands: [...]
  - type: "serial"
    name: "Job 3" # starts at once
    id: "job3"
    commands: [...]
  - type: "serial"
    name: "Job 4" # starts at once
    id: "job4"
    commands: [...]
```

When the top level runs as a graph:

- A failure only skips the commands that depend on it, where in a serial top level it skips every later command with the default `runs_on_condition`. The run still fails, and `--fail-fast` cancels everything else.
- A command's `runs_on_condition` is checked against its dependencies rather than the command before it. See [How dependencies decide whether a command runs](../../commands/graph/#how-dependencies-decide-whether-a-command-runs).

porch checks ids and dependencies when it loads the configuration: duplicate ids, unknown ids and cycles are reported before anything runs.

## Timeouts

Any command or batch can set `timeout`, as a Go duration. When it expires, porch stops the command (SIGTERM, then SIGKILL after the grace period), marks it **timed out** (⏱) and treats it as a failure, so `runs_on_condition: "error"` handlers still run:

```yaml
- type: "shell"
  name: "Integration Tests"
  command_line: "make itest"
  timeout: "45m"

- type: "shell"
  name: "Collect Logs"
  command_line: "collect-logs.sh"
  runs_on_condition: "error"
  # Runs if the tests fail or time out
```

See [Timeouts and Cancellation](../../advanced/stopping-commands/) for the details.

## Tolerating Errors

To let a workflow carry on past a command that may fail, treat more of its exit codes as success:

### Method 1: Success Exit Codes

```yaml
- type: "shell"
  name: "Optional Linter"
  command_line: "optional-lint.sh"
  success_exit_codes: [0, 1]
  # Both 0 and 1 are considered successful
```

### Method 2: In a Batch

```yaml
- type: "serial"
  name: "Best Effort Tasks"
  commands:
    - type: "shell"
      name: "Task 1"
      command_line: "task1.sh"

    - type: "shell"
      name: "Task 2 (Best Effort)"
      command_line: "task2.sh"
      success_exit_codes: [0, 1, 2, 3, 4, 5]
      # Any exit code up to 5 continues workflow

    - type: "shell"
      name: "Task 3"
      command_line: "task3.sh"
      # Will run even if Task 2 "fails"
```

## Complete Example

```yaml
name: "CI Pipeline"
commands:
  - type: "shell"
    name: "Build"
    command_line: "make build"

  - type: "parallel"
    name: "Tests"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "make test-unit"

      - type: "shell"
        name: "Integration Tests"
        command_line: "make test-integration"
        timeout: "30m"

  - type: "serial"
    name: "Deploy"
    # Runs only if Build and Tests succeeded
    commands:
      - type: "shell"
        name: "Check Deploy Flag"
        command_line: |
          if [ "$DEPLOY" != "true" ]; then
            echo "Deployment disabled." >&2
            exit 99
          fi
        skip_exit_codes: [99]
        # Exit 99 skips the rest of Deploy without failing

      - type: "shell"
        name: "Deploy to Staging"
        command_line: "deploy.sh staging"

      - type: "shell"
        name: "Rollback"
        command_line: "rollback.sh"
        runs_on_condition: "error"
        # Runs only if Deploy to Staging failed

  - type: "shell"
    name: "Send Notification"
    command_line: "notify.sh"
    if: "always()"
    # Runs whatever happened earlier in the run
```
