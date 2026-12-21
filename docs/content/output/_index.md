+++
title = "Output Control"
weight = 3
+++

This page covers what porch prints, how to save and stream the results of a run, where command output is kept, how secrets are masked, and how to control logging and colour. For the live view of a run, see the [TUI](../tui/). To send a trace of a run to an OpenTelemetry backend, see [OpenTelemetry Tracing](../advanced/opentelemetry/).

## The Results Tree

When a run is over, `porch run` prints a tree of the results: one line per command and batch, with its status, how long it ran and, when it is not 0, its exit code. When porch shows the [TUI](../tui/), the tree is printed after you close it.

```text
✗ Build and Test (1s) (exit code: -1)
  ✓ Setup (3ms)
  ✗ Checks (5ms) (exit code: -1)
    ✓ Unit tests (2ms)
    ✗ Lint (3ms) (exit code: 1)
      ➜ Error Output:
         main.go:15 unused variable

  ~ Package
    ➜ Reason: Command skipped due to previous error
  ✓ Optional step (3ms) (exit code: 99)
    ➜ Error: intentionally skip execution
  ⏱ Integration tests (1s) (exit code: -1)
    ➜ Error: timed out after 1s
```

| Icon | Colour | Status                                                                                   |
| ---- | ------ | ---------------------------------------------------------------------------------------- |
| `✓`  | Green  | Succeeded, or exited with one of its `success_exit_codes` or `skip_exit_codes`           |
| `✗`  | Red    | Failed                                                                                   |
| `⏱`  | Red    | Stopped because it exceeded its `timeout` (see [Timeouts and Cancellation](../advanced/stopping-commands/)) |
| `⊘`  | Yellow | Stopped, or not started, because porch cancelled it, for example with `fail_fast`        |
| `~`  | Yellow | Skipped; `➜ Reason` says why                                                             |

A batch fails when any command in it fails, and its exit code is then `-1`. porch exits with code 1 when the run failed.

### What the tree shows

