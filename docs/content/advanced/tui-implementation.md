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
- **Output**: only the last line with text in it is kept per node; the store keeps a bounded tail of each node's output (`Store.Output`) and the log files hold all of it.

A node that the plan does not have, from a command built outside the plan, is added under its batch when its first event arrives.

## Rendering

`view.go` renders the header, a tree in a `bubbles/viewport` and a footer. It reads the model and changes nothing. `Model.now` is the clock, so tests can fix it.

## Mode selection

`cmd/porch/run` decides whether to show the TUI in `wantTUI`: `--no-tui` and `--tui` win; otherwise the TUI is shown when stdout is a terminal, the `CI` environment variable is not set and the events do not go to stdout.

## Testing

- `state_test.go`: table-style tests of `State`, with no terminal.
- `view_test.go`: golden tests of whole views (initial plan, mid-run with a foreach expanded, finished with a failure) in `testdata/*.golden`. Run `go test ./internal/tui -run TestView -update` to rewrite them after a deliberate change, and review the diff.
