+++
title = "Graph Command"
weight = 6
+++

The `graph` command runs its commands as a dependency graph. Each command starts as soon as the commands named in its `depends_on` have finished, so independent work overlaps without waiting for unrelated steps.

Use it when serial and parallel batches can't describe the order you need. For example, B needs A, C needs A and X, and X is independent and slow:

```text
A ──► B
  ╲
   ► C
  ╱
X
```

With serial and parallel batches, either B waits for X for no reason or C doesn't wait for A. A graph runs X alongside A, starts B as soon as A is done, and starts C once both A and X are done.

## Attributes

### Required

- **`type: "graph"`**
- **`name`**: Name of the batch

### Optional

- **`commands`**: The commands to run.
- **`command_group`**: YAML only. The name of a command group to run, instead of `commands`. Setting both is an error.
- **`max_parallel`**: Maximum number of commands to run at once. `0`, the default, means no limit. Commands waiting for their dependencies don't take a slot.
- **`fail_fast`**: When a command fails, cancel the commands still running or waiting. Defaults to the `--fail-fast` flag.
- The [common attributes](../): `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `if`, `timeout`, `id` and `depends_on`. A `timeout` covers the whole batch.

### On the child commands

- **`id`**: Identifies the command, so its siblings can depend on it. Ids must be unique within the graph, but are local to it: two graphs, the copies a foreach makes, or a command group used twice can all use the same id.
- **`depends_on`**: Ids of sibling commands that must finish before the command starts.

## Basic Example

```yaml
name: "Build"
commands:
  - type: "graph"
    name: "Build graph"
    commands:
      - type: "shell"
        name: "A"
        id: "a"
        command_line: "make a"

      - type: "shell"
        name: "X (slow)"
        id: "x"
        command_line: "make x"

      - type: "shell"
        name: "B"
        depends_on: ["a"]
        command_line: "make b"

      - type: "shell"
        name: "C"
        depends_on: ["a", "x"]
        command_line: "make c"
```

## Execution Flow

1. Commands with no `depends_on` start at once, up to `max_parallel` at a time if it is set
2. When a command finishes, every command whose dependencies are now all done becomes ready
3. Before a ready command starts, its `runs_on_condition` is checked against the combined result of its dependencies (see below)
4. A command sees the outputs and exported environment variables of its dependencies, and of their dependencies, but not of other commands. See [Passing Data Between Commands](../../basics/data-flow/#which-commands-see-a-value)
5. The batch waits for every command, and fails if any command failed
6. Results are listed in the order the commands are defined, not the order they ran

### How dependencies decide whether a command runs

A command's `runs_on_condition` is checked as if its dependencies were the "previous command" of a serial batch:

- If every dependency succeeded, the command sees success, with the exit code of its first dependency (in `depends_on` order), which `success_exit_codes` may allow to be nonzero. If one of them ended with a `skip_exit_codes` code, the command is skipped, as it would be after that command in a serial batch. A command with no dependencies always sees success with exit code 0.
- Otherwise it sees the most severe result among its dependencies (error, then timed out, then cancelled, then warning, then skipped), with that dependency's exit code.

So with the default `runs_on_condition: success`, a command is skipped when a dependency fails or is skipped, and the skip passes on to the commands that depend on it. `always` runs regardless, and `error` runs only when a dependency failed. A failure doesn't affect commands that don't depend on it. A dependency that exited with `78` (skipped only itself) counts as a success.

An `if` expression that calls `success()`, `failure()`, `cancelled()` or `always()` replaces this check, so a command whose dependency was skipped can still run.

```yaml
- type: "graph"
  name: "Deploy"
  commands:
    - { type: "shell", name: "Build", id: "build", command_line: "make build" }
    - { type: "shell", name: "Deploy", id: "deploy", depends_on: ["build"], command_line: "make deploy" }
    - type: "shell"
      name: "Roll back"
      depends_on: ["deploy"]
      runs_on_condition: "error" # runs only if Deploy failed
      command_line: "make rollback"
    - type: "shell"
      name: "Docs"
      command_line: "make docs" # runs whatever happens to Build
```

## Load-time Checks

Porch checks the graph when it loads the configuration, before anything runs. Each of these fails with a message naming the commands involved:

- Two commands in the graph with the same `id`
- A `depends_on` that names an id that isn't a command in the same graph
- A cycle, such as `a → b → a` (a command depending on itself counts too)

`depends_on` only works between commands that are direct children of the same graph. Using it inside a `serial`, `parallel` or `foreachdirectory` command is an error.

## What a Graph Can Contain

A graph's children can be any command type, including `serial`, `parallel`, `foreachdirectory` and another `graph`. A container command is a single node: commands that depend on it wait until all of it has finished, and its overall result decides whether they run.

```yaml
- type: "graph"
  name: "Monorepo"
  commands:
    - { type: "shell", name: "Generate", id: "gen", command_line: "make generate" }
    - type: "foreachdirectory"
      name: "Test modules"
      id: "tests"
      depends_on: ["gen"]
      mode: "parallel"
      working_directory_strategy: "item_relative"
      commands:
        - { type: "shell", name: "Test", command_line: "go test ./..." }
    - { type: "shell", name: "Report", depends_on: ["tests"], command_line: "make report" } # waits for every module
```

To use `depends_on` inside a foreach, serial or parallel command, put a `graph` inside it.

A [`copycwdtotemp`](../copycwdtotemp/) command can't be a direct child of a graph, because the commands of a graph don't run in a fixed order. To run a graph in a temporary copy, put `copycwdtotemp` and the graph in a serial batch:

```yaml
- type: "serial"
  name: "Build in a copy"
  commands:
    - { type: "copycwdtotemp", name: "Copy" }
    - type: "graph"
      name: "Build graph" # runs in the copy
      commands:
        - { type: "shell", name: "A", id: "a", command_line: "make a" }
        - { type: "shell", name: "B", depends_on: ["a"], command_line: "make b" }
```

## Top-level Dependencies

You can also use `id` and `depends_on` on the top-level `commands` of a configuration, or on the commands of an HCL `workflow`, without a `graph` command. When any of them uses `depends_on`, the top level runs as a graph. See [Flow Control](../../basics/flow-control/#dependencies-between-commands).

## Related

- [Parallel Command](../parallel/): run independent commands at the same time
- [Serial Command](../serial/): run commands one after another
- [Flow Control](../../basics/flow-control/): run conditions and `if` expressions

## HCL

In an HCL configuration, `id` and `depends_on` are attributes of the `command` block:

```hcl
command {
  type = "graph"
  name = "Build graph"

  command {
    type         = "shell"
    name         = "A"
    id           = "a"
    command_line = "make a"
  }

  command {
    type         = "shell"
    name         = "B"
    depends_on   = ["a"]
    command_line = "make b"
  }
}
```
