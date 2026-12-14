+++
title = "TUI Implementation Details"
weight = 2
+++

This page describes how the TUI (`internal/tui`) is built, for people working on porch.

## Data flow

```text
runnables ──► eventstore.Store ──► tui.Runner ──► Bubble Tea program ──► Model.Update ──► State
               (masks events)      (Async subscriber)                     (only writer)
```

1. The runnables report typed `progress.Event`s, keyed by node ID, to the run's `eventstore.Store`. The store masks each event and passes it to its subscribers.
2. `tui.Runner` is a `progress.Reporter`. `porch run` subscribes it to the store with `eventstore.Async`, so a slow terminal never holds up the run. Its `Report` hands each event to the Bubble Tea program as a message.
3. `Model.Update` is the only code that changes the model. It applies each event to the `State`. Nothing in the TUI takes a lock.
4. When the run is over, `porch run` closes the store. That delivers every event to the TUI, and only then is `Runner.Run`'s `done` channel closed, so the TUI can say how the run went.

## State

`State` (`state.go`) is plain data, built from the compiled `plan.Plan` before the run starts, so the whole plan shows as pending from the first frame. Nodes are kept by the node ID they run with, in plan order:

- **Foreach**: a `foreachdirectory` only knows its items at run time. Until it reports `KindExpanded`, its commands are shown once, as templates. The expanded event replaces them with one batch per item, holding a copy of the commands with the IDs the item runs them with (`eventstore.RuntimeID`).
- **Waiting on**: a pending node lists the nodes in its plan `Needs` (the previous command of a serial batch, or `depends_on` in a graph) that have not finished.
- **Labels**: labels come from the plan, then from each event's masked `LabelPath`, so a value registered as a mask during the run is hidden from then on.
- **Counts and ETA**: counted over commands (nodes without children). ETA = elapsed × commands left / commands finished.
- **Output**: only the last line with text in it is kept per node, for the detail column. The output pane reads the rest from the store (see below).

A node that the plan does not have, from a command built outside the plan, is added under its batch when its first event arrives.

## Model

`Model` (`model.go`) holds the `State` and what the user has done with the view. Its pieces are in separate files:

- `nav.go`: the selection (a node ID), the collapsed batches, the filter and the pane with the focus. `visibleRows` turns the `State` into the rows of the tree as shown, after collapsing and filtering, and the selection is kept on a visible row (`fixSelection`). Until the user moves it, the selection follows the command that started last (`autoSelect`).
- `logpane.go`: the output pane. It holds the selected node's output as lines (`logBuffer`), cleaned up to be drawn (`cleanLine`: carriage returns, tabs, and every escape sequence but SGR colours), and the search.
- `keys.go`: the key bindings, as `bubbles/key` bindings, and the short and full help (`bubbles/help`).

### Output

`tui.WithOutput` gives the model a function to read a node's stored output; `porch run` passes `Store.Output`. When the selection changes, `loadLog` reads what the store kept of the node's output; after that, `Update` appends each `KindOutput` event of the node as it arrives.

The store's subscription is asynchronous, so the store can already hold output events that are still on their way to the model. To show each chunk once, the model counts the output events it has received per node (`seen`) and `loadLog` leaves out the store's events beyond that count; they are appended when they arrive.

The output is masked when it is drawn, as are the labels, so a value masked during the run is hidden from then on. Searches look at the masked text.

## Rendering

`view.go` renders the header, the two panes and a footer with the status and the help, or the search being typed. It reads the model and changes nothing. Both panes are `bubbles/viewport`s. The model handles every key itself; the viewports only take mouse wheel events. From 90 columns the panes are side by side; below that, only the pane with the focus is shown. `Model.now` is the clock, so tests can fix it.

## Failure summary

`summary.go` adds the panel shown once the run is over with a failure. On `runDoneMsg`, `Model.Update` asks `State.FirstFailure` for the first failed command in plan order (or the first failed batch) and keeps only its ID; the panel is drawn from the state and the plan each time, through the model's mask. Its cwd, exit code and stderr come from the node's `KindFinished` event (`Node.Cwd`, `Node.ExitCode`, `Node.Stderr`). The env diff is `plan.Plan.EnvDiff` between the plan node and its batch's, and the command is `plan.Node.Command`.

`y` returns a `tea.Cmd` that writes `ansi.SetSystemClipboard` (OSC 52) to the writer given with `WithClipboard` (`os.Stdout` in `Runner`) and reports back with `copiedMsg`, so the copy is tested against a buffer.

## Plan preview

`static.go` shows a plan without running it, for `porch plan --tui`. `NewPlanModel` is the same model and `State` with `static` set: there are no events or ticks, and the view draws the plan's details (`planDetail`) and a plan header instead of progress. `ShowPlan` runs it in the terminal; `WritePlan` renders the tree once, for when stdout is not a terminal.

## Mode selection

`cmd/porch/run` decides whether to show the TUI in `wantTUI`: `--no-tui` and `--tui` win; otherwise the TUI is shown when stdout is a terminal, the `CI` environment variable is not set and the events do not go to stdout.

## Testing

- `state_test.go`: table-style tests of `State`, with no terminal.
- `nav_test.go` and `logpane_test.go`: tests of the keys, the selection, the filter, following and searching the output, and reading it from a store, driven through `Model.Update`.
- `summary_test.go` and `static_test.go`: `FirstFailure`, the summary panel, its height in the two-pane and narrow layouts, and the copy; the plan preview and its keys (golden `summary`, `summary_narrow`, `plan` and `plan_print`).
- `view_test.go`: golden tests of whole views (initial plan, mid-run with a foreach expanded, finished with a failure, the output pane, a narrow terminal, a filter with the full help) in `testdata/*.golden`. Run `go test ./internal/tui -run TestView -update` to rewrite them after a deliberate change, and review the diff.
