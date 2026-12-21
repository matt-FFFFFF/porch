+++
title = "Plan and Apply"
weight = 6
+++

`porch plan` shows what `porch run` would do without running anything. `porch apply` runs a plan that `porch plan` saved, so what runs is exactly what was reviewed.

## Showing a plan

```bash
porch plan -f workflow.yaml
porch plan -f ./ci --var environment=production
```

`porch plan` takes the same configuration flags as `porch run`: `-f` (repeatable), `--var`, `--var-file` and `--config-timeout`. It prints every command as a tree, grouped by batch:

```text
Plan: Data flow (9 nodes)

.  serial  Data flow
    cwd: .
  version  shell  Version
      cwd: .
      command: echo "version=1.2.3" >> "$PORCH_OUTPUT"
  1  graph  Build
      needs: version
      cwd: .
    1/compile  shell  Compile
        cwd: .
        env: VERSION=(known after apply)
        command: echo "compiling $VERSION"
    1/1  shell  Package
        needs: 1/compile
        cwd: .
        command: echo "packaging"
    1/2  shell  Lint
        cwd: .
        command: echo "linting"
        if: exists('go.mod') → (known after apply)
```

Each line names the command's ID, type and label, followed by:

- `needs`: the commands that finish before it starts. In a serial batch, that is the command before it. In a graph, it is the commands in its `depends_on`. Commands in a parallel batch need nothing.
- `cwd`: its working directory, resolved against the batches above it.
- `env`: its environment, merged with that of its batches. The values of masked variables show as `(masked)`.
- `command`, `script` or `foreach`: what it runs.
- `if`: its `if` expression and the outcome. An expression that reads nothing from the run, such as `if: "false"`, is evaluated when the plan is made, so the plan shows `will run` or `will skip`.

Nothing runs while the plan is made, and porch looks up nothing on the machine. A missing `pwsh` or working directory is only an error when the plan runs.

### Known after apply

Some values only exist once the plan runs. The plan shows them as *(known after apply)*:

- env values that read `${{ }}` placeholders, such as the outputs of earlier commands. Only env values are interpolated, so a placeholder in a command line or script is shown, and run, as written;
- `if` expressions that read `env`, `commands`, `exists()`, the clock (`now()`) or the status functions `success()`, `failure()`, `cancelled()` and `always()`;
- the working directory of commands after a `copycwdtotemp` command, which is a new temporary directory each run;
- the working directory of commands under a `foreachdirectory` command with `working_directory_strategy: item_relative`;
- the commands under a `foreachdirectory` command. They run once for each directory found at run time, so the plan shows them once, as a template.

### Command IDs

Every command in a plan has an ID made from its batch's ID and its own ID, joined with `/`. The command's own ID is its `id`, if it has one, or else its position in the batch, counting from 0. The root batch is `.`.

IDs stay the same when a command is renamed. To give a command an ID that also survives commands being added or moved around it, set its `id`. An `id` cannot contain `/`, cannot be only digits and cannot be `.`. Two commands in the same batch cannot share an `id`.

`--events` writes each command's ID as `nodeId`. A command under a `foreachdirectory` gets the ID `<foreach ID>/<item index>/<its ID under the foreach>` when it runs.

## Checking a configuration

`porch validate` makes the plan and reports only whether the configuration is valid. It exits 1 when the configuration is not valid, for example:

- a field porch does not know, such as a misspelt `comand_line`. YAML configurations are read strictly;
- a `command_group` that is not defined;
- a `depends_on` that names an unknown ID, or that forms a cycle;
- two commands in the same batch with the same `id`;
- an `if` expression that does not compile.

```bash
porch validate -f workflow.yaml
```

## Saving and applying a plan

```bash
porch plan -f workflow.yaml --out plan.json
# review plan.json, or the tree porch plan printed
porch apply plan.json
```

`porch apply` takes the execution flags of `porch run`, such as `--tui`, `--out`, `--events`, `--fail-fast` and `--log-dir`. It rejects `-f`, `--var` and `--var-file`, because the configuration was read when the plan was made.

`porch plan --json` prints the plan file to stdout instead of the tree. `porch plan --tui` shows the plan in the tree of the [TUI](../../tui/#previewing-a-plan), where you can scroll through it; without a terminal it prints that tree once.

### The plan file

The plan file is JSON, described by [`schema/porch.plan.schema-1.json`](https://github.com/matt-FFFFFF/porch/blob/main/schema/porch.plan.schema-1.json). It holds:

- `format_version`: the version of the file format, currently 1. `porch apply` refuses a plan with a different version; make the plan again with the porch that applies it;
- `porch_version`: the version of porch that made the plan;
- `checksum`: the SHA-256 of the plan. `porch apply` refuses a plan that was changed after it was written;
- `nodes`: every command and batch, with the settings shown in the tree.

### Masked variables

The values of the variables named in `mask` are not written to the plan file. The plan lists the variables each command needs in `env_refs`, and `porch apply` reads their values from its own environment. If one is not set, `porch apply` stops before anything runs:

```bash
DEPLOY_TOKEN=... porch apply plan.json
```

`porch plan --out` refuses to write a plan in which the value of a masked variable appears somewhere else, for example interpolated into a command line:

```text
node 0 contains the value of masked variable DEPLOY_TOKEN; reference $DEPLOY_TOKEN instead
```

Values shorter than 4 characters are not looked for, as they turn up in almost any plan by chance.

