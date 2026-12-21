+++
title = "Porch Documentation"
description = "A Portable Process Orchestration Framework"
+++

![porch TUI](/porch/images/tui-example.png)

**porch** runs workflows of commands. You describe the commands in YAML or HCL, group them into serial, parallel and dependency-graph batches, and porch runs them, stops them cleanly, and reports what happened. The same workflow runs on a laptop, in a CI pipeline or on a server.

## Features

### Workflows

- **YAML or HCL**: write a workflow as a YAML file, or as `*.porch.hcl` files with variables, locals, functions, `dynamic` blocks and `for_each`. See [HCL Configuration](basics/hcl/).
- **Command types**: `shell`, `pwsh` and `service` commands, grouped by `serial`, `parallel`, `graph` and `foreachdirectory` batches, plus `copycwdtotemp` to run the rest of a batch in a temporary copy of a directory. See [Commands](commands/).
- **Dependencies**: give commands an `id` and list the ones they need in `depends_on`, inside a `graph` command or at the top level of a workflow.
- **Passing data**: commands write outputs, environment variables and `PATH` entries to `PORCH_OUTPUT`, `PORCH_ENV` and `PORCH_PATH`; later commands read them. See [Passing Data Between Commands](basics/data-flow/).
- **Reusable groups**: define `command_groups` once and reference them from batches (YAML).

### Flow control

- **Conditions**: `runs_on_condition` (`success`, `error`, `always`, `exit-codes`) and `if` expressions that read environment variables, outputs, files and the status of the run.
- **Exit codes**: `success_exit_codes`, `skip_exit_codes` to skip the rest of a batch, and exit code 78 to skip only the command itself.
- **Limits**: `timeout` on any command or batch, `fail_fast` and `max_parallel` on `parallel`, `graph` and `foreachdirectory` batches, and `--max-processes` for the whole run.
- **Stopping**: porch stops a command's whole process tree, with SIGTERM and then SIGKILL after a grace period, on a timeout, fail-fast or Ctrl-C. See [Timeouts and Cancellation](advanced/stopping-commands/).
- **Services**: a `service` command starts a background process, waits for its ready check, and stops it when its batch ends.

### Planning

- `porch plan` shows every command porch would run, with its working directory, environment, command line and `if` outcome, without running anything.
- `porch plan --out plan.json` saves the plan; `porch apply plan.json` runs exactly that plan.
- `porch validate` checks a configuration and exits 1 if it is not valid.

See [Plan and Apply](basics/plan-apply/).

### Output and results

- **TUI**: an interactive view of the run, with an output pane, filters, search and a failure-first summary. It is shown when stdout is a terminal and `CI` is not set. See [TUI](tui/).
- **Results tree**: without the TUI, porch prints a tree of the results when the run ends, with statuses, exit codes and output.
- **Log files**: `--log-dir` or a command's `output_file` keeps the full output on disk and a tail in the results.
- **Secret masking**: `--mask-env` or the `mask` list replaces the values of named environment variables with `***` everywhere porch writes output.
- **Machine-readable results**: `--out results.json`, `porch show --json`, and `--events` for JSON Lines progress events while the run is in progress.
- **Tracing**: set `OTEL_EXPORTER_OTLP_ENDPOINT` to send an OpenTelemetry trace with one span per command and batch. See [OpenTelemetry](advanced/opentelemetry/).

See [Output Control](output/).

## Installation

### Release binaries

Download the archive for your platform from the [GitHub releases](https://github.com/matt-FFFFFF/porch/releases) page: `porch_<version>_<os>_<arch>.tar.gz` for Linux and macOS, or `.zip` for Windows, each for amd64 and arm64. Extract it and put `porch` on your `PATH`. `porch_<version>_SHA256SUMS` holds the checksums.

### Go

With Go 1.26 or later:

```bash
go install github.com/matt-FFFFFF/porch/cmd/porch@latest
```

### From source

```bash
git clone https://github.com/matt-FFFFFF/porch.git
cd porch
make build   # writes ./porch
```

### Operating systems

porch runs on Linux, macOS and Windows. On Windows:

- `shell` commands run with `cmd.exe /C`; elsewhere they run with `$SHELL -c`, or `/bin/sh -c` when `SHELL` is not set.
- Passing data through `PORCH_OUTPUT`, `PORCH_ENV` and `PORCH_PATH` is not available.
- `service` commands are not supported.

## Quick start

### YAML

Save this as `workflow.yaml`:

```yaml
name: "Build and test"
commands:
  - type: "shell"
    name: "Version"
    id: "version"
    command_line: echo "version=1.2.3" >> "$PORCH_OUTPUT"

  - type: "parallel"
    name: "Checks"
    commands:
      - type: "shell"
        name: "Test"
        command_line: "go test ./..."
      - type: "shell"
        name: "Vet"
        command_line: "go vet ./..."

  - type: "shell"
    name: "Build"
    env:
      VERSION: "${{ commands.version.outputs.version }}"
    command_line: go build -ldflags "-X main.version=$VERSION" -o app .
```

The top-level commands run one after another. "Test" and "Vet" run at the same time, and "Build" reads the output that "Version" wrote.

```bash
porch validate -f workflow.yaml   # check it
porch plan -f workflow.yaml       # see what would run
porch run -f workflow.yaml        # run it
```

### HCL

Put this in `ci/main.porch.hcl`:

```hcl
variable "packages" {
  type    = list(string)
  default = ["./cmd/...", "./internal/..."]
}

workflow "build" {
  name = "Build and test"

  command {
    type = "parallel"
    name = "Tests"

    dynamic "command" {
      for_each = var.packages
      content {
        type         = "shell"
        name         = "go test ${command.value}"
        command_line = "go test ${command.value}"
      }
    }
  }

  command {
    type         = "shell"
    name         = "Build"
    command_line = "go build ./..."
  }
}
```

```bash
porch run -f ./ci
porch run -f ./ci --var 'packages=["./cmd/..."]'
```

## CLI commands

| Command | What it does |
| ------- | ------------ |
| `porch run -f <config>` | Run a configuration. `-f` takes a YAML file, an HCL directory or `*.porch.hcl` file, or a [go-getter](https://github.com/hashicorp/go-getter) URL, and can be repeated. |
| `porch plan -f <config>` | Show what `porch run` would do. `--out` saves the plan, `--json` prints it as JSON, `--tui` browses it. |
| `porch apply <plan file>` | Run a plan saved by `porch plan --out`. |
| `porch validate -f <config>` | Check a configuration without running anything. |
| `porch show <results file>` | Show results saved by `porch run --out`; `--json` prints them as JSON. |
| `porch config [<type>]` | List the command types, or print an example of one (`--hcl` for HCL, `--md` for Markdown). `porch config schema` prints the JSON schema. |
| `porch hcl console -d <dir>` | Evaluate HCL expressions against a configuration. |

Run `porch <command> --help` for every flag.

## Documentation

- **[Getting Started](basics/)**: concepts, working directories, flow control, passing data, HCL, plan and apply
- **[Commands](commands/)**: each command type and its attributes
- **[Output Control](output/)**: the results tree, log files, masking, saved results, progress events and tracing
- **[TUI](tui/)**: the interactive terminal interface and its keys
- **[Advanced Topics](advanced/)**: timeouts and cancellation, OpenTelemetry tracing, and implementation details

## License

porch is licensed under the MIT License. See [LICENSE](https://github.com/matt-FFFFFF/porch/blob/main/LICENSE).
