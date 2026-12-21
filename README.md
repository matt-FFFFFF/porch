# porch

![porch TUI](./images/tui-example.png)

**porch** is a portable process orchestrator. You describe a workflow of commands in YAML or HCL, and porch runs it the same way on a laptop, in CI or on a server: in order, in parallel or as a dependency graph, with timeouts, conditions, data passed between commands, and a live terminal UI.

## Features

- **Serial, parallel and graph batches.** Nest `serial` and `parallel` batches, or use `graph` with `id` and `depends_on` so each command starts as soon as its dependencies finish.
- **Command types.** `shell`, `pwsh` (PowerShell), `service` (a background process with a readiness check), `foreachdirectory` (run commands in each matching directory) and `copycwdtotemp` (work on a temporary copy of the directory).
- **YAML or HCL.** HCL configurations (`*.porch.hcl`) add variables, locals, functions and `dynamic` blocks, with `--var` and `--var-file` on the command line.
- **Flow control.** `runs_on_condition`, success and skip exit codes, and `if` expressions that read environment variables, outputs of earlier commands, files and the run status.
- **Data between commands.** Commands append to `$PORCH_OUTPUT`, `$PORCH_ENV` and `$PORCH_PATH`; later commands read the values.
- **Plan, apply and validate.** `porch plan` shows what a run would do, saves it to a file that `porch apply` runs unchanged, and `porch validate` checks a configuration without running it.
- **Limits and stopping.** Per-command and default timeouts, fail-fast, `max_parallel` and `--max-processes`. porch stops whole process trees, with SIGTERM and then SIGKILL after a grace period.
- **Output.** A results tree, per-command log files with a tail kept in the results, secret masking, results saved as JSON or binary, JSON Lines progress events and OpenTelemetry traces.
- **TUI.** A live tree of the run with an output pane, navigation, filters, search and a summary of the first failure. It starts by itself when stdout is a terminal and `CI` is not set.

## Installation

Download a binary for Linux, macOS or Windows (amd64 or arm64) from the [releases page](https://github.com/matt-FFFFFF/porch/releases), or install with Go:

```bash
go install github.com/matt-FFFFFF/porch/cmd/porch@latest
```

porch runs on Linux, macOS and Windows. `service` commands, and passing data through `PORCH_OUTPUT`, `PORCH_ENV` and `PORCH_PATH`, need Linux or macOS.

## Quick start

Save this as `workflow.yaml`:

```yaml
name: "Build and test"
commands:
  - type: "shell"
    name: "Download modules"
    command_line: "go mod download"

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
    command_line: "go build -o dist/app ./cmd/app"
    timeout: "5m"
```

Then run it:

```bash
porch run -f workflow.yaml
```

The same workflow in HCL, in a directory such as `ci/` (porch loads every `*.porch.hcl` file in it):

```hcl
variable "packages" {
  type    = list(string)
  default = ["./cmd/...", "./internal/..."]
}

workflow "build" {
  name = "Build and test"

  command {
    type         = "shell"
    name         = "Download modules"
    command_line = "go mod download"
  }

  command {
    type = "parallel"
    name = "Checks"

    dynamic "command" {
      for_each = var.packages
      content {
        type         = "shell"
        name         = "Test ${command.value}"
        command_line = "go test ${command.value}"
      }
    }
  }
}
```

```bash
porch run -f ./ci --var 'packages=["./..."]'
```

More examples are in [`examples/`](examples), and `porch config <type>` prints an example of each command type (add `--hcl` for HCL).

## Commands

| Command | What it does |
| --- | --- |
| `porch run -f <file\|dir>` | Run a workflow. `-f` takes a YAML file, an HCL directory or `*.porch.hcl` file, or a [go-getter](https://github.com/hashicorp/go-getter) URL, and can be repeated. |
| `porch plan -f <file\|dir>` | Show every command that would run, without running anything. `--out plan.json` saves the plan, `--json` prints it, `--tui` browses it. |
| `porch apply <plan.json>` | Run a saved plan. It refuses a plan that was changed after it was written. |
| `porch validate -f <file\|dir>` | Check a configuration (unknown fields, types and groups, dependency cycles, unknown or duplicate ids). Exits 1 when it is not valid. |
| `porch show <results>` | Print results saved with `porch run --out`. `--json` prints JSON. |
| `porch config [type]` | List the command types, or print an example of one. `porch config schema` prints the JSON schema. |
| `porch hcl console -d <dir>` | Evaluate HCL expressions against a configuration. |

Run `porch <command> --help` for every flag.

## In CI

The TUI stays off when `CI` is set or stdout is not a terminal; porch then prints the results tree when the run ends. Useful flags for pipelines:

```bash
porch run -f workflow.yaml \
  --out results.json \
  --events events.jsonl \
  --log-dir logs \
  --mask-env API_TOKEN \
  --command-timeout 30m \
  --fail-fast
```

- `--out results.json` saves the results as JSON; any other file name saves the binary format that `porch show` reads.
- `--events events.jsonl` writes JSON Lines progress events while the run is in progress (`--events -` writes them to stdout).
- `--log-dir logs` writes each command's full output to `logs/<label path>.log` and keeps the last 64 KiB in the results.
- `--mask-env API_TOKEN` replaces the variable's value with `***` in the results, the TUI and the log files.
- `--command-timeout 30m` sets a timeout for each command that has none of its own; `--fail-fast` cancels the rest of a parallel or graph batch when one command fails.

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to send an OpenTelemetry trace of the run, with one span per command and batch.

## Documentation

The full documentation is at **[matt-FFFFFF.github.io/porch](https://matt-FFFFFF.github.io/porch/)**: configuration basics, every command type, flow control, data flow, plan and apply, output and the TUI.

To work on porch itself, see [DEVELOPER.md](DEVELOPER.md).

## License

MIT. See [LICENSE](LICENSE).
