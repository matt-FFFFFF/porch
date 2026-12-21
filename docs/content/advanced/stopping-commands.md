+++
title = "Timeouts and Cancellation"
weight = 3
+++

Porch can stop commands before they finish: when a `timeout` expires, when a command fails in a batch with `fail_fast` on, or when you press Ctrl-C. This page describes how commands are stopped and how the result is reported.

## How a Command Is Stopped

On Linux and macOS:

1. Porch sends **SIGTERM** to the command.
2. It waits for the grace period, set with `--kill-grace-period` (default `10s`).
3. If the command is still running, porch sends **SIGKILL**.

Both signals go to every process the command started, such as `sleep 30 &` in a shell script, so they are stopped with it and can't keep porch waiting. How porch keeps track of those processes depends on the platform:

| Platform | Processes tracked by | A process that starts its own session (`setsid`) or process group | How a command is stopped |
| --- | --- | --- | --- |
| Linux, with a writable cgroup v2 | A cgroup per command | Stopped with the command | SIGTERM to every process, then SIGKILL to the whole cgroup (`cgroup.kill`) |
| Linux, without one | The command's process group | Not stopped | SIGTERM, then SIGKILL, to the group |
| macOS | The command's process group | Not stopped | SIGTERM, then SIGKILL, to the group |
| Windows | A Job Object per command | Stopped with the command | Ctrl-Break, then every process in the job is terminated |

When porch waits for a command's processes to exit, it doesn't count zombies (processes that have exited but not been reaped).

### Linux cgroups

Porch creates a cgroup for each command under its own cgroup, which needs write access to that cgroup. A process can't leave its cgroup without privileges, so nothing a command starts can escape. Porch has write access when:

- it runs as root, or
- it runs in a delegated cgroup, for example `systemd-run --user --scope -p Delegate=yes porch run`, or as a systemd service with `Delegate=yes`.

Otherwise, which is common in containers and CI, porch falls back to process groups without any change in behaviour. Run porch with `PORCH_LOG_LEVEL=DEBUG` to see which one it uses.

### Windows

Each command starts in a new console process group and in a Job Object, so every process it starts is in the job too. A stop sends Ctrl-Break to the command's process group, waits for the grace period, then terminates every process in the job. If porch has no console, the job is terminated straight away.

### Background Processes

To run a daemon for later steps, use a [`service`](../../commands/service/) command: porch waits until it is ready and stops it when its batch ends.

When a command exits normally, porch leaves running any processes it started in the background. On Windows they keep running until porch exits, when porch closes the command's job and the processes in it are stopped. On Linux and macOS they can outlive porch.

A background process that still writes to the command's output (stdout or stderr) keeps porch waiting for that output, so redirect a daemon's output to a file: `dockerd > dockerd.log 2>&1 &`. If the command's `timeout` expires, or porch is interrupted, while porch is still waiting, porch stops every process the command started. If the output is still open after the grace period, for example because a process left the process group by starting its own session where porch tracks commands by process group, porch stops reading it and keeps the output captured so far.

### Ctrl-C

The first Ctrl-C (SIGINT, SIGTERM or SIGQUIT) is passed to the running commands so they can stop gracefully. No new command starts after it: commands still waiting for a `max_parallel` or `--max-processes` slot, or later in a batch, are cancelled. A second identical signal stops everything at once.

### Standard Input

On Linux and macOS, each command has its own process group, so it can't read from the terminal porch was started from. When porch's stdin is a terminal, commands get an empty stdin (`/dev/null`) instead. When porch's stdin is piped or redirected, commands read from it. On Windows, commands get porch's stdin.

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

## Fail Fast

Set `fail_fast: true` on a `parallel` or `graph` batch, or on a `foreachdirectory` command in `parallel` mode, to stop the rest of it as soon as one of its commands fails: the commands still running are stopped, and those still waiting don't start. They are recorded as cancelled. `porch run --fail-fast` turns it on for every such batch that doesn't set `fail_fast` itself; `fail_fast: false` keeps a batch running to the end either way.

```yaml
- type: "parallel"
  name: "Checks"
  fail_fast: true
  commands:
    - type: "shell"
      name: "Lint"
      command_line: "make lint"
    - type: "shell"
      name: "Unit tests"
      command_line: "make test"
```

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

The icons are those of the [results tree](../../output/#the-results-tree) and the [TUI](../../tui/). In the JSON results and the progress events the statuses are `timed-out` and `cancelled`.

Commands later in a serial batch that is being stopped don't run, even with `runs_on_condition: "always"`. Put cleanup steps after the batch, at the level above it.

## Command Line Flags

| Flag                  | Default    | Description                                                                |
| --------------------- | ---------- | -------------------------------------------------------------------------- |
| `--command-timeout`   | no timeout | Default timeout for each command that does not set `timeout`             |
| `--kill-grace-period` | `10s`      | Time between SIGTERM and SIGKILL                                           |
| `--fail-fast`         | `false`    | Turn on `fail_fast` for every `parallel` and `graph` batch, and every `foreachdirectory` in `parallel` mode, that does not set it itself |
| `--max-processes`     | `0`        | Maximum number of command processes running at once (`0` means no limit) |
