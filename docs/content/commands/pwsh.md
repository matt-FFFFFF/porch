+++
title = "PowerShell Command"
weight = 2
+++

The `pwsh` command runs a PowerShell script with PowerShell 7 (`pwsh`) on Windows, Linux or macOS. `pwsh` must be on the `PATH` of the machine that runs the commands; porch looks it up when the run starts, so `porch plan` and `porch validate` work without it.

Porch runs `pwsh -NonInteractive -NoProfile -ExecutionPolicy Bypass -File <script>`.

## Attributes

### Required

- **`type: "pwsh"`**
- **`name`**: Name of the command
- One of:
  - **`script`**: The script, inline. Porch writes it to a temporary `.ps1` file each time the command runs and removes the file when the command ends.
  - **`script_file`**: Path to a `.ps1` file. A relative path is resolved against the command's working directory.

Setting both `script` and `script_file` is an error.

### Optional

- **`success_exit_codes`**: Exit codes that mean success. Defaults to `[0]`. Setting it replaces the default.
- **`skip_exit_codes`**: Exit codes that skip the rest of the batch.
- **`output_file`**: File to write the script's full stdout and stderr to. A relative path is resolved against `--log-dir` if it is set, otherwise against the directory porch runs in. See [Log Files](../../output/#log-files).
- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout`, `id` and `depends_on`.

Exit codes work as they do for a [shell command](../shell/#exit-codes), including exit code `78` to skip only this command.

## Inline Script

```yaml
name: "PowerShell Inline"
commands:
  - type: "pwsh"
    name: "Build and Test"
    working_directory: "./src"
    env:
      CONFIGURATION: "Release"
    script: |
      dotnet build -c $env:CONFIGURATION
      if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

      dotnet test
      exit $LASTEXITCODE
```

## Script File

```yaml
name: "PowerShell File"
commands:
  - type: "pwsh"
    name: "Deploy"
    working_directory: "./deploy"
    script_file: "deploy.ps1" # ./deploy/deploy.ps1
```

## Writing Scripts for Porch

- The exit code of the script decides the result. A native command's failure doesn't stop a PowerShell script, so check `$LASTEXITCODE` and `exit` with it, as in the example above.
- Read variables from `env` with `$env:NAME`.
- To pass data to later commands, append to the pipes named by `$env:PORCH_OUTPUT`, `$env:PORCH_ENV` and `$env:PORCH_PATH` with `>>` or `Out-File -Append`; `Add-Content` and `Set-Content` don't work on them. This works on macOS and Linux. See [Passing Data Between Commands](../../basics/data-flow/).

## HCL

In an HCL configuration, a PowerShell command is a `command` block inside a `workflow` block. See [HCL Configuration](../../basics/hcl/).

```hcl
command {
  type               = "pwsh"
  name               = "Build"
  script             = <<-EOT
    dotnet build -c Release
    exit $LASTEXITCODE
  EOT
  success_exit_codes = [0]
}
```

## Related

- [Shell Command](../shell/): run shell command lines
- [Flow Control](../../basics/flow-control/): run conditions, `if` expressions and skip codes
