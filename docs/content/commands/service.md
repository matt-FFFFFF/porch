+++
title = "Service Command"
weight = 3
+++

The `service` command starts a long-running process, such as `dockerd` or a local mock server, that later steps need. Porch waits until the service is ready, keeps it running while the rest of its batch runs, then stops it. Use it instead of starting a daemon with `&` and polling until it is ready.

## Attributes

### Required

- **`type: "service"`**: Identifies this as a service
- **`name`**: Descriptive name for the service
- **`command_line`**: The command that starts the service, run through the shell like a [`shell`](shell/) command. It must keep running in the foreground. Don't add `&` and don't make the service daemonize itself; porch counts a service whose process exits as stopped.

### Optional

- **`ready`**: The readiness check, see below. Without it, the service is ready as soon as its process has started.
- **`working_directory`**, **`env`**, **`runs_on_condition`**, **`runs_on_exit_codes`**, **`if`**, **`id`**, **`depends_on`**: Work as they do for other commands.
- **`output_file`**: File to write the service's full stdout and stderr to, for its whole life. A relative path is resolved against `--log-dir` if set, otherwise against the directory porch runs in.

A service can't set `timeout`, because it runs until its batch ends. Use `ready.timeout` to limit how long it has to start.

### `ready`

- **`command_line`** (required): The check, run through the shell with the service's environment and working directory.
- **`interval`**: Time between checks, as a Go duration. Defaults to `1s`.
- **`timeout`**: How long the service has to become ready, as a Go duration. Defaults to `60s`.
- **`success_exit_codes`**: Exit codes of the check that mean the service is ready. Defaults to `[0]`.

Porch runs the check, and if it exits with one of `success_exit_codes`, the service is ready and the next command starts. Any other exit code means "not ready yet": porch waits `interval` and runs the check again. Only the exit code counts, not the output.

## Example

```yaml
name: "Integration tests"
commands:
  - type: "serial"
    name: "Tests"
    commands:
      - type: "service"
        name: "Docker daemon"
        command_line: "dockerd"
        output_file: "dockerd.log"
        ready:
          command_line: "docker info"
          interval: "250ms"
          timeout: "60s"

      - type: "shell"
        name: "Run tests"
        command_line: "make integration-test"
```

## Lifetime

A service runs until the batch it is in (`serial`, `parallel`, `graph`, or one item of a `foreachdirectory`) ends. At the top level, it runs until the run ends. Porch then stops it the same way it stops any command: **SIGTERM** to every process the service started, then **SIGKILL** after `--kill-grace-period` (default `10s`). See [Timeouts and Cancellation]({{% relref "advanced/stopping-commands" %}}).

To stop a service before later steps run, put it in a `serial` batch with the steps that need it:

```yaml
commands:
  - type: "serial"
    name: "With mock server"
    commands:
      - type: "service"
        name: "Mock API"
        command_line: "./mock-server --port 8080"
        ready:
          command_line: "curl -fsS http://localhost:8080/health"
      - type: "shell"
        name: "Contract tests"
        command_line: "make contract-test"
  # The mock server has been stopped by now.
  - type: "shell"
    name: "Report"
    command_line: "make report"
```

In a `parallel` batch, siblings start straight away and don't wait for the service to be ready. In a `graph`, a command that names the service in `depends_on` starts once the service is ready.

## Failures

- **The service exits before it is ready**: the service fails at once and the check stops.
- **The check doesn't pass within `ready.timeout`**: porch stops the service and the service times out. The error shows the last check's exit code and output.
- **The service exits on its own after it became ready**: the rest of the batch keeps running. When the batch ends, the service is reported as failed with its exit code and output, and the batch fails.

With `--events`, a service has a `ready` event when it becomes ready, and a `finished` event when it stops at the end of its batch: `success` when porch stopped it, or a failure when it exited on its own first.

A service that porch stops when its batch ends has succeeded, whatever its exit code.

## Stopping and Ctrl-C

- If the batch times out, a `fail_fast` sibling fails, or porch is interrupted (first Ctrl-C), the batch ends and porch stops its services gracefully.
- A second Ctrl-C kills them straight away.
- If porch is interrupted while it waits for a service to be ready, it stops the service.

Porch can't clean up if it is killed itself with SIGKILL.

## Notes

- Services and their checks don't take a `--max-processes` slot, so a long-running service can't hold up the rest of the run.
- A service can't pass data to later commands through `$PORCH_OUTPUT`, `$PORCH_ENV` or `$PORCH_PATH`.
- Services aren't supported on Windows yet, because porch can't stop the processes a service starts there. A service run on Windows fails.

## HCL

In HCL, `ready` is a nested block:

```hcl
command {
  type         = "service"
  name         = "Docker daemon"
  command_line = "dockerd"

  ready {
    command_line = "docker info"
    interval     = "250ms"
    timeout      = "60s"
  }
}
```
