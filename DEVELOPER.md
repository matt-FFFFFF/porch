# Developer Guide for Porch

## Setting up

porch is written in Go. The tool versions used in CI are pinned in `mise.toml`; install them with [mise](https://mise.jdx.dev/):

```bash
mise install
```

The documentation site uses the relearn Hugo theme as a git submodule. Fetch it to build the docs:

```bash
git submodule update --init
```

## Building and testing

| Command | What it does |
| ------- | ------------ |
| `make build` | Build `./porch` |
| `make install` | Install porch into `$GOBIN` |
| `make test` | Run all tests |
| `make testrace` | Run all tests with the race detector |
| `make testcover` | Run all tests and write `coverage.html` |
| `make lint` | Run golangci-lint |
| `make precommit` | Run `go fmt`, `go vet` and `golangci-lint run --fix` |

Most tests run commands with `/bin/sh`, so run them on Linux or macOS (on Windows, use WSL). CI also runs:

- `GOOS=windows go vet ./...` and `govulncheck ./...`;
- the Windows process tree tests: `go test -v -run 'Windows' ./internal/runbatch/` on Windows;
- the Linux cgroup tests as root, so they are not skipped:

  ```bash
  go test -c -o /tmp/runbatch.test ./internal/runbatch/
  cd internal/runbatch
  sudo env PORCH_TEST_REQUIRE_CGROUPS=1 /tmp/runbatch.test -test.run 'Cgroup|Escaped|LeavesItsGroup|StopsProcessGroup|Service_'
  ```

The TUI has golden tests of whole views in `internal/tui/testdata`. After a deliberate change to the view, rewrite them with `go test ./internal/tui -update` and review the diff.

To preview the documentation:

```bash
cd docs
hugo server
```

## How porch works

A run goes through these stages:

1. **Configuration**: `internal/config` reads a YAML file or an HCL directory (`internal/config/hcl`) and resolves command groups.
2. **Plan**: each command type's `Commander` compiles its command into a `plan.Node` (`internal/plan`). The plan is an immutable tree of nodes with stable IDs, resolved working directories, merged environments and a type-specific `Spec`. Compiling has no side effects and looks up nothing on the machine, so `porch plan --out` can save a plan on one machine and `porch apply` run it on another.
3. **Build**: `commands.FromPlan` builds the plan's runnables (`runbatch.Runnable`), children first, with each `Commander`'s `Build`. This is where executables such as the shell are looked up.
4. **Run**: the runnables in `internal/runbatch` run the commands. Command output goes through `internal/outputpipe`, which masks secrets, keeps the head and tail of each stream and writes log files. Each runnable reports `progress.Event`s (`internal/progress`).
5. **Events**: the run's `eventstore.Store` masks and records the events and passes them on to the TUI (`internal/tui`), the JSON Lines events and OpenTelemetry spans (`internal/telemetry`). The results tree and the `--out` file are built from the store's events.

The CLI commands are in `cmd/porch`; `porch run` and `porch apply` run a plan with the same code in `cmd/porch/run`. The [TUI implementation](docs/content/advanced/tui-implementation.md) page describes the event store and the TUI in more detail.

## Adding a command type

1. Create a package for the command under `internal/commands`, for example `internal/commands/mycommand`.

1. Add a `Definition` type for its YAML, embedding `commands.BaseDefinition` inline. Describe each field in a `docdesc` tag, which `porch config` and the JSON schema use:

    ```go
    type Definition struct {
      commands.BaseDefinition `yaml:",inline"`
      Target string `yaml:"target" docdesc:"What to act on"`
    }
    ```

1. Add its settings to the plan: a `Type…` constant in `internal/plan/plan.go`, a `Spec` type in `internal/plan/spec.go` with a case for it in `newSpec` so plan files can be read back, and a case in `Node.Command` (`internal/plan/print.go`) if it runs something the plan and the TUI should show. A change to the plan file format needs a new `plan.FormatVersion`.

1. If the command is available in HCL, add its attributes to `CommandBlock` in `internal/config/hcl/workflow_block.go`.

1. Implement `commands.Commander`:

    - `CompileYAML` decodes the definition with `commands.DecodeYAML`, makes the node with `Definition.ToNode` and sets its `Spec`.
    - `CompileHCL` does the same from the HCL block, with `commands.HclCommandToNode`.
    - `Build` makes the runnable from a node of a finalized plan, with `commands.BaseFromNode` for the common settings. A batch gets its children's runnables, already built.

    `internal/commands/shellcommand` is a short example to follow.

1. Implement `schema.Provider` and `schema.Writer` (`internal/schema`), so `porch config` documents the command and `porch config schema` includes it.

1. Add a `register.go` that registers the commander under its type name:

    ```go
    const commandType = "mycommand"

    // Register registers the command in the given registry.
    func Register(r commandregistry.Registry) {
      err := r.Register(commandType, &Commander{})
      if err != nil {
        panic(err)
      }
    }
    ```

1. Add `mycommand.Register` to the `commandregistry.New` call in `cmd/porch/main.go`.

1. Write tests next to the code: unit tests in `_test.go` files, and tests that run real commands in `_integration_test.go` files.

1. Document the command in `docs/content/commands` and add it to `docs/content/commands/_index.md`.

## Results

Every runnable returns `runbatch.Results`: at least one `*runbatch.Result`, with a child result for each command a batch ran or skipped. The main fields are:

```go
type Result struct {
    ExitCode   int               // Exit code of the command or batch
    Error      error             // The error, if any
    Status     ResultStatus      // Success, skipped, error, timed out, cancelled, …
    StdOut     []byte            // What the result keeps of stdout
    StdErr     []byte            // What the result keeps of stderr
    Label      string            // Label of the command or batch
    Children   Results           // Results of the commands in a batch
    Outputs    map[string]string // Outputs the command set through PORCH_OUTPUT
    Cwd        string            // Working directory it ran in
    Type       string            // Type of the runnable, e.g. OSCommand, SerialBatch
    LogFile    string            // File with the full output, if any
    Truncated  bool              // StdOut or StdErr holds only part of the output
    StartedAt  time.Time         // Zero if it never started
    FinishedAt time.Time
    Duration   time.Duration
}
```

Set `Status` on every result: its zero value is `ResultStatusUnknown`.

## Debugging

To debug porch in VS Code, add a launch configuration like this to `.vscode/launch.json`:

```json
{
  "version": "0.2.0",
  "configurations": [
    {
      "name": "Launch porch",
      "type": "go",
      "request": "launch",
      "mode": "debug",
      "program": "${workspaceFolder}/cmd/porch",
      "env": { "PORCH_LOG_LEVEL": "DEBUG" },
      "args": ["run", "--no-tui", "--details", "-f", "${workspaceFolder}/examples/complex-nested.yml"],
      "cwd": "${workspaceFolder}"
    }
  ]
}
```

- `args`: the porch command to debug. `--no-tui` keeps the TUI out of the debug console.
- `cwd`: the directory porch runs in, which relative paths in the configuration are resolved against.
- `env`: environment variables the configuration needs. `PORCH_LOG_LEVEL=DEBUG` adds the source of each log message.

Set your breakpoints and start the debugger. If Delve fails to start, install its latest version: `go install github.com/go-delve/delve/cmd/dlv@latest`.

## Contributing

1. Fork the repository and create a branch for your change.
1. Make the change, with tests for new behaviour, and update the documentation in `docs/content` for anything users see.
1. Run `make precommit` and `make test`.
1. Commit with a [Conventional Commits](https://www.conventionalcommits.org/) message, such as `feat(tui): add a filter` or `fix(runbatch): stop the whole process tree`, push, and open a pull request.

Keep pull requests focused on one change.