By default the tree shows, for each command that failed or exited with a code other than 0, what it wrote to stderr (`➜ Error Output`), and, when its output went to a [log file](#log-files), the path of that file. These flags change that:

| Flag                       | Alias         | Effect                                                                  |
| -------------------------- | ------------- | ----------------------------------------------------------------------- |
| `--output-stdout`          | `--stdout`    | Also show stdout (`➜ Output`)                                         |
| `--no-output-stderr`       | `--no-stderr` | Don't show stderr                                                       |
| `--output-success-details` | `--success`   | Show the output of successful commands too                              |
| `--show-details`           | `--details`   | Add each node's type and working directory to its line (not taken by `porch show`) |

```bash
porch run -f workflow.yaml --stdout --success --details
```

```text
✓ Build and Test (1s) (type: SerialBatch) (cwd: .)
  ✓ Setup (4ms) (type: OSCommand) (cwd: .)
    ➜ Output:
       setting up

```

A `copycwdtotemp` command also shows `(newCwd: …)`, the directory the commands after it run in.

With `--events -` the tree is not printed, because stdout carries the events (see [Progress Events](#progress-events)).

## Saving Results

Save the results of a run with `--out`, and show them later with `porch show`:

```bash
porch run -f workflow.yaml --out results
porch show results
porch show results --stdout --success
```

`porch show` takes `--stdout`, `--no-stderr` and `--success`, as `porch run` does, and `--json`.

By default, `--out` writes porch's binary ([gob](https://pkg.go.dev/encoding/gob)) format, which `porch show` reads. A file name ending in `.json` gets JSON instead. `porch show --json` prints a binary results file as JSON:

```bash
porch run -f workflow.yaml --out results.json
porch show results --json > results.json
```

### JSON results

The JSON holds the overall status and the result tree:

```json
{
  "status": "error",
  "results": [
    {
      "label": "Build",
      "path": ["Build"],
      "type": "SerialBatch",
      "status": "error",
      "exitCode": -1,
      "error": "result has children with errors",
      "startedAt": "2026-12-13T08:59:44.72417Z",
      "finishedAt": "2026-12-13T08:59:44.737961Z",
      "durationMs": 13,
      "cwd": ".",
      "children": [
        {
          "label": "Unit tests",
          "path": ["Build", "Unit tests"],
          "type": "OSCommand",
          "status": "error",
          "exitCode": 1,
          "startedAt": "2026-12-13T08:59:44.726008Z",
          "finishedAt": "2026-12-13T08:59:44.731297Z",
          "durationMs": 5,
          "cwd": ".",
          "stderr": "FAIL\n",
          "logFile": "logs/Build/Unit_tests.log"
        }
      ]
    }
  ]
}
```

- `status` is one of `success`, `warning`, `error`, `timed-out`, `cancelled`, `skipped` or `unknown`.
- `stdout` and `stderr` hold what the result keeps of each stream (see [Truncation](#truncation)). `truncated` is `true` when part of the output was removed.
- `startedAt`, `finishedAt` (UTC) and `durationMs` are missing or zero for commands that never started, for example skipped ones. A command's time starts when its process starts, so time spent waiting for a `--max-processes` slot is not counted.

## Progress Events

To follow a run from another process, for example a headless run in a VM, use `--events` to write progress events as [JSON Lines](https://jsonlines.org/) while the run is in progress. Give it a file path, `-` for stdout, or the number of a file descriptor that porch inherits:

```bash
porch run -f workflow.yaml --events events.jsonl   # results tree on stdout as usual
porch run -f workflow.yaml --events - | my-follower  # events on stdout
porch run -f workflow.yaml --events 3 3>events.jsonl
```

With `--events -` (or `--events 1`), stdout carries only the events: the results tree is not shown, and log messages go to stderr. It can't be combined with `--tui`, and without `--tui` porch does not show the TUI. The exit code still reports whether the run failed.

Each line is one JSON object. The field names and status values are the same as in the JSON results:

```json
{"event":"started","label":"Build","path":["Build"],"nodeId":".","type":"SerialBatch","time":"2026-12-13T08:59:44.72417Z"}
{"event":"started","label":"Build/Unit tests","path":["Build","Unit tests"],"nodeId":"0","type":"OSCommand","time":"2026-12-13T08:59:44.726008Z"}
{"event":"finished","label":"Build/Unit tests","path":["Build","Unit tests"],"nodeId":"0","type":"OSCommand","time":"2026-12-13T08:59:44.731297Z","status":"error","exitCode":1,"durationMs":5}
{"event":"skipped","label":"Build/Package","path":["Build","Package"],"nodeId":"1","type":"OSCommand","time":"2026-12-13T08:59:44.731341Z","status":"skipped","error":"Command skipped due to previous error"}
{"event":"finished","label":"Build","path":["Build"],"nodeId":".","type":"SerialBatch","time":"2026-12-13T08:59:44.737961Z","status":"error","exitCode":-1,"durationMs":13,"error":"result has children with errors"}
{"event":"run_finished","time":"2026-12-13T08:59:44.737972Z","status":"error","durationMs":13}
```

| `event`        | Meaning                                                    | Extra fields                                    |
| -------------- | ---------------------------------------------------------- | ----------------------------------------------- |
| `started`      | A command or batch started                                 |                                                 |
| `ready`        | A `service` is ready; it finishes later, when it stops     |                                                 |
| `finished`     | It finished, failed, timed out or was cancelled            | `status`, `exitCode`, `durationMs`, `error`     |
| `skipped`      | It was skipped and did not run                             | `status`, `error`                               |
| `output`       | A chunk of a command's output; only with `--events-output` | `stream` (`stdout` or `stderr`), `data`         |
| `run_finished` | The run is over; always the last line                      | `status` (overall), `durationMs`                |

`label` is the label path joined with `/`, and `path` the same path as an array, in case a label contains `/`. `nodeId` is the command's ID in the plan, as `porch plan` shows it; every event has one, and it tells apart commands with the same label path. A command that runs once per `foreachdirectory` item has the ID `<foreach ID>/<item index>/<its ID under the foreach>`. A command cancelled before it started has a `finished` event but no `started` event, and `durationMs` 0. porch writes each line with a single write, so a follower never sees a partial line. Events are written on their own goroutine, so a reader that doesn't keep up with a pipe doesn't slow the run down: porch keeps the events in memory until they are written, and no event is lost. `run_finished` is written after every other event. If an event can't be written, porch exits with a nonzero code even when every command succeeded.

With the [TUI](../tui/), `run_finished` is written when the run ends, not when you close the TUI.

### Output events

Add `--events-output` to also write each command's output while it runs, for example to stream logs from a headless run:

```bash
porch run -f workflow.yaml --events - --events-output
```

```json
{"event":"output","label":"Build/Unit tests","path":["Build","Unit tests"],"nodeId":"0","type":"OSCommand","time":"2026-12-13T08:59:44.733102Z","stream":"stdout","data":"ok  \tporch/internal/plan\t0.412s\n"}
```

`data` is the output as the command wrote it, with secrets masked (see [Secret Masking](#secret-masking)) and ANSI colour codes kept. porch writes a chunk when a line ends, so a chunk usually holds one or more whole lines. A line still unfinished after 100 ms, such as a prompt or a progress bar, goes in a chunk of its own, and a long line is split every 16 KiB. Join the `data` of a node's events for one stream to get its output. Every output event of a command comes before its `finished` event. Without `--events-output`, porch writes no output events; the output is still in the results and log files.

## Log Files

By default, porch keeps each command's stdout and stderr in memory, up to 8 MB per stream. To keep the full output, write it to log files:

```bash
porch run -f workflow.yaml --log-dir ./logs
```

Each command's stdout and stderr are written, in the order they arrive, to `<log-dir>/<label path>.log`. The label path has one directory for each parent batch, for example `logs/Build_and_Test/Checks/Unit_tests.log`. Characters other than letters, digits, `.`, `-` and `_` become `_`. If two commands have the same label path, as parallel siblings with the same name or `foreachdirectory` iterations can, the later one gets `-2`, `-3` and so on before `.log`.

To choose the file for one command, set `output_file` on a `shell` or `pwsh` command. It applies with or without `--log-dir`:

```yaml
- type: "shell"
  name: "Terraform plan"
  command_line: "terraform plan -no-color"
  output_file: "plan.log" # <log-dir>/plan.log, or ./plan.log without --log-dir
```

A relative `output_file` is resolved against `--log-dir` when it is set, and otherwise against the directory porch runs in, not the command's working directory. An absolute path is used as it is.

When a command's output goes to a log file, its result keeps only the last `--log-tail-size` bytes of each stream (64 KiB by default). The results show the log file's path for each command whose details are shown (failed commands, or all commands with `--success`). porch creates the log file before it starts the command. If the file can't be created, the command fails and doesn't run. If writing to it fails, a command that otherwise succeeded fails too, because its output has been lost.

## Truncation

A command never fails because of how much output it writes. Output beyond what is kept in the result is cut out of the middle:

- **Without a log file**: the first 4 MB and the last 4 MB of each stream are kept.
- **With a log file**: the last `--log-tail-size` bytes are kept, and the full output is in the file.

A marker such as `... [1048576 bytes truncated] ...` shows where output was removed, and the result says that it was truncated.

## Secret Masking

porch can replace secret values with `***` before output is stored anywhere: in results, the `--out` file, the TUI, progress events, log files and trace spans. Command labels and working directories are masked too, wherever they are shown; commands still run in the real directories.

Name the environment variables whose values to mask on the command line, in the configuration, or both:

```bash
porch run -f workflow.yaml --mask-env GITHUB_TOKEN,ARM_CLIENT_SECRET
```

```yaml
name: "Deploy"
mask: [GITHUB_TOKEN, ARM_CLIENT_SECRET]
commands:
  - type: "shell"
    name: "Deploy"
    command_line: "./deploy.sh"
```

In HCL, set `mask = ["GITHUB_TOKEN"]` in a `workflow` block. porch masks the value each variable has in its own environment and, when a command sets the variable in its `env`, that value too.

A command can register a value it creates, as with the GitHub Actions `add-mask` command, by printing a line that starts with `::add-mask::`:

```bash
TOKEN=$(./get-token.sh)
echo "::add-mask::$TOKEN"
```

porch removes the `::add-mask::` line from the output and masks the value in the output of every command from then on. It doesn't mask output printed before that.

stdout and stderr reach porch through separate pipes, so their relative order is lost. Print `::add-mask::` on the same stream that later prints the value, or register the value in an earlier command. If a command prints `::add-mask::` on stdout and the value on stderr straight afterwards, the stderr output can be processed first and the value is not masked.

Notes:

- Masking works on the output stream, so a value split across several writes is still masked. For this, porch briefly holds back output that ends with the start of a secret.
- A value that spans several lines is masked as a whole and line by line.
- An `::add-mask::` line longer than 64 KiB is removed but can't be registered, and the command fails, because the value may appear later in its output unmasked.
- Empty values are ignored. A very short value, such as a single character, is masked wherever it appears, which can make output hard to read.
- A command can still print a secret in a changed form, for example base64-encoded. Masking only matches the exact value.

## Logging

porch writes log messages, such as when each command starts and finishes, to stdout:

```text
[13:06:30.633] INFO: Starting Build and Test > Setup
[13:06:30.636] INFO: Finished Build and Test > Setup in 0s
```

Set the level with the `PORCH_LOG_LEVEL` environment variable:

| Value   | Shows                                                                     |
| ------- | ------------------------------------------------------------------------- |
| `DEBUG` | Everything, with the source file and line of each message                 |
| `INFO`  | Progress messages, warnings and errors (the default)                      |
| `WARN`  | Warnings and errors                                                       |
| `ERROR` | Errors only                                                               |

The value is case-sensitive; any other value means `INFO`.

```bash
PORCH_LOG_LEVEL=WARN porch run -f workflow.yaml
```

With `--events -`, log messages go to stderr. While the TUI is shown, porch holds log messages back and prints them when you close it.

## Colour

porch colours the results tree and its log messages when stdout is a terminal. Two environment variables override that:

- `NO_COLOR` set to any value turns colour off.
- `FORCE_COLOR` set to any value turns colour on, even when stdout is not a terminal. `NO_COLOR` wins when both are set.

## Environment Variables

| Variable              | Effect                                                                 |
| --------------------- | ---------------------------------------------------------------------- |
| `PORCH_LOG_LEVEL`     | `DEBUG`, `INFO` (default), `WARN` or `ERROR`                           |
| `NO_COLOR`            | Turn colour off                                                        |
| `FORCE_COLOR`         | Turn colour on when stdout is not a terminal                           |
| `CI`                  | When set (and not `0` or `false`), porch does not show the TUI unless you pass `--tui` |
| `OTEL_*`              | Send a trace of the run, see [OpenTelemetry Tracing](../advanced/opentelemetry/) |

## Command-Line Flags

These flags are taken by `porch run` and `porch apply`:

| Flag                                  | Description                                                              |
| ------------------------------------- | ------------------------------------------------------------------------ |
| `--stdout`, `--no-stderr`, `--success`, `--details` | Choose what the results tree shows, see [What the tree shows](#what-the-tree-shows) |
| `--out <file>`                        | Save the results; JSON if the name ends in `.json`                       |
| `--events <file\|fd\|->`              | Write progress events as JSON Lines while the run is in progress; `-` for stdout |
| `--events-output`                     | With `--events`, also write each command's output as `output` events     |
| `--log-dir <dir>`                     | Write each command's full output to a log file                           |
| `--log-tail-size <bytes>`             | Bytes of each stream kept in the results when the output goes to a log file (default 65536) |
| `--mask-env <names>`                  | Mask the values of these environment variables in all output             |
| `--tui`, `--no-tui`                   | Show the TUI, or never show it (default: when stdout is a terminal and `CI` is not set) |

## Related

- [TUI](../tui/) - The live view of a run
- [OpenTelemetry Tracing](../advanced/opentelemetry/) - Send a trace of a run
- [Timeouts and Cancellation](../advanced/stopping-commands/) - Timed-out and cancelled commands
- [Flow Control](../basics/flow-control/) - Skip codes and run conditions
