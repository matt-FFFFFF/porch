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

Below it are two panes side by side: the tree of the plan on the left, and the output of the selected command on the right.

### The tree

The tree shows the plan grouped by batch. Each line shows a command or batch, its status and how long it ran. `›` marks the selected line. A column on the right of the tree adds a detail, when the pane is wide enough for it next to the labels:

| Status | Detail |
| ------ | ------ |
| Running | the last line of output |
| Failed or cancelled | the first line of stderr, or the error |
| Skipped | why it was skipped |
| Pending | the commands it is waiting for (`waiting on build`), or `not run` once the run is over |

A `foreachdirectory` shows its commands once, marked `runs for each item`, until it has listed its items. Then it shows a batch for each item, with the commands under it.

Until you move the selection, it follows the command that started last, so the output pane shows what is running. A collapsed batch shows how many nodes it holds, as in `[+3]`.

### The output pane

The output pane shows what the selected command wrote to stdout and stderr, as it writes it. Lines written to stderr are drawn in a faint red, unless the command coloured them itself. Colours are kept; other terminal control sequences are removed, and a line that redraws itself with carriage returns (a progress bar) shows as its last state. A command with no output shows its detail instead, such as why it was skipped.

The pane follows the output, keeping the newest line in view. Scrolling up stops following, and scrolling back to the end (or pressing `f`) follows again. The title line says whether the pane is following.

The TUI keeps the last 10,000 chunks of output for each command. When older output was dropped, the title says `older output dropped`; the command's log file has all of it.

Press `/` to search the output. Type the text and press `Enter`. You can also paste text that starts with `/`, such as `/error`, to open the search with the rest filled in; text pasted while you type a search goes into it. Once you press `Enter`, the pane jumps to the first match at or below the top of the pane and highlights it, and the title shows the match count. `n` and `N` jump to the next and previous match. The search ignores case and looks at the masked output.

### Narrow terminals

On a terminal narrower than 90 columns the panes do not fit side by side. The TUI shows one pane at a time: `Tab` (or `Enter` in the tree) switches between them.

### When the run fails

When the run is over and something failed, a panel under the panes shows the first failure: the first command, in plan order, that failed, or the first batch when no command did (a `foreachdirectory` that cannot list its directories, for example). The TUI selects it, expanding the batches above it and clearing a filter that hides it, so the output pane shows its output. The panel shows:

- the batches above the command, its label and its exit code;
- `cwd`: the directory it ran in;
- `env`: how its environment differs from its batch's. `+NAME=value` is a variable the batch does not set, `~NAME=value` one it sets to another value and `-NAME` one the command does not have. Masked variables show `(masked)`, both those the configuration masks and those `--mask-env` adds. A line break in a value shows as `\n`;
- `command`: the command line or script, as written in the configuration (the first lines of a long one);
- `stderr`: the last lines of what it wrote to stderr, or its error if it wrote nothing there.

Press `y` to copy the command and its stderr to the clipboard. The TUI copies with an OSC 52 escape sequence, which most terminals support. Some turn it off by default, and tmux needs `set -g set-clipboard on`.

The panel needs a few lines; in a very short terminal it is left out so the tree keeps its room.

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

The keys act on the pane with the focus, which has the brighter border. Press `?` to show all of them.

| Key | Action |
| --- | ------ |
| `↑`/`↓`, `k`/`j` | Move the selection in the tree, or scroll the output a line |
| `PgUp`/`PgDn` | Move or scroll a page |
| `g`/`Home`, `G`/`End` | Go to the top or the bottom |
| `←`/`h` | Collapse the selected batch, or select the batch above |
| `→`/`l` | Expand the selected batch, or select its first node |
| `Space` | Collapse or expand the selected batch (in the output: a page down) |
| `Tab` | Switch the focus between the tree and the output |
| `Enter` | Move the focus to the output |
| `e` | Select the next failure: a command or batch that failed or was cancelled, where none of the nodes under it did |
| `F` | Cycle the filter: all nodes, failed ones, running ones. The batches above a node that matches are shown too |
| `f` | Follow the output, or stop following it |
| `/` | Search the output; `Enter` searches, `Esc` cancels |
| `n`/`N` | Jump to the next or previous match |
| `y` | Copy the failed command and its stderr to the clipboard (once the run has failed, see [When the run fails](#when-the-run-fails)) |
| `?` | Show or hide all the keys |
| `q` | Close the TUI |
| `Ctrl+C` | Stop the run, as it does without the TUI; in the plan preview, close it as `q` does |

The mouse wheel scrolls the pane under the pointer.

When you close the TUI before the run is over, porch waits for the run to finish and then prints the results tree. Log messages written while the TUI was open are printed then too.

## Previewing a plan

`porch plan --tui` shows the plan in the same tree, without running anything. The column on the right shows what each command runs (the first line of its command line or script), the commands it waits for in a graph (`after build`), whether its `if` lets it run (`will skip`) and what porch only knows when the plan runs, marked `(known after apply)`:

- `per item (known after apply)`: a command under a `foreachdirectory`, which runs once per directory;
- `cwd (known after apply)`: a working directory set by a `copycwdtotemp` command before it;
- `if (known after apply)`: an `if` that reads the outputs of earlier commands.

The tree keys work as in a run: move the selection, collapse and expand batches, `?` for help. There is no output pane, as nothing runs. Press `q` or `Ctrl+C` to exit; there is nothing to stop. When stdout is not a terminal, for example when you pipe it, `porch plan --tui` prints the tree once, 100 columns wide, instead. `--tui` cannot be combined with `--json`. The values of masked variables are hidden, as in the text `porch plan` prints.

```bash
porch plan -f workflow.yaml --tui
```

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
