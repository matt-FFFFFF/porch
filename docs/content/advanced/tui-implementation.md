+++
title = "TUI Implementation Details"
weight = 2
+++

This page describes how the TUI (`internal/tui`) and the event store it reads from (`internal/eventstore`) are built, for people working on porch.

## Data flow

```text
runnables ──► eventstore.Store ──┬─► tui.Runner ──► Bubble Tea program ──► Model.Update ──► State
              (masks, records)   │   (Async)                               (only writer)
                                 ├─► progress.JSONLReporter (Async, --events)
                                 └─► telemetry.SpanReporter (Sync, OpenTelemetry)
```

1. `porch run` and `porch apply` compile the configuration into a `plan.Plan`, build its runnables with `commands.FromPlan`, and give the top runnable the run's `eventstore.Store` as its `progress.Reporter`.
2. The runnables report typed `progress.Event`s, keyed by node ID: `KindStarted`, `KindReady` (a service), `KindOutput`, `KindSkipped`, `KindFinished` and `KindExpanded` (a foreach listed its items).
3. The store masks each event and passes it to its subscribers, in the same order for all of them.
4. `tui.Runner` is a `progress.Reporter`, subscribed with `eventstore.Async`, so a slow terminal never holds up the run. Its `Report` hands each event to the Bubble Tea program as a message.
5. `Model.Update` is the only code that changes the model. It applies each event to the `State`. Nothing in the TUI takes a lock.
6. When the run is over, `porch run` closes the store. That delivers every event to the async subscribers, and only then is `Runner.Run`'s `done` channel closed, so the TUI can say how the run went.

## Event store

`eventstore.Store` is the event log of a run and the one place where events are masked: labels, working directories, skip reasons, errors, stderr and output pass through the run's mask registry before any subscriber sees them. Node IDs are not masked; porch refuses to run a plan whose IDs hold a masked value.

- **Lifecycle events** are kept in order and never dropped. `Store.Events` returns them.
- **Output events** are kept per node in a ring of `DefaultOutputLimit` (10,000) events. `Store.Output` returns those kept and how many were dropped; the log file has all of the output.
- **Subscribers** are `Async` or `Sync`. An async subscriber gets events on its own goroutine, through a queue with no limit, so it neither blocks the run nor loses events. A sync subscriber is called before `Report` returns; it is for subscribers that commands ask for state. The OpenTelemetry `SpanReporter` is one: a command asks the store, through `progress.TraceContextProvider`, for its span's trace context as it starts, to set `TRACEPARENT`.
- **Results**: `Store.Results` builds the `runbatch.Results` of the run from the events, in the plan's shape. The results tree, `--out` and the `run_finished` event all come from it. A node that started but has no final event, for example because porch stopped waiting for it, gets a result with `ErrNotFinished`.

## State

`State` (`state.go`) is plain data, built from the compiled `plan.Plan` before the run starts, so the whole plan shows as pending from the first frame. Nodes are kept by the node ID they run with, in plan order:

- **Foreach**: a `foreachdirectory` only knows its items at run time. Until it reports `KindExpanded`, its commands are shown once, as templates. The expanded event replaces them with one batch per item, holding a copy of the commands with the IDs the item runs them with (`eventstore.RuntimeID`).
- **Waiting on**: a pending node lists the nodes in its plan `Needs` (the previous command of a serial batch, or `depends_on` in a graph) that have not finished. A ready service counts as finished here.
- **Settling**: when a batch ends, its children still pending are marked skipped, as a skipped batch, or a foreach that can't list its items, reports nothing for them.
- **Labels**: labels come from the plan, then from each event's masked `LabelPath`, so a value registered as a mask during the run is hidden from then on.
- **Messages**: a failed node's `Message` is the event's `Diagnostic` (the first line of its stderr), else its error; a skipped node's is the skip reason. The finished event also gives `Cwd`, `ExitCode` and `Stderr`, for the failure summary.
- **Counts and ETA**: counted over commands (nodes without children). ETA = elapsed × commands left / commands finished.
- **Output**: only the last line with text in it is kept per node, for the detail column. The output pane reads the rest from the store (see below).

A node that the plan does not have, from a command built outside the plan, is added under its batch when its first event arrives.

## Model

`Model` (`model.go`) holds the `State` and what the user has done with the view. Its pieces are in separate files:

