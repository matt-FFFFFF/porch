+++
title = "Output Control"
weight = 3
+++

Porch provides several ways to control the output and logging behavior of your workflows. This includes environment variables for logging, command-line flags for output formatting, and color control.

## Log Levels

Porch uses structured logging with different log levels. Control the log level using the `PORCH_LOG_LEVEL` environment variable.

### Available Log Levels

| Level   | Description                    | When to Use                       |
| ------- | ------------------------------ | --------------------------------- |
| `DEBUG` | Detailed debugging information | Development and troubleshooting   |
| `INFO`  | General informational messages | Normal operation (default)        |
| `WARN`  | Warning messages               | Important but non-critical issues |
| `ERROR` | Error messages                 | Error conditions only             |

### Setting Log Level

```bash
# Set log level via environment variable
export PORCH_LOG_LEVEL=DEBUG
porch run -f workflow.yaml

# Or inline
PORCH_LOG_LEVEL=DEBUG porch run -f workflow.yaml

# Production: Only errors
PORCH_LOG_LEVEL=ERROR porch run -f workflow.yaml
```

### Example Output by Level

**DEBUG level** (most verbose):

```
DEBUG: Starting workflow execution
DEBUG: Creating command: Build Application
DEBUG: command info path=/usr/bin/go cwd=/project args=[build -o app .]
INFO: Running command: Build Application
DEBUG: Command completed with exit code 0
```

**INFO level** (default):

```
INFO: Running command: Build Application
INFO: Command completed successfully
```

**ERROR level** (least verbose):

```
ERROR: Command failed: Build Application
```

## Stdout and Stderr

By default, Porch captures stdout and stderr from all commands. You can control what appears in the results using command-line flags.

### Command-Line Flags

```bash
# Include stdout in results
porch run -f workflow.yaml --output-stdout
porch run -f workflow.yaml --stdout

# Exclude stderr from results
porch run -f workflow.yaml --no-output-stderr
porch run -f workflow.yaml --no-stderr

# Include details for successful commands
porch run -f workflow.yaml --output-success-details
porch run -f workflow.yaml --success

# Combine flags
porch run -f workflow.yaml --stdout --success --no-stderr
```

### Default Behavior

By default:

- **Stdout**: Not included in output (unless `--stdout` is specified)
- **Stderr**: Included for failed commands and commands with skip exit codes
- **Success details**: Not included for successful commands (unless `--success` is specified)

### Example: Showing Stdout

```bash
# Without --stdout
$ porch run -f workflow.yaml
✓ Build Application (1.2s)

# With --stdout
$ porch run -f workflow.yaml --stdout
✓ Build Application (1.2s)
  stdout:
    Building main.go...
    Build completed successfully
```

### Example: Hiding Stderr

```bash
# Default (stderr shown for errors)
$ porch run -f workflow.yaml
✗ Linter (0.5s) - exit code 1
  stderr: main.go:15: unused variable 'x'

# With --no-stderr
$ porch run -f workflow.yaml --no-stderr
✗ Linter (0.5s) - exit code 1
```

### Example: Showing Success Details

```bash
# Default (minimal output for success)
$ porch run -f workflow.yaml
✓ Tests (5.2s)

# With --success
$ porch run -f workflow.yaml --success
✓ Tests (5.2s)
  exit code: 0
  duration: 5.234s
  stderr:
    PASS
    coverage: 85.3% of statements
```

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

porch can replace secret values with `***` before output is stored anywhere: in results, the `--out` file, the TUI, progress events and log files. Command labels and working directories are masked too, wherever they are shown; commands still run in the real directories.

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

## Color Output

Porch automatically detects terminal capabilities and displays colored output when supported.

### Controlling Color

```bash
# Force color output
porch run -f workflow.yaml

# Disable color output
NO_COLOR=1 porch run -f workflow.yaml

# Explicitly enable color (even if not a TTY)
FORCE_COLOR=1 porch run -f workflow.yaml
```

### Color Indicators

Porch uses colors to indicate command status:

- **Green (✓)**: Successful commands
- **Red (✗)**: Failed commands
- **Red (⏱)**: Commands stopped because they exceeded their `timeout`
- **Yellow (⊘)**: Commands cancelled by `fail_fast`
- **Yellow (⚠)**: Commands with warnings or non-zero success codes
- **Gray**: Skipped commands
- **Blue**: Running commands (in TUI)

### Disabling Color for CI/CD

Many CI/CD systems don't support ANSI color codes. Disable color:

```yaml
# GitHub Actions
- name: Run Porch
  run: NO_COLOR=1 porch run -f workflow.yaml

# GitLab CI
script:
  - export NO_COLOR=1
  - porch run -f workflow.yaml
```

## Saving Results

Save workflow results to a file for later review:

```bash
# Save results
porch run -f workflow.yaml --out results

# View saved results
porch show results

# View with all options
porch show results --stdout --success
```

### Results File Format

By default, results are saved in porch's binary ([gob](https://pkg.go.dev/encoding/gob)) format, which `porch show` reads. A file name ending in `.json` saves JSON instead:

```bash
porch run -f workflow.yaml --out results.json

# Convert a saved binary results file to JSON
porch show results --json
```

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
{"event":"started","label":"Build/Unit tests","path":["Build","Unit tests"],"type":"OSCommand","time":"2026-12-13T08:59:44.731367Z"}
{"event":"finished","label":"Build/Unit tests","path":["Build","Unit tests"],"type":"OSCommand","time":"2026-12-13T08:59:44.73787Z","status":"error","exitCode":1,"durationMs":5}
{"event":"skipped","label":"Build/Package","path":["Build","Package"],"type":"OSCommand","time":"2026-12-13T08:59:44.737922Z","status":"skipped","error":"skip execution due to previous error"}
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

