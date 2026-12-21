+++
title = "Circular Dependency Detection"
weight = 1
+++

porch checks a configuration for dependency cycles when it compiles it, before anything runs. `porch run`, `porch plan` and `porch validate` all refuse a configuration with a cycle, and exit with code 1. Use `porch validate` to check a configuration without running it:

```bash
porch validate -f workflow.yaml
```

## Command group cycles

A batch can take its commands from a [command group](../../commands/serial/#command-groups) with `command_group`, and a group can hold batches that reference other groups. porch follows these references and refuses a cycle: a group that references itself, directly or through other groups, however deeply the reference is nested.

```yaml
name: infinite loop example
command_groups:
  - name: group_one
    commands:
      - type: serial
        name: reference to two
        command_group: group_two
  - name: group_two
    commands:
      - type: serial
        name: reference to one
        command_group: group_one
commands:
  - type: parallel
    name: start
    command_group: group_one
```

```text
ERROR: failed to build config from file loop.yaml: invalid command group 'group_one': in command 0 of group group_one: in command 0 of group group_two: circular dependency detected: group_one → group_two → group_one → group_one
```

The error names each group and the index of the command in it (counting from 0) that leads to the next, and the path of the cycle.

A group that references itself is a cycle too:

```yaml
command_groups:
  - name: recursive_group
    commands:
      - type: shell
        name: first command
        command_line: echo "first"
      - type: serial
        name: self reference
        command_group: recursive_group
```

```text
ERROR: failed to build config from file self.yaml: invalid command group 'recursive_group': in command 1 of group recursive_group: circular dependency detected: recursive_group → recursive_group → recursive_group
```

Groups can still reference each other without a cycle, to any depth up to 100 nested references:

```yaml
name: valid nested example
command_groups:
  - name: setup
    commands:
      - type: shell
        name: prepare
        command_line: echo "preparing"
      - type: serial
        name: run tests
        command_group: test_suite
  - name: test_suite
    commands:
      - type: shell
        name: unit tests
        command_line: echo "running unit tests"
      - type: serial
        name: cleanup
        command_group: cleanup
  - name: cleanup
    commands:
      - type: shell
        name: clean up
        command_line: echo "cleaning up"
commands:
  - type: serial
    name: main workflow
    command_group: setup
```

## Graph cycles

In a [`graph`](../../commands/graph/) batch, or a list of commands that uses `depends_on`, each command waits for the commands whose `id`s it lists. porch refuses a cycle among them, and names the commands in it:

```yaml
name: graph cycle
commands:
  - type: graph
    name: g
    commands:
      - type: shell
        id: a
        name: a
        command_line: echo a
        depends_on: [b]
      - type: shell
        id: b
        name: b
        command_line: echo b
        depends_on: [a]
```

```text
ERROR: failed to build config from file graph.yaml: error building configuration: dependency cycle in graph "g": a → b → a (each command depends on the next)
```

porch also refuses a `depends_on` that names an `id` no command in the graph has, and two commands with the same `id`:

```text
unknown dependency: "test" depends on "nope", which is not the id of a command in graph "ids"
duplicate command id: "build" is used by both "build" and "build2" in graph "ids"
```

## Configuration timeout

Compiling a configuration, including resolving its command groups, may take at most `--config-timeout` seconds (30 by default). When it takes longer, porch stops with `configuration building timed out`.

```bash
porch run -f workflow.yaml --config-timeout 60
```

## Related

- [Command Groups](../../commands/serial/#command-groups) - Reusable sets of commands
- [Graph](../../commands/graph/) - Commands that run as their dependencies allow
- [Plan and Apply](../../basics/plan-apply/#checking-a-configuration) - `porch plan` and `porch validate`