- `nav.go`: the selection (a node ID), the collapsed batches, the filter and the pane with the focus. `visibleRows` turns the `State` into the rows of the tree as shown, after collapsing and filtering, and the selection is kept on a visible row (`fixSelection`). Until the user moves it, the selection follows the command that started last (`autoSelect`). `nextFailure` and `reveal` implement `e`.
- `logpane.go`: the output pane. It holds the selected node's output as lines (`logBuffer`, at most `maxLogLines`), cleaned up to be drawn (`cleanLine`: carriage returns, tabs, and every escape sequence but SGR colours), and the search.
- `keys.go`: the key bindings, as `bubbles/key` bindings, and the short and full help (`bubbles/help`).

`Ctrl+C` sends SIGINT to porch's own process, so the run stops as it does without the TUI: `Runner` starts Bubble Tea with `tea.WithoutSignalHandler`, and porch's signal broker handles the signal. The model shows the signals it receives (`signalMsg`) above the panes.

### Output

`tui.WithOutput` gives the model a function to read a node's stored output; `porch run` passes `Store.Output`. When the selection changes, `loadLog` reads what the store kept of the node's output; after that, `Update` appends each `KindOutput` event of the node as it arrives, and redraws the pane at most every 50 ms (`logRenderMsg`).

The store's subscription is asynchronous, so the store can already hold output events that are still on their way to the model. To show each chunk once, the model counts the output events it has received per node (`seen`) and `loadLog` leaves out the store's events beyond that count; they are appended when they arrive.

The output is masked when it is drawn, as are the labels, and masked again on each tick, so a value masked during the run is hidden from then on. Searches look at the masked text.

## Rendering

`view.go` renders the title, the progress line, the two panes, the failure summary, the status line and a footer with the help, or the search being typed. It reads the model and changes nothing. Both panes are `bubbles/viewport`s. The model handles every key itself; the viewports only take mouse wheel events. From 90 columns (`splitMinWidth`) the panes are side by side; below that, only the pane with the focus is shown. Text from the configuration or the run is drawn through `Model.safe`, which masks it, removes control and escape sequences, and masks it again. `Model.now` is the clock, so tests can fix it.

## Failure summary

`summary.go` adds the panel shown once the run is over with a failure. On `runDoneMsg`, `Model.Update` asks `State.FirstFailure` for the first failed command in plan order (or the first failed batch, or the root) and keeps only its ID; cancelled nodes are not failures. The panel is drawn from the state and the plan each time, through the model's mask. Its cwd, exit code and stderr come from the node's `KindFinished` event (`Node.Cwd`, `Node.ExitCode`, `Node.Stderr`). The env diff is `plan.Plan.EnvDiff` between the plan node and its batch's, with the `--mask-env` names from `WithMaskEnv`, and the command is `plan.Node.Command`.

`y` returns a `tea.Cmd` that writes `ansi.SetSystemClipboard` (OSC 52) to the writer given with `WithClipboard` (`os.Stdout` in `Runner`) and reports back with `copiedMsg`, so the copy is tested against a buffer.

## Plan preview

`static.go` shows a plan without running it, for `porch plan --tui`. `NewPlanModel` is the same model and `State` with `static` set: there are no events or ticks, the keys that need a run are disabled, and the view draws the plan's details (`planDetail`) and a plan header instead of progress, with the tree pane only. `ShowPlan` runs it in the terminal, keeping Bubble Tea's signal handler, as there is no run to stop; `WritePlan` renders the tree once, for when stdout is not a terminal.

## Mode selection

`cmd/porch/run` decides whether to show the TUI in `wantTUI`: `--no-tui` and `--tui` win; otherwise the TUI is shown when stdout is a terminal, the `CI` environment variable is not set and the events do not go to stdout. While the TUI is shown, log messages go to a `heldWriter`, masked, and are printed when the TUI returns. The run goes on in its own goroutine; when the user closes the TUI first, `porch run` waits for it before it prints the results.

## Testing

- `state_test.go`: table-style tests of `State`, with no terminal.
- `nav_test.go` and `logpane_test.go`: tests of the keys, the selection, the filter, following and searching the output, and reading it from a store, driven through `Model.Update`.
- `summary_test.go` and `static_test.go`: `FirstFailure`, the summary panel, its height in the two-pane and narrow layouts, and the copy; the plan preview and its keys.
- `view_test.go`: golden tests of whole views in `testdata/*.golden`: the initial plan, mid-run with a foreach expanded, finished with a failure, the output pane, a narrow terminal, a filter with the full help, the summary and the plan preview.
- `internal/eventstore`: the store, its subscribers and `Results`, including `results_run_test.go`, which checks the results built from events against those of real runs.

Rewrite the golden files after a deliberate change to the view, and review the diff:

```bash
go test ./internal/tui -update
```
