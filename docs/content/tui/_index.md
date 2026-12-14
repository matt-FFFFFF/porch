+++
title = "Terminal User Interface (TUI)"
weight = 4
+++

The TUI shows a run as it happens. It shows the whole plan from the start, every command as pending, and updates each one as it starts, writes output and finishes.

![TUI Example](/porch/images/tui-example.png)

## When the TUI is shown

By default, porch picks the TUI on its own:

- When stdout is a terminal and the `CI` environment variable is not set (or is `0` or `false`), porch shows the TUI.
- Otherwise, for example when you pipe porch's output, run it in CI or use `--events -`, porch runs plainly and prints the results tree at the end.

Use a flag to choose yourself:

```bash
# Always show the TUI (also -t or --interactive)
porch run -f workflow.yaml --tui

# Never show the TUI
porch run -f workflow.yaml --no-tui
```

`porch apply` takes the same flags. `--tui` cannot be combined with `--no-tui`, or with `--events -`, which needs stdout for the events.

## What it shows

The top line is a progress bar over the commands, the counts of running, successful, failed and skipped commands, the elapsed time and, once a command has finished, an estimate of the time left. The estimate assumes the commands left take as long, on average, as those that have finished.

Below it is the tree of the plan, grouped by batch. Each line shows a command or batch, its status and how long it ran. The column on the right adds a detail:

| Status | Detail |
| ------ | ------ |
| Running | the last line of output |
| Failed or cancelled | the first line of stderr, or the error |
| Skipped | why it was skipped |
| Pending | the commands it is waiting for (`waiting on build`), or `not run` once the run is over |

A `foreachdirectory` shows its commands once, marked `runs for each item`, until it has listed its items. Then it shows a batch for each item, with the commands under it.

### Status icons

| Icon | Status    | Description                                   |
| ---- | --------- | --------------------------------------------- |
| ⏳   | Pending   | Not started yet                               |
| ⚡   | Running   | Running                                       |
| ⚑    | Ready     | A service that is ready; it runs until it stops |
| ✅   | Success   | Finished successfully                         |
| ❌   | Failed    | Failed, or timed out                          |
| ⏩   | Skipped   | Skipped, see the detail for why               |
| ⊘    | Cancelled | Stopped, or not started, because porch cancelled it (e.g. `--fail-fast`) |

### Keys

| Key | Action |
| --- | ------ |
| `↑`/`↓`, `j`/`k` | Scroll the tree |
| `PgUp`/`PgDn` | Scroll a page |
| `q` | Close the TUI |
| `Ctrl+C` | Stop the run, as it does without the TUI |

When you close the TUI before the run is over, porch waits for the run to finish and then prints the results tree. Log messages written while the TUI was open are printed then too.

## Saving results

The TUI can be combined with `--out` and `--events`:

```bash
porch run -f workflow.yaml --tui --out results
porch show results
```

`run_finished` is written to the events when the run ends, not when you close the TUI.

## Masking

Labels, output and errors are masked before the TUI shows them, as in every other output. See [Output Control](../output/).

## Related

- [Output Control](../output/) - Results, events and masking
- [TUI implementation](../advanced/tui-implementation/) - How the TUI is built
