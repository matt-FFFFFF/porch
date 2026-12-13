+++
title = "Passing Data Between Commands"
weight = 4
+++

Commands can pass outputs, environment variables and `PATH` entries to the commands that run after them, much like `GITHUB_OUTPUT`, `GITHUB_ENV` and `GITHUB_PATH` in GitHub Actions.

{{% notice warning %}}
Passing data between commands works on **macOS and Linux only**. On Windows, `PORCH_OUTPUT`, `PORCH_ENV` and `PORCH_PATH` are not set. `if` expressions, `${{ }}` placeholders and exit code 78 still work on Windows. Windows support is tracked in [#83](https://github.com/matt-FFFFFF/porch/issues/83).
{{% /notice %}}

## Writing values

porch gives each command three environment variables, each naming a pipe the command can append to:

| Variable       | What to write                                    | Seen by later commands as         |
| -------------- | ------------------------------------------------ | --------------------------------- |
| `PORCH_OUTPUT` | `name=value` lines                               | `commands.<id>.outputs.<name>`    |
| `PORCH_ENV`    | `NAME=value` lines                               | environment variables             |
| `PORCH_PATH`   | one directory per line                           | entries at the front of `PATH`    |

```yaml
commands:
  - type: shell
    name: Get version
    id: version
    command_line: |
      echo "version=$(git describe --tags)" >> "$PORCH_OUTPUT"
      echo "BUILD_MODE=release" >> "$PORCH_ENV"
      echo "$PWD/bin" >> "$PORCH_PATH"
```

For a multi-line value, use a delimiter:

```sh
{
  echo "notes<<EOF"
  cat CHANGELOG.md
  echo "EOF"
} >> "$PORCH_OUTPUT"
```

Rules:

- Output names start with a letter or `_` and may contain letters, digits, `_` and `-`. Environment variable names may not contain `-`.
- `PORCH_ENV` may not set `PATH` or the `PORCH_*` variables. Use `PORCH_PATH` to add to `PATH`.
- Outputs can only be read through the command's `id`, so give a command an `id` if others need its outputs.
- A command may write at most 1 MiB to each variable. Writing more, or writing a malformed line, fails the command.
- Values are read even when the command fails, as in GitHub Actions.

### Why pipes

The variables name pipes (`/dev/fd/3`, `/dev/fd/4` and `/dev/fd/5`), not files. A pipe can only be appended to, porch keeps what is written in memory, and nothing is written to disk, so a later or parallel command can't read or change what an earlier one wrote. A process running as the same user can still reach the pipe through `/proc/<pid>/fd`, so this is not a security boundary between processes of the same user.

Because they are pipes:

- `echo ... >> "$PORCH_OUTPUT"`, `printf`, `cat` and similar work. In PowerShell, `>> $env:PORCH_OUTPUT` and `Out-File -Append` work, but `Add-Content` and `Set-Content` don't ("Stream does not support seeking").
- A process the command leaves running in the background inherits the pipes. porch reads what was written up to shortly after the command exits, and ignores anything written later.
- A tool that closes the file descriptors it inherits (for example `sudo` with its default `closefrom`) can't write to them.

## Reading values

Use a `${{ ... }}` placeholder in an `env` value to pass an output to a command:

```yaml
  - type: shell
    name: Tag image
    env:
      VERSION: "${{ commands.version.outputs.version }}"
    command_line: docker tag app:latest "app:$VERSION"
```

Placeholders are only expanded in `env` values, never in `command_line` or `script`. That way an output holding quotes or `;` is never run by the shell. An output that was not set expands to an empty string.

Variables exported through `PORCH_ENV` are set directly. A command's own `env`, including `env` it inherits from its batch, takes precedence over an exported variable with the same name.

In HCL, `${` starts an HCL template, so write the placeholder as `$${{ ... }}`:

```hcl
env = { VERSION = "$${{ commands.version.outputs.version }}" }
```

## Which commands see a value

A command sees the values of the commands that **finished before it started** and that it comes after:

- In a `serial` batch, each command sees what the commands before it exported.
- In a `graph`, a command sees what its dependencies exported, and what their dependencies exported. It never sees values from a command it does not depend on, even one that has already finished.
- In a `parallel` batch, the commands never see each other's values.
- Values bubble out of a batch: the command after a batch, or a command that depends on it, sees everything exported inside it.

## Conditions

Outputs and environment variables can also be read in `if` expressions. See [Flow Control]({{% relref "flow-control" %}}).