With `--tui`, `run_finished` is written when the run ends, not when you close the TUI.

### Output events

Add `--events-output` to also write each command's output while it runs, for example to stream logs from a headless run:

```bash
porch run -f workflow.yaml --events - --events-output
```

```json
{"event":"output","label":"Build/Unit tests","path":["Build","Unit tests"],"nodeId":"0/1","type":"OSCommand","time":"2026-12-13T08:59:44.733102Z","stream":"stdout","data":"ok  \tporch/internal/plan\t0.412s\n"}
```

`data` is the output as the command wrote it, with secrets masked (see [Secret Masking](#secret-masking)) and ANSI colour codes kept. porch writes a chunk when a line ends, so a chunk usually holds one or more whole lines. A line still unfinished after 100 ms, such as a prompt or a progress bar, goes in a chunk of its own, and a long line is split every 16 KiB. Join the `data` of a node's events for one stream to get its output. Every output event of a command comes before its `finished` event. Without `--events-output`, porch writes no output events; the output is still in the results and log files.

## Output Formats

### Tree View (Default)

```
✓ Build and Test Workflow (10.5s)
  ✓ Setup Environment (0.1s)
  ✓ Quality Checks (5.2s)
    ✓ Run Tests (4.8s)
    ✓ Run Linter (2.1s)
  ✓ Build Process (5.2s)
    ✓ Build for Linux (2.1s)
    ✓ Build for macOS (1.8s)
```

### Tree View with Details

You can add additional details to the output using the `--show-details/--details` flag.
Doing this will show information such as exit codes, the cwd, and the command type.

```bash
porch run --details -f workflow.yaml
```

```text
✓ Skip test (type: SerialBatch) (cwd: .)
  ✓ echo pwd (type: OSCommand) (cwd: .)
  ✓ skip test (type: OSCommand) (cwd: .) (exit code: 2)
    ➜ Error: intentionally skip execution
  ~ should not run (type: OSCommand) (cwd: .)
    ➜ Error: intentionally skip execution
```

## Redirecting Command Output

Within commands, use shell redirection to control output:

```yaml
# Send to stderr
- type: "shell"
  name: "Warning"
  command_line: "echo 'Warning message' 1>&2"

# Suppress all output
- type: "shell"
  name: "Silent Command"
  command_line: "command >/dev/null 2>&1"

# Redirect to file
- type: "shell"
  name: "Save Log"
  command_line: "command > output.log 2>&1"

# Conditional output to stderr with skip
- type: "shell"
  name: "Check Condition"
  command_line: |
    if [ -z "$VAR" ]; then
      echo "VAR not set, skipping" 1>&2
      exit 99
    fi
  skip_exit_codes: [99]
```

## Practical Examples

### Verbose Development Mode

```bash
# Maximum verbosity for debugging
PORCH_LOG_LEVEL=DEBUG porch run -f workflow.yaml --stdout --success
```

### Clean CI/CD Output

```bash
# Minimal output for CI/CD
NO_COLOR=1 PORCH_LOG_LEVEL=ERROR porch run -f workflow.yaml --no-stderr --out results
```

### Detailed Results Review

```bash
# Save results with all details
porch run -f workflow.yaml --out results --stdout --success

# Review later with color
porch show results --stdout --success
```

### Production Deployment

```bash
# Only errors, save results for audit
NO_COLOR=1 PORCH_LOG_LEVEL=ERROR porch run -f workflow.yaml --out deploy-results --no-stderr
```

## Best Practices

1. **Use PORCH_LOG_LEVEL=DEBUG for development**: Get detailed information during development
2. **Use PORCH_LOG_LEVEL=ERROR for production**: Reduce noise in production logs
3. **Save results in CI/CD**: Keep audit trail with `--out results`
4. **Disable color in CI/CD**: Use `NO_COLOR=1` to avoid escape sequences
5. **Use --stdout for debugging**: See command output when troubleshooting
6. **Use --success for detailed analysis**: Review timing and exit codes
7. **Redirect important messages to stderr**: Makes them visible in default output

## Environment Variables Summary

| Variable          | Values                           | Default | Purpose                   |
| ----------------- | -------------------------------- | ------- | ------------------------- |
| `PORCH_LOG_LEVEL` | `DEBUG`, `INFO`, `WARN`, `ERROR` | `INFO`  | Control logging verbosity |
| `NO_COLOR`        | `1` or any value                 | Not set | Disable color output      |
| `FORCE_COLOR`     | `1` or any value                 | Not set | Force color output        |

## Command-Line Flags Summary

| Flag                       | Shorthand     | Description                             |
| -------------------------- | ------------- | --------------------------------------- |
| `--output-stdout`          | `--stdout`    | Include stdout in results               |
| `--no-output-stderr`       | `--no-stderr` | Exclude stderr from results             |
| `--output-success-details` | `--success`   | Include details for successful commands |
| `--out <file>`             |               | Save results to file; JSON if the name ends in `.json` |
| `--events <file\|fd\|->`   |               | Write progress events as JSON Lines while the run is in progress; `-` for stdout |
| `--events-output`          |               | With `--events`, also write each command's output as `output` events |
| `--log-dir <dir>`          |               | Write each command's full output to a log file |
| `--log-tail-size <bytes>`  |               | Bytes of each stream kept in results when logging to a file (default 65536) |
| `--mask-env <names>`       |               | Mask the values of these environment variables in all output |

## Related

- [TUI](../tui/) - Interactive terminal user interface
- [Flow Control](../basics/flow-control/) - Understanding skip codes and errors
- [Shell Command](../commands/shell/) - Using redirection in commands
