# porch - A Portable Process Orchestration Framework

![tui](./images/tui-example.png)

**porch** is a sophisticated Go-based process orchestration framework designed for running and managing complex command workflows. It provides a flexible, YAML- or HCL-driven approach to define, compose, and execute command chains with advanced flow control, parallel processing, and comprehensive error handling.

It was designed to solve the problem of orchestrating complex command workflows in a portable and easy-to-use manner.
Its portability means that you can confidently run the same workflows locally, in CI/CD pipelines, or on any server without worrying about compatibility issues.

## ✨ Key Features

- **Serial & Parallel Execution**: Run commands sequentially or concurrently
- **YAML-Based Workflows**: Define workflows using simple, readable syntax
- **HCL Workflows**: Use variables, locals, functions and `dynamic` blocks in `*.porch.hcl` files
- **Working Directory Management**: Control execution context with per-command working directories
- **Comprehensive Error Handling**: Graceful signal handling, context propagation, skip controls
- **Real-time TUI**: Terminal user interface for live command progress monitoring
- **Extensible Architecture**: Plugin-based commands, custom commanders, provider system

## 📦 Installation

### Install from Go modules

```bash
go install github.com/matt-FFFFFF/porch@latest
```

### Build from source

```bash
git clone https://github.com/matt-FFFFFF/porch.git
cd porch
make build
```

## 🚀 Quick Start

Create a YAML file defining your command workflow:

```yaml
name: "Build and Test Workflow"
description: "Complete CI/CD pipeline example"
commands:
  - type: "shell"
    name: "Setup Environment"
    command_line: "echo 'Setting up build environment...'"

  - type: "parallel"
    name: "Quality Checks"
    commands:
      - type: "shell"
        name: "Run Tests"
        command_line: "go test ./..."

      - type: "shell"
        name: "Run Linter"
        command_line: "golangci-lint run"
```

Execute the workflow:

```bash
porch run -f workflow.yaml
```

## 📚 Documentation

For comprehensive documentation, including:
- Getting started guide and core concepts
- Path inheritance and working directory resolution
- Flow control (conditional execution, skip codes, error handling)
- Complete command type reference (shell, pwsh, service, serial, parallel, graph, foreachdirectory, copycwdtotemp)
- Output control (LOG_LEVEL, stdout/stderr, color configuration)
- Terminal User Interface (TUI) guide

Visit the full documentation site:

