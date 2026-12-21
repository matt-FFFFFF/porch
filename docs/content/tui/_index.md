+++
title = "Terminal User Interface (TUI)"
weight = 4
+++

The TUI shows a run as it happens. It shows the whole plan from the start, every command as pending, and updates each one as it starts, writes output and finishes. Next to the tree is the output of the selected command, and when the run fails, a panel with what went wrong.

![TUI Example](/porch/images/tui-example.png)

## When the TUI is shown

`porch run` and `porch apply` choose on their own:

- When stdout is a terminal and the `CI` environment variable is not set (or is `0` or `false`), porch shows the TUI.
- Otherwise, for example when you pipe porch's output, run it in CI or use `--events -`, porch logs progress as it runs and prints the [results tree](../output/#the-results-tree) at the end.

Use a flag to choose yourself:

```bash
# Always show the TUI (also -t or --interactive)
porch run -f workflow.yaml --tui

# Never show the TUI
porch run -f workflow.yaml --no-tui
```

`--tui` can't be combined with `--no-tui`, or with `--events -`, which needs stdout for the events.

## Layout

From top to bottom:

1. The title: porch and the name of the configuration.
2. The progress line: a bar over the commands, how many have finished out of how many, the counts of running (⚡), successful (✅), failed or cancelled (❌) and skipped (⏩) commands, the elapsed time and, once a command has finished, an estimate of the time left (`ETA`). The estimate assumes the commands left take as long, on average, as those that have finished.
3. When porch has received a signal, such as Ctrl+C, a line that says which, how many times and when the first arrived.
4. The two panes: the tree of the plan on the left, and the output of the selected command on the right. The pane with the focus has the brighter border.
5. When the run is over and something failed, the [failure summary](#when-the-run-fails).
6. The status line: running, finished successfully, or finished with errors, and the filter, when one is on.
7. The keys you can press, or the search you are typing.

### Narrow terminals

On a terminal narrower than 90 columns the panes don't fit side by side. The TUI shows one pane at a time: `Tab` switches between them, and `Enter` in the tree shows the output.

## The tree

The tree shows the plan grouped by batch. Each line shows a command or batch, its status icon, its label and how long it ran, or has been running. `›` and a highlighted label mark the selected line. A collapsed batch shows how many nodes it holds, as in `[+3]`.

| Icon | Status    | Meaning                                                                    |
| ---- | --------- | -------------------------------------------------------------------------- |
| ⏳   | Pending   | Not started yet                                                            |
| ⚡   | Running   | Running                                                                    |
| ⚑    | Ready     | A [`service`](../commands/service/) that is ready; it runs until it stops |
| ✅   | Success   | Finished successfully                                                      |
| ❌   | Failed    | Failed, or timed out                                                       |
| ⏩   | Skipped   | Skipped; the detail says why                                               |
| ⊘    | Cancelled | Stopped, or not started, because porch cancelled it (e.g. `--fail-fast`) |

A column on the right of the tree adds a detail, when the pane is wide enough for it next to the labels:

| Status              | Detail                                                                                  |
| ------------------- | --------------------------------------------------------------------------------------- |
| Running             | The last line of output, or `ready` for a ready service with no output                |
| Failed or cancelled | The first line of stderr, or the error                                                  |
| Skipped             | Why it was skipped                                                                      |
| Pending             | The commands it is waiting for (`waiting on build`), or `not run` once the run is over |

A `foreachdirectory` shows its commands once, marked `runs for each item`, until it has listed its items. Then it shows a batch for each item, with the commands under it.

Until you move the selection, it follows the command that started last, so the output pane shows what is running.

### Filters

`F` cycles the filter: all nodes, failed ones (failed or cancelled), running ones. The batches above a node that matches are shown too. The status line names the filter while one is on.

`e` selects the next failure after the selected line, going round to the start: a command or batch that failed or was cancelled, where none of the nodes under it did. It expands the batches above it and clears a filter that hides it.

## The output pane

The output pane shows what the selected command wrote to stdout and stderr, as it writes it. Lines written to stderr are drawn in a faint red, unless the command coloured them itself. Colours are kept; other terminal control sequences are removed, and a line that redraws itself with carriage returns (a progress bar) shows as its last state. A command with no output shows its detail instead, such as why it was skipped, or `Not started` or `No output`.

The title line shows the command's label and status, the search and its matches, and whether the pane is `following` the output or `paused`. The pane follows the output, keeping the newest line in view. Scrolling up stops following; scrolling back to the end, or pressing `f`, follows again.

porch keeps the last 10,000 chunks of output of each command for the TUI, and the pane shows at most the last 10,000 lines. When older output was dropped, the title says `older output dropped`; the command's [log file](../output/#log-files) has all of it.

### Search

Press `/` to search the output of the selected command. Type the text and press `Enter`, or `Esc` to cancel. You can also paste text that starts with `/`, such as `/error`, to open the search with the rest filled in; text pasted while you type a search goes into it.

On `Enter`, the pane jumps to the first match at or below the top of the pane and highlights it, and the title shows which match it is and how many there are, as in `/error 2/5`. `n` and `N` jump to the next and previous match, going round at the ends, and stop the pane following the output. The search ignores case and looks at the masked output.

## When the run fails

When the run is over and something failed, a panel under the panes shows the first failure: the first command, in plan order, that failed or timed out. When no command did, it is the first batch that failed, such as a `foreachdirectory` that can't list its directories; when only the run itself failed, the panel says `❌ Run failed:` and why. Cancelled commands are not counted as failures here. The TUI selects the failure, expanding the batches above it and clearing a filter that hides it, so the output pane shows its output.

The panel shows:

- `❌ First failure:` the batches above the command, its label and its exit code;
- `cwd`: the directory it ran in;
- `env`: how its environment differs from its batch's, or `same as its batch`. `+NAME=value` is a variable the batch doesn't set, `~NAME=value` one it sets to another value and `-NAME` one the command doesn't have. Masked variables show `(masked)`, both those the configuration masks and those `--mask-env` adds. A line break in a value shows as `\n`;
- `command`: the command line or script, as written in the configuration (its first 3 lines);
- `stderr`: the last 6 lines it wrote to stderr, or `error`: its error, if it wrote nothing there.

The command and stderr get fewer lines when the terminal is short. In a very short terminal the panel is left out, so the tree keeps its room.

Press `y` to copy the command and its stderr, as the results keep it, to the clipboard. The TUI copies with an OSC 52 escape sequence, which most terminals support. Some turn it off by default, and tmux needs `set -g set-clipboard on`. The panel says `copied to the clipboard` once the TUI has sent it.

## Keys

The keys act on the pane with the focus. Press `?` to show all of them.

| Key | In the tree | In the output pane |
| --- | ----------- | ------------------ |
| `↑`/`↓`, `k`/`j` | Move the selection | Scroll a line |
| `PgUp`/`PgDn`, `Ctrl+U`/`Ctrl+D` | Move the selection a page | Scroll a page |
| `g`/`Home`, `G`/`End` | Select the first or last line | Go to the start or end of the output |
| `←`/`h` | Collapse the selected batch, or select the batch above | Scroll left |
| `→`/`l` | Expand the selected batch, or select its first node | Scroll right |
| `Space` | Collapse or expand the selected batch | Scroll a page down |

These keys work in either pane:

| Key | Action |
| --- | ------ |
| `Tab` | Switch the focus between the tree and the output |
| `Enter` | Move the focus to the output |
| `e` | Select the next failure (see [Filters](#filters)) |
| `F` | Cycle the filter: all, failed, running |
| `f` | Follow the output, or stop following it |
| `/` | Search the output; `Enter` searches, `Esc` cancels |
| `n`/`N` | Jump to the next or previous match |
| `y` | Copy the failed command and its stderr to the clipboard, once the run has failed |
| `?` | Show or hide all the keys |
| `q` | Close the TUI |
| `Ctrl+C` | Stop the run, as Ctrl+C does without the TUI; press it again to stop at once |

The mouse wheel scrolls the pane under the pointer.

## Closing the TUI

When you close the TUI with `q` before the run is over, porch waits for the run to finish. Either way, porch then prints the results tree. Log messages written while the TUI was open are printed then too.

The TUI can be combined with `--out` and `--events` to a file:

```bash
porch run -f workflow.yaml --tui --out results
porch show results
```

`run_finished` is written to the events when the run ends, not when you close the TUI.

## Previewing a plan

`porch plan --tui` shows the plan in the same tree, without running anything:

```bash
porch plan -f workflow.yaml --tui
```

The tree marks batches with `▾` and commands with `•`, and the line under the title counts the commands. The column on the right shows, for each command:

- what it runs: the first line of its command line or script;
- `after build`: the commands it waits for, through `depends_on`;
- `will skip`: its `if` is false, so it won't run;
- `per item (known after apply)`: a command under a `foreachdirectory`, which runs once per directory;
- `cwd (known after apply)`: a working directory set by a `copycwdtotemp` command before it;
- `if (known after apply)`: an `if` that reads the outputs of earlier commands.

There is only the tree, as nothing runs. Its keys work as in a run: move the selection, collapse and expand batches, `?` for help. Press `q` or `Ctrl+C` to exit. When stdout is not a terminal, for example when you pipe it, `porch plan --tui` prints the tree once, 100 columns wide, instead. `--tui` can't be combined with `--json`. The values of masked variables are hidden, as in the text `porch plan` prints. See [Plan and Apply](../basics/plan-apply/).

## Masking

Labels, output, errors and the failure summary are masked before the TUI shows them, as in every other output. A value registered with `::add-mask::` during the run is hidden from then on, also in output already shown. See [Secret Masking](../output/#secret-masking).

## Related

- [Output Control](../output/) - Results, events, log files and masking
- [TUI implementation](../advanced/tui-implementation/) - How the TUI is built
