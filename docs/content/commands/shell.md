+++
title = "Shell Command"
weight = 1
+++

The `shell` command runs a command line through the shell and records its exit code, stdout and stderr.

On macOS and Linux porch runs `$SHELL -c '<command_line>'`, or `/bin/sh -c` when `SHELL` is not set. On Windows it runs `cmd.exe /C <command_line>`. Use syntax that the shell on the machine running porch understands.

## Attributes

### Required

- **`type: "shell"`**
- **`name`**: Name of the command
- **`command_line`**: The command line to run

### Optional

- **`success_exit_codes`**: Exit codes that mean success. Defaults to `[0]`. Setting it replaces the default, so include `0` if it should still count as success.
- **`skip_exit_codes`**: Exit codes that mean "skip the rest of this batch", see [Exit Codes](#exit-codes).
- **`output_file`**: File to write the command's full stdout and stderr to. A relative path is resolved against `--log-dir` if it is set, otherwise against the directory porch runs in. See [Log Files](../../output/#log-files).
- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout`, `id` and `depends_on`.

## Example

```yaml
name: "Build"
commands:
  - type: "shell"
    name: "Build Go Application"
    command_line: "go build -ldflags='-s -w' -o dist/app ."
    working_directory: "./src"
    timeout: "10m"
    env:
      CGO_ENABLED: "0"
      GOOS: "linux"
      GOARCH: "amd64"
```

Use a YAML block scalar for a multi-line script:

```yaml
- type: "shell"
  name: "Build and Test"
  command_line: |
    set -e
    npm ci
    npm run build
    npm test
```

## Environment

A command gets porch's own environment, then the variables that earlier commands exported through `PORCH_ENV`, then the `env` of the batches it is in, then its own `env`. Later entries win.

```yaml
name: "Release"
commands:
  - type: "serial"
    name: "Build Process"
    env:
      BUILD_TYPE: "release"
    commands:
      - type: "shell"
        name: "Compile"
        command_line: "make build"
        env:
          OPTIMIZATION: "O3"
        # Sees BUILD_TYPE and OPTIMIZATION, and porch's own environment
```

A shell command can pass outputs, environment variables and `PATH` entries to later commands by writing to `$PORCH_OUTPUT`, `$PORCH_ENV` and `$PORCH_PATH` (macOS and Linux). See [Passing Data Between Commands](../../basics/data-flow/).

## Exit Codes

- An exit code in `success_exit_codes` is a success.
- An exit code in `skip_exit_codes` is a success that skips the rest of the batch: in a serial batch, the commands after it are skipped unless their `runs_on_condition` is `always` (or `exit-codes` with that code). The batch itself succeeds, and the commands after the batch run as usual. In a parallel batch the other commands are not affected.
- Exit code `78` skips only this command: it is recorded as skipped and the rest of the batch runs as if it had not run. `success_exit_codes` and `skip_exit_codes` take precedence if they list `78`.
- Any other exit code is a failure.

```yaml
- type: "shell"
  name: "Tolerant Lint"
  command_line: "golangci-lint run"
  success_exit_codes: [0, 1]

- type: "shell"
  name: "Check Deploy Key"
  command_line: |
    if [ -z "$DEPLOY_KEY" ]; then
      echo "DEPLOY_KEY not set, skipping deployment" >&2
      exit 99
    fi
  skip_exit_codes: [99]

- type: "shell"
  name: "Deploy"
  command_line: "./deploy.sh" # skipped if the check exits with 99
```

Write the reason for a skip to stderr, so it appears in the results. See [Flow Control](../../basics/flow-control/) for run conditions, `if` expressions and skip codes, and [Output Control](../../output/) for which output porch shows.

## HCL

In an HCL configuration, a shell command is a `command` block inside a `workflow` block. See [HCL Configuration](../../basics/hcl/).

```hcl
command {
  type               = "shell"
  name               = "Build"
  command_line       = "go build -o dist/app ."
  working_directory  = "./src"
  timeout            = "10m"
  success_exit_codes = [0]
  skip_exit_codes    = [99]
  env = {
    CGO_ENABLED = "0"
  }
}
```

## Related

- [Flow Control](../../basics/flow-control/): run conditions, `if` expressions and skip codes
- [Passing Data Between Commands](../../basics/data-flow/): `PORCH_OUTPUT`, `PORCH_ENV` and `PORCH_PATH`
- [Path Inheritance](../../basics/path-inheritance/): how working directories are resolved
- [PowerShell Command](../pwsh/): run PowerShell scripts