**🔗 [https://matt-FFFFFF.github.io/porch/](https://matt-FFFFFF.github.io/porch/)**

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## ✨ Features

### 🚀 **Command Orchestration**

- **Serial Execution**: Run commands sequentially with dependency management
- **Parallel Execution**: Execute independent commands concurrently for optimal performance
- **Nested Batches**: Compose complex workflows with serial and parallel command combinations
- **Shell Commands**: Execute any shell command with full environment control
- **Directory Iteration**: Execute commands across multiple directories with flexible traversal options

### 📋 **Flexible Configuration**

- **YAML-Based Workflows**: Define command chains using simple, readable YAML syntax
- **Working Directory Management**: Control execution context with per-command working directories
- **Environment Variables**: Set and inherit environment variables at any level
- **Conditional Execution**: Run commands based on success, failure, or specific exit codes
- **Command Groups**: Define reusable command sets that can be referenced by container commands

### 🛡️ **Robust Error Handling**

- **Graceful Signal Handling**: Proper SIGINT/SIGTERM handling with graceful shutdown
- **Context-Aware Execution**: Full context propagation for cancellation and timeouts
- **Comprehensive Results**: Detailed execution results with exit codes, stdout, and stderr
- **Error Aggregation**: Collect and report errors across complex command hierarchies
- **Skip Controls**: Configure commands to skip remaining tasks based on exit codes

### 🎨 **Beautiful Output**

- **TUI**: Real-time terminal user interface for live command progress monitoring
- **Tree Visualization**: Clear hierarchical display of command execution
- **Colorized Output**: Terminal-aware colored output for better readability
- **Structured Results**: JSON and pretty-printed result formatting
- **Progress Tracking**: Real-time execution status and progress indication

### 🔧 **Extensible Architecture**

- **Plugin-Based Commands**: Modular command registry for easy extension
- **Custom Commanders**: Implement your own command types via the Commander interface
- **Provider System**: Extensible item providers for dynamic command generation
- **Temporary Directory Support**: Isolated execution environments for testing and builds

## 📦 Installation

### Operating System Support

Porch currently supports the following operating systems:

- Linux
- macOS
- Windows (except passing data between commands through `PORCH_OUTPUT`, `PORCH_ENV` and `PORCH_PATH`, which needs macOS or Linux)

### Install from Go modules

```bash
go install github.com/matt-FFFFFF/porch@latest
```

### Build from source

```bash
git clone https://github.com/matt-FFFFFF/porch.git
cd porch
make build
```

### Development setup

See [DEVELOPER.md](DEVELOPER.md) for detailed instructions on setting up a development environment, running tests, and contributing to the project.

## 🚀 Quick Start

### Basic Workflow

Create a YAML file defining your command workflow:

```yaml
name: "Build and Test Workflow"
description: "Complete CI/CD pipeline example"
commands:
  - type: "shell"
    name: "Setup Environment"
    command_line: "echo 'Setting up build environment...'"

  - type: "parallel"
    name: "Quality Checks"
    commands:
      - type: "shell"
        name: "Run Tests"
        command_line: "go test ./..."

      - type: "shell"
        name: "Run Linter"
        command_line: "golangci-lint run"

      - type: "shell"
        name: "Security Scan"
        command_line: "gosec ./..."

  - type: "serial"
    name: "Build and Package"
    commands:
      - type: "shell"
        name: "Build Application"
        command_line: "go build -o app ."

      - type: "copycwdtotemp"
        name: "Copy to Temp"

      - type: "shell"
        name: "Create Archive"
        command_line: "tar -czf app.tar.gz app"
```

### Execute the workflow

```bash
porch run -f workflow.yaml
```

### View saved results

```bash
porch show results
```

## 📚 CLI Commands

porch provides a comprehensive CLI with the following commands:

### `porch run --file <workflow.yaml | config-dir | main.porch.hcl>`

Execute a workflow defined in a YAML file or an HCL configuration.

**Usage:**

```bash
# Execute workflow
porch run --file workflow.yaml

# Execute and save results
porch run --file workflow.yaml --out results

# Execute from a remote repository
porch run --file git:://github.com/yourusername/yourrepo/workflow.yaml --out results

# Execute multiple workflows (in series)
porch run --file workflow1.yaml --file workflow2.yaml --out results

# Save the results as JSON and write progress events while running
porch run --file workflow.yaml --out results.json --events events.jsonl

# Execute an HCL configuration (all *.porch.hcl files in the directory)
porch run --file ./ci --var environment=production
```

**Options:**

- `--output-success-details`, `--success`: Include successful results in the output
- `--no-output-stderr`, `--no-stderr`: Exclude stderr output in the results
- `--output-stdout`, `--stdout`: Include stdout output in the results
- `--out <file>`: Save the results; a name ending in `.json` saves JSON, anything else the binary format `porch show` reads
- `--events <file|fd|->`: Write JSON Lines progress events (`started`, `finished`, `skipped`, `run_finished`) to a file, an inherited file descriptor, or stdout (`-`, which replaces the results tree and sends logs to stderr) while the run is in progress
- `--var name=value`: Set an HCL variable (repeatable)
- `--var-file <file>`: Load HCL variables from a `.tfvars` or `.tfvars.json` file (repeatable)

**Description:**

Reads a YAML or HCL workflow definition, executes commands according to their type (serial, parallel, shell, etc.), handles signal interruption gracefully, and optionally saves execution results for later analysis.

**OpenTelemetry tracing:**

When `OTEL_EXPORTER_OTLP_ENDPOINT` (or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`) is set, `porch run` sends a trace of the run over OTLP/HTTP:

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 porch run -f workflow.yaml
```

- The trace has a root span, `porch run`, and one span per command and batch, nested as in the results tree. A command that is skipped gets a span with no duration.
- Span attributes: `porch.label`, `porch.path`, `porch.type`, `porch.status`, `porch.exit_code`, `porch.cwd`, and `porch.skip_reason` or `porch.error`. Failed and timed-out commands have the span status `Error`.
- If `TRACEPARENT` (and `TRACESTATE`) is set, the trace joins it, so a porch run can sit inside an outer trace.
- Each command and service gets `TRACEPARENT` set to its own span, so spans the command makes nest under it.
- The standard variables apply: `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_SERVICE_NAME` (default `porch`), `OTEL_RESOURCE_ATTRIBUTES`, `OTEL_TRACES_SAMPLER`, and so on. `OTEL_SDK_DISABLED=true` or `OTEL_TRACES_EXPORTER=none` turns tracing off.
- Only the `http/protobuf` protocol is supported. With `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`, porch logs a warning and sends no trace.
- porch waits at most 5 seconds at the end of the run to send the spans. A collector that can't be reached never changes the exit code.

### `porch plan --file <workflow.yaml | config-dir | main.porch.hcl>`

Show what `porch run` would do, without running anything: every command with its ID, the commands it waits for, its working directory, environment and command line, and whether its `if` lets it run. Values only known at run time show as *(known after apply)*.

**Usage:**

```bash
# Show the plan as a tree
porch plan --file workflow.yaml

# Save the plan, then run exactly that plan
porch plan --file ./ci --var environment=production --out plan.json
porch apply plan.json

# Print the plan file as JSON
porch plan --file workflow.yaml --json
```

**Options:** the configuration flags of `porch run` (`--file`, `--var`, `--var-file`, `--config-timeout`), and:

- `--out <file>`, `-o`: Write the plan to a file for `porch apply`. The values of masked variables are not written; `porch apply` reads them from the environment
- `--json`: Print the plan as JSON instead of a tree

### `porch apply <plan.json>`

Run a plan saved by `porch plan --out`. It takes the execution flags of `porch run` (`--tui`, `--out`, `--events`, `--fail-fast` and so on), but not `--file`, `--var` or `--var-file`. It refuses a plan that was changed after it was written, or that a different plan format version wrote.

### `porch validate --file <workflow.yaml | config-dir | main.porch.hcl>`

Check that a configuration is valid without running it: unknown fields, unknown command groups, dependency cycles, and unknown or duplicate command IDs. Exits 1 when it is not valid.

See [Plan and Apply](docs/content/basics/plan-apply.md) for details.

### `porch show <results>`

Display the results of a previous workflow execution.

**Usage:**

```bash
porch show results
porch show results --json   # print the results as JSON
```

**Options:**

- `--json`: Write the results as JSON instead of a tree
- `--output-success-details`, `--success`: Include successful results in the output
- `--no-output-stderr`, `--no-stderr`: Exclude stderr output in the results
- `--output-stdout`, `--stdout`: Include stdout output in the results

**Description:**

Displays saved execution results with pretty-printed tree visualization, colorized output with error highlighting, detailed execution metrics, and supports JSON export capability.

### `porch config [command]`

Get information about configuration format and available commands.

**Usage:**

```bash
porch config                   # List all available commands
porch config shell             # Show shell command schema and example
porch config serial --markdown # Show serial command docs in Markdown format
porch config shell --hcl       # Show an HCL example for the shell command
```

**Options:**

- `--markdown`, `--md`: Output the configuration example in Markdown format
- `--hcl`: Output the configuration example in HCL format

**Available Commands:**

- `porch config schema`: Output the complete JSON schema for configuration files

**Description:**

Provides comprehensive documentation for each command type, including YAML schema definitions, examples, and detailed descriptions of all available configuration options.

### `porch hcl console`

Load an HCL configuration and evaluate expressions interactively.

```bash
porch hcl console -d ./ci --var environment=staging
```

## 🧩 HCL Configuration

As an alternative to YAML, workflows can be written in HCL. Porch treats a `--file` value as HCL when it is a local directory or ends in `.porch.hcl`, and loads every `*.porch.hcl` file in that directory.

```hcl
variable "environment" {
  type    = string
  default = "development"
}

variable "packages" {
  type    = list(string)
  default = ["./cmd/...", "./internal/..."]
}

workflow "build" {
  name = "Build (${var.environment})"

  command {
    type         = "shell"
    name         = "Build"
    command_line = "go build ./..."
    env          = { APP_ENV = var.environment }
  }

  command {
    type = "parallel"
    name = "Tests"

    dynamic "command" {
      for_each = var.packages
      content {
        type         = "shell"
        name         = "go test ${command.value}"
        command_line = "go test ${command.value}"
      }
    }
  }

  command {
    type         = "shell"
    name         = "Optional step"
    command_line = "echo skipped"
    enabled      = false # disabled commands are left out entirely
  }
}
```

- Each `workflow` block becomes a serial batch; several workflows run in order of their labels.
- `command` blocks take the same attributes as YAML commands; nested commands are nested `command` blocks.
- Command groups are not supported in HCL; use locals and `dynamic` blocks instead.

See [`examples/hcl`](examples/hcl) for more.

## � Configuration Schema

### Root Configuration

Every porch workflow starts with a root configuration that defines the overall structure:

```yaml
name: "Workflow Name"                    # Required: Descriptive name for the workflow
description: "Workflow description"      # Optional: Description of what this workflow does
commands: []                             # Required: List of commands to execute
command_groups: []                       # Optional: Named groups of commands for reuse
```

### Command Groups

Command groups allow you to define reusable sets of commands that can be referenced by container commands:

```yaml
command_groups:
  - name: "test-group"
    description: "Common testing commands"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "go test ./..."
      - type: "shell"
        name: "Integration Tests"
        command_line: "go test -tags=integration ./..."
```

## 🛠️ Available Commands

porch supports seven built-in command types for different execution patterns:

### 1. Shell Commands (`shell`)

Execute any shell command with full environment control and configurable exit code handling.

**Required Attributes:**

- `type: "shell"`
- `name`: Descriptive name for the command
- `command_line`: The shell command to execute

**Optional Attributes:**

- `working_directory`: Directory to execute the command in
- `env`: Environment variables as key-value pairs
- `runs_on_condition`: When to run (`success`, `error`, `always`, `exit-codes`)
- `runs_on_exit_codes`: Specific exit codes that trigger execution (used with `runs_on_condition: exit-codes`)
- `success_exit_codes`: Exit codes that indicate success (defaults to `[0]`)
- `skip_exit_codes`: Exit codes that skip remaining commands in the current batch

**Using Redirection:**

Porch captures stdout and stderr automatically, and will by default display stderr in the results if the step fails or returns a skippable exit code. Therefore you can use redirection to capture output. E.g. to output to stderr, use `command_line: "your_command 1>&2"`.

```yaml
command_line: |
  if [ -z  "$FOO" ]; then
  echo "FOO is not set. Skipping" 1>&2
  exit 99
fi
skip_exit_codes: [99]
```

**Example:**

```yaml
- type: "shell"
  name: "Build Go Application"
  command_line: "go build -ldflags='-s -w' -o dist/app ."
  working_directory: "/path/to/project"
  env:
    CGO_ENABLED: "0"
    GOOS: "linux"
    GOARCH: "amd64"
  success_exit_codes: [0]
  skip_exit_codes: [2]
  runs_on_condition: "success"
```

### 2. PowerShell commands (`pwsh`)

Execute any PowerShell script with full environment control and configurable exit code handling.

**Required Attributes:**

- `type: "pwsh"`
- `name`: Descriptive name for the command
- `script`: Path to the PowerShell script file to execute. Mutually exclusive with `script_file`.
- `script_file`: Path to the PowerShell script file to execute. Mutually exclusive with `script`.

**Optional Attributes:**

- `working_directory`: Directory to execute the command in
- `env`: Environment variables as key-value pairs
- `runs_on_condition`: When to run (`success`, `error`, `always`, `exit-codes`)
- `runs_on_exit_codes`: Specific exit codes that trigger execution (used with `runs_on_condition: exit-codes`)
- `success_exit_codes`: Exit codes that indicate success (defaults to `[0]`)
- `skip_exit_codes`: Exit codes that skip remaining commands in the current batch

**Example:**

```yaml
- type: "pwsh"
  name: "Run PowerShell Script"
  script: |
    Write-Host "Starting PowerShell script..."
    # Your PowerShell commands here
    Write-Host "PowerShell script completed."
  working_directory: "/path/to/project"
  env:
    VAR1: "value1"
    VAR2: "value2"
  success_exit_codes: [0]
  skip_exit_codes: [2]
  runs_on_condition: "success"
```

### 3. Serial Commands (`serial`)

Execute commands sequentially where order matters. Each command waits for the previous one to complete before starting.

**Required Attributes:**

- `type: "serial"`
- `name`: Descriptive name for the command batch

**Optional Attributes:**

- `working_directory`: Directory to execute commands in
- `env`: Environment variables inherited by all child commands
- `runs_on_condition`: When to run (`success`, `error`, `always`, `exit-codes`)
- `runs_on_exit_codes`: Specific exit codes that trigger execution
- `commands`: List of commands to execute sequentially (either this or `command_group`)
- `command_group`: Reference to a named command group (either this or `commands`)

**Example:**

```yaml
- type: "serial"
  name: "Setup and Build"
  working_directory: "/project"
  env:
    BUILD_MODE: "production"
  commands:
    - type: "shell"
      name: "Install Dependencies"
      command_line: "npm install"
    - type: "shell"
      name: "Build"
      command_line: "npm run build"
    - type: "shell"
      name: "Test"
      command_line: "npm test"
```

### 4. Parallel Commands (`parallel`)

Execute independent commands concurrently for optimal performance. All commands start simultaneously.

**Required Attributes:**

- `type: "parallel"`
- `name`: Descriptive name for the command batch

**Optional Attributes:**

- `working_directory`: Directory to execute commands in
- `env`: Environment variables inherited by all child commands
- `runs_on_condition`: When to run (`success`, `error`, `always`, `exit-codes`)
- `runs_on_exit_codes`: Specific exit codes that trigger execution
- `commands`: List of commands to execute in parallel (either this or `command_group`)
- `command_group`: Reference to a named command group (either this or `commands`)

**Example:**

```yaml
- type: "parallel"
  name: "Quality Assurance"
  commands:
    - type: "shell"
      name: "Unit Tests"
      command_line: "go test -race ./..."
    - type: "shell"
      name: "Linting"
      command_line: "golangci-lint run --timeout=5m"
    - type: "shell"
      name: "Security Scan"
      command_line: "gosec -quiet ./..."
    - type: "shell"
      name: "Vulnerability Check"
      command_line: "govulncheck ./..."
```

### 5. Graph Commands (`graph`)

Run commands as a dependency graph. Each command starts as soon as the sibling commands named in its `depends_on` have finished, so independent work overlaps.

**Required Attributes:**

- `type: "graph"`
- `name`: Descriptive name for the command batch

**Optional Attributes:**

- The same as `parallel`: `working_directory`, `env`, `runs_on_condition`, `runs_on_exit_codes`, `commands` or `command_group`, `max_parallel`, `fail_fast` and `timeout`
- On each child: `id`, and `depends_on` listing sibling ids

A child's `runs_on_condition` is checked against the combined result of its dependencies, so by default a command is skipped when a dependency fails. Duplicate ids, unknown ids and cycles are reported when the configuration is loaded.

**Example:** B needs A, C needs A and X, and X is independent and slow. X runs alongside A, B starts as soon as A is done, and C waits for both.

```yaml
- type: "graph"
  name: "Build graph"
  commands:
    - { type: "shell", name: "A", id: "a", command_line: "make a" }
    - { type: "shell", name: "X", id: "x", command_line: "make x" }
    - { type: "shell", name: "B", depends_on: ["a"], command_line: "make b" }
    - { type: "shell", name: "C", depends_on: ["a", "x"], command_line: "make c" }
```

### 6. ForEach Directory Commands (`foreachdirectory`)

Execute commands in each directory found by traversing the filesystem. Useful for monorepos or multi-module projects.
For each command, an environment variable called `ITEM` is set to the path of the current directory being processed.

**Required Attributes:**

- `type: "foreachdirectory"`
- `name`: Descriptive name for the command
- `mode`: Execution mode (`parallel` or `serial`)
- `depth`: Directory traversal depth (0 for unlimited, 1 for immediate children only)
- `include_hidden`: Whether to include hidden directories (`true` or `false`)
- `working_directory_strategy`: How to set working directory (`none`, `item_relative`)

**Optional Attributes:**

- `working_directory`: Base directory to start traversal from
- `env`: Environment variables inherited by all child commands
- `runs_on_condition`: When to run (`success`, `error`, `always`, `exit-codes`)
- `runs_on_exit_codes`: Specific exit codes that trigger execution
- `commands`: List of commands to execute in each directory (either this or `command_group`)
- `command_group`: Reference to a named command group (either this or `commands`)

**Working Directory Strategies:**

- `none`: Don't change working directory for child commands
- `item_relative`: Set working directory relative to the current directory

**Example:**

```yaml
- type: "foreachdirectory"
  name: "Test All Modules"
  working_directory: "./modules"
  mode: "parallel"
  depth: 1
  include_hidden: false
  working_directory_strategy: "item_relative"
  commands:
    - type: "shell"
      name: "Run Module Tests"
      command_line: "go test ./..."
    - type: "shell"
      name: "Check Module"
      command_line: "go mod verify"
```

### 7. Copy Current Working Directory to Temp (`copycwdtotemp`)

A specialized command for working in temporary directories. Copies the current working directory to a temporary location for isolated execution.

**Required Attributes:**

- `type: "copycwdtotemp"`
- `name`: Descriptive name for the command

**Optional Attributes:**

- `working_directory`: Directory to copy (defaults to current working directory)
- `env`: Environment variables
- `runs_on_condition`: When to run (`success`, `error`, `always`, `exit-codes`)
- `runs_on_exit_codes`: Specific exit codes that trigger execution

**Example:**

```yaml
- type: "copycwdtotemp"
  name: "Create Isolated Environment"
  working_directory: "."
```

This command is particularly useful for:

- Testing builds without affecting the source directory
- Creating clean environments for packaging
- Isolating potentially destructive operations

### 8. Service Commands (`service`)

Start a long-running process, such as `dockerd` or a mock server, that later steps need. Porch runs the `ready` check until it exits 0 (or one of `ready.success_exit_codes`), retrying every `interval` for up to `timeout`, then continues. The service keeps running until its enclosing batch, or the whole run, ends; porch then stops it with SIGTERM, then SIGKILL after the grace period. A service that exits early or never becomes ready fails. Services are supported on macOS and Linux.

```yaml
- type: "service"
  name: "Docker daemon"
  command_line: "dockerd"
  ready:
    command_line: "docker info"
    interval: "250ms"
    timeout: "60s"
```

See [Service Command](https://matt-ffffff.github.io/porch/commands/service/) for details.

## ⚙️ Common Configuration Options

### Conditional Execution

All commands support conditional execution based on the results of previous commands:

```yaml
- type: "shell"
  name: "Cleanup on Error"
  command_line: "rm -rf temp_files"
  runs_on_condition: "error"           # Only run if previous commands failed

- type: "shell"
  name: "Deploy on Success"
  command_line: "./deploy.sh"
  runs_on_condition: "success"         # Only run if previous commands succeeded

- type: "shell"
  name: "Always Cleanup"
  command_line: "cleanup.sh"
  runs_on_condition: "always"          # Always run regardless of previous results

- type: "shell"
  name: "Run on Specific Exit Codes"
  command_line: "handle_warning.sh"
  runs_on_condition: "exit-codes"
  runs_on_exit_codes: [1, 2]           # Only run if previous command exited with code 1 or 2

- type: "shell"
  name: "Go tests"
  if: "exists('go.mod') && env.SKIP_TESTS != 'true'"   # Skipped, with the reason, when false
  command_line: "go test ./..."

- type: "shell"
  name: "Collect logs"
  if: "failure()"                      # Runs if any command in the whole run has failed
  command_line: "./collect-logs.sh"
```

`if` expressions can read `env.NAME`, `commands.<id>.outputs.<name>`, `exists('path')` and the run status functions `success()`, `failure()`, `cancelled()` and `always()`. An `if` that calls a status function replaces `runs_on_condition`. A command that exits with code 78 is skipped without skipping the rest of its batch.

### Passing Data Between Commands

On macOS and Linux, a command can append to `$PORCH_OUTPUT`, `$PORCH_ENV` and `$PORCH_PATH`, as with `GITHUB_OUTPUT`, `GITHUB_ENV` and `GITHUB_PATH`. The commands that run after it (later in a serial batch, or dependents in a graph, but never parallel siblings) see the values:

```yaml
- type: "shell"
  name: "Version"
  id: "version"
  command_line: echo "version=$(git describe --tags)" >> "$PORCH_OUTPUT"

- type: "shell"
  name: "Tag"
  env:
    VERSION: "${{ commands.version.outputs.version }}"   # placeholders are expanded in env values only
  command_line: docker tag app:latest "app:$VERSION"
```

The variables name pipes, not files: they can only be appended to and nothing is written to disk. See the [data flow documentation](https://matt-ffffff.github.io/porch/basics/data-flow/) for the format, limits and PowerShell notes.

### Dependencies (`id` and `depends_on`)

Inside a `graph` command, and on the top-level commands of a configuration or HCL workflow, a command can wait for specific siblings instead of the one before it:

```yaml
name: "Jobs"
commands:
  - { type: "serial", name: "Lint", id: "lint", commands: [...] }
  - { type: "serial", name: "Build", id: "build", commands: [...] }
  - { type: "serial", name: "Release", depends_on: ["lint", "build"], commands: [...] }
```

When no top-level command uses `depends_on`, the top level runs in order as before. When any does, it runs as a graph: Lint and Build start together, and Release starts once both are done.

### Environment Variables

Environment variables can be set at any level and are inherited by child commands:

```yaml
env:
  GLOBAL_VAR: "global_value"
commands:
  - type: "serial"
    name: "Build Process"
    env:
      BUILD_TYPE: "release"
    commands:
      - type: "shell"
        name: "Compile"
        command_line: "make build"
        env:
          OPTIMIZATION: "O3"              # This command sees GLOBAL_VAR, BUILD_TYPE, and OPTIMIZATION
```

### Working Directory Management

Control execution context with flexible working directory options:

```yaml
- type: "shell"
  name: "Build in Subdirectory"
  command_line: "make build"
  working_directory: "./subproject"      # Relative to current directory

- type: "serial"
  name: "Build Multiple Projects"
  working_directory: "/absolute/path"    # Absolute path
  commands:
    - type: "shell"
      name: "Build Project A"
      command_line: "make -C project-a"
    - type: "shell"
      name: "Build Project B"
      command_line: "make -C project-b"
```

## 🏗️ Advanced Examples

### Complete CI/CD Pipeline

```yaml
name: "Complete CI/CD Pipeline"
description: "Full build, test, and deployment workflow"
commands:
  # Environment setup
  - type: "serial"
    name: "Environment Setup"
    commands:
      - type: "shell"
        name: "Check Go Version"
        command_line: "go version"
      - type: "shell"
        name: "Install Dependencies"
        command_line: "go mod download"

  # Quality assurance (parallel)
  - type: "parallel"
    name: "Quality Assurance"
    commands:
      - type: "shell"
        name: "Unit Tests"
        command_line: "go test -race -coverprofile=coverage.out ./..."
      - type: "shell"
        name: "Linting"
        command_line: "golangci-lint run --timeout=5m"
      - type: "shell"
        name: "Security Scan"
        command_line: "gosec -quiet ./..."
      - type: "shell"
        name: "Vulnerability Check"
        command_line: "govulncheck ./..."

  # Build process
  - type: "serial"
    name: "Build Process"
    runs_on_condition: "success"
    commands:
      - type: "shell"
        name: "Build for Linux"
        command_line: "go build -o dist/app-linux ."
        env:
          GOOS: "linux"
          GOARCH: "amd64"
          CGO_ENABLED: "0"
      - type: "shell"
        name: "Build for macOS"
        command_line: "go build -o dist/app-macos ."
        env:
          GOOS: "darwin"
          GOARCH: "amd64"
          CGO_ENABLED: "0"
      - type: "shell"
        name: "Build for Windows"
        command_line: "go build -o dist/app-windows.exe ."
        env:
          GOOS: "windows"
          GOARCH: "amd64"
          CGO_ENABLED: "0"

  # Deployment (only on success)
  - type: "shell"
    name: "Deploy to Staging"
    command_line: "./scripts/deploy.sh staging"
    runs_on_condition: "success"
```

### Monorepo Testing with ForEach Directory

```yaml
name: "Monorepo Testing"
description: "Test all modules in a monorepo structure"
commands:
  - type: "foreachdirectory"
    name: "Test All Modules"
    working_directory: "./modules"
    mode: "parallel"
    depth: 1
    include_hidden: false
    working_directory_strategy: "item_relative"
    commands:
      - type: "shell"
        name: "Check for Tests"
        command_line: |
          if [ ! -d ./tests ]; then
            echo "No tests found in $(pwd)"
            exit 99
          fi
        skip_exit_codes: [99]
      - type: "shell"
        name: "Install Dependencies"
        command_line: "npm install"
      - type: "shell"
        name: "Run Tests"
        command_line: "npm test"
      - type: "shell"
        name: "Build Module"
        command_line: "npm run build"
```

### Isolated Testing Environment

```yaml
name: "Isolated Testing"
description: "Run tests in isolated temporary directory"
commands:
  - type: "serial"
    name: "Isolated Test Workflow"
    commands:
      - type: "copycwdtotemp"
        name: "Copy to Temp Directory"
      - type: "shell"
        name: "Modify Files Safely"
        command_line: "echo 'test content' > test.txt"
      - type: "shell"
        name: "Run Tests"
        command_line: "go test ./..."
      - type: "shell"
        name: "Generate Report"
        command_line: "go test -json ./... > test-results.json"
```

### Command Groups Example

```yaml
name: "Command Groups Demo"
description: "Example showing reusable command groups"

command_groups:
  - name: "quality-checks"
    description: "Standard quality assurance commands"
    commands:
      - type: "shell"
        name: "Run Tests"
        command_line: "go test ./..."
      - type: "shell"
        name: "Run Linter"
        command_line: "golangci-lint run"
      - type: "shell"
        name: "Security Scan"
        command_line: "gosec ./..."

  - name: "build-commands"
    description: "Standard build commands"
    commands:
      - type: "shell"
        name: "Build"
        command_line: "go build -o app ."
      - type: "shell"
        name: "Package"
        command_line: "tar -czf app.tar.gz app"

commands:
  - type: "parallel"
    name: "Quality Checks"
    command_group: "quality-checks"

  - type: "serial"
    name: "Build Process"
    runs_on_condition: "success"
    command_group: "build-commands"
```

### Conditional Execution Patterns

```yaml
name: "Conditional Execution Demo"
description: "Examples of conditional command execution"
commands:
  - type: "shell"
    name: "Primary Task"
    command_line: "make build"

  - type: "shell"
    name: "Success Handler"
    command_line: "echo 'Build succeeded, deploying...'"
    runs_on_condition: "success"

  - type: "shell"
    name: "Error Handler"
    command_line: "echo 'Build failed, cleaning up...'"
    runs_on_condition: "error"

  - type: "shell"
    name: "Warning Handler"
    command_line: "echo 'Build completed with warnings'"
    runs_on_condition: "exit-codes"
    runs_on_exit_codes: [1, 2]

  - type: "shell"
    name: "Always Cleanup"
    command_line: "rm -rf temp/"
    runs_on_condition: "always"
```

## 🎨 Output and Results

### Pretty-Printed Output

porch automatically generates beautiful tree-structured output showing the execution hierarchy:

```text
✓ Build and Test Workflow
  ✓ Setup Environment (0ms)
  ✓ Quality Checks (2.1s)
    ✓ Run Tests (1.8s)
    ✓ Run Linter (1.2s)
    ✗ Security Scan (0.5s) - exit code 1
      stderr: gosec: 1 issue found
  ✓ Build Process (1.5s)
    ✓ Build for Linux (0.8s)
    ✓ Build for macOS (0.7s)
```

## 🚦 Signal Handling

porch provides sophisticated signal handling for graceful shutdown:

**First Signal (SIGINT/SIGTERM)**: Initiates graceful shutdown

- Running commands receive the signal for cleanup
- No new commands are started
- Context remains active for cleanup operations

**Second Signal**: Forces immediate termination

- Context is cancelled
- All running processes are killed
- Execution stops immediately

This allows for proper cleanup and prevents data corruption during interruption.

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## 🙏 Acknowledgments

- Built with [Go](https://golang.org/) and the amazing Go ecosystem
- CLI powered by [urfave/cli](https://github.com/urfave/cli)
- YAML parsing with [goccy/go-yaml](https://github.com/goccy/go-yaml)
- Beautiful JSON output with [TylerBrock/colorjson](https://github.com/TylerBrock/colorjson)

---

**porch** - Making process orchestration simple, powerful, and beautiful. 🏠
