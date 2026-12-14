+++
title = "Timeouts and Cancellation"
weight = 3
+++

Porch can stop commands before they finish: when a `timeout` expires, when a `fail_fast` parallel batch has a failing child, or when you press Ctrl-C. This page describes how commands are stopped and how the result is reported.

## How a Command Is Stopped

1. Porch sends **SIGTERM** to the command.
2. It waits for the grace period, set with `--kill-grace-period` (default `10s`).
3. If the command is still running, porch sends **SIGKILL**.

On Linux and macOS, each command runs in its own process group, and both signals go to the whole group. Processes the command started, such as `sleep 30 &` in a shell script, are stopped with it, so they can't keep porch waiting.

On Windows there is no SIGTERM, so the command is killed straight away.

### Background Processes

To run a daemon for later steps, use a [`service`](../../commands/service/) command: porch waits until it is ready and stops it when its batch ends.

When a command exits normally, porch leaves running any processes it started in the background. A background process that still writes to the command's output (stdout or stderr) keeps porch waiting for that output, so redirect a daemon's output to a file: `dockerd > dockerd.log 2>&1 &`. If the command's `timeout` expires, or porch is interrupted, while porch is still waiting, porch stops the whole process group. If the output is still open after the grace period, for example because a process left the group by starting its own session, porch stops reading it and keeps the output captured so far.

### Ctrl-C

The first Ctrl-C (SIGINT, SIGTERM or SIGQUIT) is passed to the running commands so they can stop gracefully. No new command starts after it: commands still waiting for a `max_parallel` or `--max-processes` slot, or later in a batch, are cancelled. A second identical signal stops everything at once.

### Standard Input

Because each command has its own process group, a command can't read from the terminal porch was started from. When porch's stdin is a terminal, commands get an empty stdin (`/dev/null`) instead. Piped or redirected stdin is passed through as before.

## Timeouts

Set `timeout` on any command or batch, as a Go duration such as `90s`, `45m` or `1h30m`:

```yaml
- type: "serial"
  name: "Deploy"
  timeout: "20m" # the whole batch
  commands:
    - type: "shell"
      name: "Apply"
      command_line: "terraform apply -auto-approve"
      timeout: "15m" # this command
```

`porch run --command-timeout 30m` sets a default for every command that doesn't set `timeout` itself. The default applies to individual commands, not batches.

When a batch's timeout expires, the commands it is running are stopped, and the commands it hasn't reached yet are recorded as timed out rather than left out of the results.

A command's timeout starts when the command starts. Time spent waiting for a `--max-processes` slot doesn't count towards it, but it does count towards the timeout of any batch the command is in.

## Limiting Concurrency

- `max_parallel` on a `parallel` batch, or on a `foreachdirectory` command in `parallel` mode, limits how many children run at once.
- `porch run --max-processes N` limits how many command processes run at once across the whole run.

`--parallelism` is a different setting. It sets the number of OS threads porch's Go runtime uses (GOMAXPROCS) and doesn't limit commands.

## Result Statuses

| Status    | Tree | TUI | Counts as failure | Exit code |
| --------- | ---- | --- | ----------------- | --------- |
| Timed out | ⏱    | ❌  | Yes               | -1        |
| Cancelled | ⊘    | ⊘   | No                | -1        |

A timed-out command counts as a failure, so `runs_on_condition: "error"` steps after it still run. A cancelled command doesn't count as a failure by itself, because the batch already fails through the child that triggered `fail_fast`.

Commands later in a serial batch that is being stopped don't run, even with `runs_on_condition: "always"`. Put cleanup steps after the batch, at the level above it.

## Command Line Flags

| Flag                  | Default    | Description                                                                |
| --------------------- | ---------- | -------------------------------------------------------------------------- |
| `--command-timeout`   | no timeout | Default timeout for each command that does not set `timeout`             |
| `--kill-grace-period` | `10s`      | Time between SIGTERM and SIGKILL                                           |
| `--fail-fast`         | `false`    | Turn on `fail_fast` for every parallel batch that does not set it itself |
| `--max-processes`     | `0`        | Maximum number of command processes running at once (`0` means no limit) |
