// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Azure/golden"
	"github.com/hashicorp/go-getter/v2"
	"github.com/matt-FFFFFF/porch"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/eventstore"
	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/matt-FFFFFF/porch/internal/telemetry"
	"github.com/matt-FFFFFF/porch/internal/tui"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

const (
	fileFlag                    = "file"
	outFlag                     = "out"
	noOutputStdErrFlag          = "no-output-stderr"
	outputStdOutFlag            = "output-stdout"
	outputSuccessDetailsFlag    = "output-success-details"
	parallelismFlag             = "parallelism"
	tuiFlag                     = "tui"
	noTUIFlag                   = "no-tui"
	configTimeoutFlag           = "config-timeout"
	configTimeoutSecondsDefault = 30
	cliExitStr                  = ""
	showDetailsFlag             = "show-details"
	varFlag                     = "var"
	varFileFlag                 = "var-file"
	hclConfigFileSuffix         = ".porch.hcl"
	commandTimeoutFlag          = "command-timeout"
	killGracePeriodFlag         = "kill-grace-period"
	failFastFlag                = "fail-fast"
	maxProcessesFlag            = "max-processes"
	logDirFlag                  = "log-dir"
	logTailSizeFlag             = "log-tail-size"
	maskEnvFlag                 = "mask-env"
	eventsFlag                  = "events"
	eventsOutputFlag            = "events-output"
	eventsDrainTimeout          = 30 * time.Second
	jsonExt                     = ".json"
)

var (
	// ErrGetConfigFile is returned when the file cannot be read.
	ErrGetConfigFile = fmt.Errorf("failed to get config file")
	// ErrBuildConfig is returned when the configuration cannot be built from the YAML or HCL source.
	ErrBuildConfig = fmt.Errorf("failed to build config")
	// ErrUndeclaredVariable is returned when a --var names a variable that no HCL configuration declares.
	ErrUndeclaredVariable = errors.New("a variable was assigned on the command line, but no HCL configuration declares it")
)

// RunCmd is the command that runs a batch of commands defined in a YAML or HCL configuration.
var RunCmd = NewRunCmd()

// NewRunCmd returns a new instance of the run command. Each instance has its own flags,
// so it can be run more than once (e.g. in tests).
func NewRunCmd() *cli.Command {
	return &cli.Command{
		Name:  "run",
		Usage: "Run commands defined in a YAML file or HCL (*.porch.hcl) configuration",
		Description: `Run a command or batch of commands defined in a YAML file or an HCL configuration.

YAML: pass the path or URL of a YAML file.

HCL: pass a local directory, or the path or URL of a *.porch.hcl file. Every *.porch.hcl
file in that directory is loaded as one configuration. Each workflow block becomes a
serial batch (or a graph, when one of its commands uses depends_on); multiple workflows
run in order of their labels. Use --var and --var-file
to set HCL variables.

Config file URLs use Hashicorp's go-getter syntax, which allows for fetching files from various sources.
See https://github.com/hashicorp/go-getter.

To save the results to a file, use --out. A file name ending in .json gets the results as JSON;
any other name gets porch's binary format, which "porch show" reads.

To follow a run from another process, use --events with a file path or an open file descriptor
number. porch writes one JSON object per line as commands start, finish and are skipped, and a
final "run_finished" line. With --events -, the events go to stdout instead of the results tree,
and log messages go to stderr. Add --events-output to include the commands' output as "output"
events, as it is written.

To send an OpenTelemetry trace of the run, set OTEL_EXPORTER_OTLP_ENDPOINT (or
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT) and the other standard OTEL_* variables. porch sends one span per
command and batch over OTLP/HTTP, joins the trace in TRACEPARENT if it is set, and sets TRACEPARENT
for each command so the command's own spans nest under it.
`,
		Arguments: []cli.Argument{},
		Flags:     slices.Concat(ConfigFlags(), ExecutionFlags()),
		Action:    actionFunc,
	}
}

// ConfigFlags returns the flags that choose and configure the configuration sources: -f, --config-timeout,
// --var and --var-file. porch run and porch plan take them; porch apply does not, as the plan is made.
func ConfigFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringSliceFlag{
			Name:    fileFlag,
			Aliases: []string{"f"},
			Usage: "Specify the URL of the YAML configuration file, or the directory or *.porch.hcl file of an " +
				"HCL configuration, to run. " +
				"Supports Hashicorp's go-getter syntax for fetching files from various sources. " +
				"Specify multiple times to run multiple files.",
			OnlyOnce: false,
		},
		&cli.IntFlag{
			Name:    configTimeoutFlag,
			Aliases: []string{"timeout"},
			Usage: "Set the maximum time in seconds to wait for configuration building. " +
				"Defaults to 30 seconds.",
			Value: configTimeoutSecondsDefault,
		},
		&cli.StringSliceFlag{
			Name:  varFlag,
			Usage: "Set an HCL variable, in the form name=value. Specify multiple times to set multiple variables.",
		},
		&cli.StringSliceFlag{
			Name:      varFileFlag,
			Usage:     "Load HCL variable values from a .tfvars or .tfvars.json file. Specify multiple times as needed.",
			TakesFile: true,
		},
	}
}

// ExecutionFlags returns the flags that control how a plan runs and how its results are shown.
// porch run and porch apply take them.
func ExecutionFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name: outFlag,
			Usage: "Save the results to this file. A name ending in .json saves JSON; any other name " +
				"saves the binary format that 'porch show' reads",
			TakesFile: true,
			Value:     "",
			OnlyOnce:  true,
		},
		&cli.BoolFlag{
			Name:        outputSuccessDetailsFlag,
			Aliases:     []string{"success"},
			Usage:       "Include successful results in the output",
			TakesFile:   false,
			DefaultText: "false",
			Value:       false,
			OnlyOnce:    true,
		},
		&cli.BoolFlag{
			Name:        noOutputStdErrFlag,
			Aliases:     []string{"no-stderr"},
			Usage:       "Exclude stderr output in the results",
			Value:       false,
			DefaultText: "false",
			TakesFile:   false,
			OnlyOnce:    true,
		},
		&cli.BoolFlag{
			Name:        outputStdOutFlag,
			Aliases:     []string{"stdout"},
			Usage:       "Include stdout output in the results",
			TakesFile:   false,
			DefaultText: "false",
			Value:       false,
			OnlyOnce:    true,
		},
		&cli.IntFlag{
			Name:    parallelismFlag,
			Aliases: []string{"p"},
			Usage: "Set the number of OS threads porch's Go runtime uses (GOMAXPROCS). " +
				"Defaults to the number of CPU cores available. " +
				"This does not limit how many commands run at once; use --max-processes for that.",
			Value: 0,
		},
		&cli.DurationFlag{
			Name: commandTimeoutFlag,
			Usage: "Default timeout for each command that does not set its own 'timeout', as a Go duration " +
				"(e.g. 30m). When it expires the command is sent SIGTERM, then SIGKILL after the grace period. " +
				"Defaults to no timeout.",
			OnlyOnce: true,
		},
		&cli.DurationFlag{
			Name: killGracePeriodFlag,
			Usage: "Time to wait after sending SIGTERM to a command that is being stopped " +
				"(timeout or fail-fast) before sending SIGKILL.",
			Value:    runbatch.DefaultKillGracePeriod,
			OnlyOnce: true,
		},
		&cli.BoolFlag{
			Name: failFastFlag,
			Usage: "When a command in a parallel or graph batch fails, cancel the other commands in that batch. " +
				"A batch's own 'fail_fast' setting takes precedence.",
			Value:       false,
			DefaultText: "false",
			OnlyOnce:    true,
		},
		&cli.IntFlag{
			Name:     maxProcessesFlag,
			Usage:    "Maximum number of command processes to run at once across the whole run. 0 means no limit.",
			Value:    0,
			OnlyOnce: true,
		},
		&cli.StringFlag{
			Name: logDirFlag,
			Usage: "Write each command's full stdout and stderr to <dir>/<label path>.log. " +
				"The results then keep only the last --log-tail-size bytes of each stream.",
			TakesFile: true,
			OnlyOnce:  true,
		},
		&cli.IntFlag{
			Name: logTailSizeFlag,
			Usage: "Bytes of each output stream kept in the results when the full output is written to a log file " +
				"(--log-dir or output_file).",
			Value:    runbatch.DefaultLogTailSize,
			OnlyOnce: true,
		},
		&cli.StringSliceFlag{
			Name: maskEnvFlag,
			Usage: "Names of environment variables whose values are replaced with *** in all output: results, " +
				"the TUI and log files. Separate names with commas or specify multiple times.",
		},
		&cli.StringFlag{
			Name: eventsFlag,
			Usage: "Write progress events as JSON Lines while the run is in progress, to this file, " +
				"to this open file descriptor if the value is a number, or to stdout if the value is - " +
				"(the results tree is then not shown and logs go to stderr)",
			TakesFile: true,
			OnlyOnce:  true,
		},
		&cli.BoolFlag{
			Name: eventsOutputFlag,
			Usage: "With --events, also write the output of each command as \"output\" events while it runs " +
				"(masked, ANSI sequences kept)",
			OnlyOnce: true,
		},
		&cli.BoolFlag{
			Name:    tuiFlag,
			Aliases: []string{"t", "interactive"},
			Usage: "Show the run in the interactive terminal user interface (TUI). Without --tui or --no-tui, " +
				"the TUI is shown when stdout is a terminal and the CI environment variable is not set",
			Value:       false,
			DefaultText: "auto",
			TakesFile:   false,
			OnlyOnce:    true,
		},
		&cli.BoolFlag{
			Name:     noTUIFlag,
			Usage:    "Never show the TUI, even when stdout is a terminal",
			OnlyOnce: true,
		},
		&cli.BoolFlag{
			Name:        showDetailsFlag,
			Aliases:     []string{"details"},
			Usage:       "Include the types and working directory in the output",
			Value:       false,
			DefaultText: "false",
			TakesFile:   false,
			OnlyOnce:    true,
		},
	}
}

// execution holds what the execution flags set up before a plan runs.
type execution struct {
	runOpts      runbatch.RunOptions
	eventsTarget string
	eventsOpts   []progress.JSONLOption
	toStdout     bool
}

func actionFunc(ctx context.Context, cmd *cli.Command) error {
	ex, err := startExecution(ctx, cmd)
	if err != nil {
		return err
	}

	p, cleanup, err := CompileSources(ctx, cmd)
	defer cleanup()

	if err != nil {
		return err
	}

	return execute(ctx, cmd, ex, p)
}

// Apply runs the plan that load returns with the execution flags of cmd, as porch apply does.
// The execution flags are set up first, so that with --events - an error from load is logged to
// stderr too. An error from load is logged and returned as a cli exit error.
func Apply(ctx context.Context, cmd *cli.Command, load func() (*plan.Plan, error)) error {
	ex, err := startExecution(ctx, cmd)
	if err != nil {
		return err
	}

	p, err := load()
	if err != nil {
		ctxlog.Logger(ctx).With("command", cmd.Name).Error(err.Error())
		return cli.Exit(cliExitStr, 1)
	}

	return execute(ctx, cmd, ex, p)
}

// startExecution checks the execution flags and sets up logging for them. It runs before anything
// is logged, so that with --events - every log line goes to stderr.
func startExecution(ctx context.Context, cmd *cli.Command) (execution, error) {
	logger := ctxlog.Logger(ctx).With("command", cmd.Name)

	// With the events on stdout, send logs to stderr before anything is logged.
	eventsTarget := cmd.String(eventsFlag)
	toStdout := eventsTarget != "" && eventsToStdout(eventsTarget)

	var eventsOpts []progress.JSONLOption

	if cmd.Bool(eventsOutputFlag) {
		if eventsTarget == "" {
			logger.Error(fmt.Sprintf("--%s needs --%s", eventsOutputFlag, eventsFlag))
			return execution{}, cli.Exit(cliExitStr, 1)
		}

		eventsOpts = append(eventsOpts, progress.WithOutput())
	}

	if cmd.IsSet(tuiFlag) && cmd.Bool(tuiFlag) && cmd.Bool(noTUIFlag) {
		logger.Error(fmt.Sprintf("--%s cannot be used with --%s", tuiFlag, noTUIFlag))
		return execution{}, cli.Exit(cliExitStr, 1)
	}

	if toStdout {
		if cmd.Bool(tuiFlag) {
			logger.Error(fmt.Sprintf("--%s %s cannot be used with --%s, which uses stdout", eventsFlag, eventsTarget, tuiFlag))
			return execution{}, cli.Exit(cliExitStr, 1)
		}

		// Logs, including any logged after this command returns, go to stderr.
		errW := cmd.Root().ErrWriter
		if errW == nil {
			errW = os.Stderr
		}

		ctxlog.SetOutput(errW)
	}

	logger.Debug("Running " + cmd.Name + " command")

	if cmd.Int(parallelismFlag) > 0 {
		runtime.GOMAXPROCS(cmd.Int(parallelismFlag))
	}

	runOpts, err := runOptionsFromFlags(cmd)
	if err != nil {
		logger.Error(err.Error())
		return execution{}, cli.Exit(cliExitStr, 1)
	}

	return execution{runOpts: runOpts, eventsTarget: eventsTarget, eventsOpts: eventsOpts, toStdout: toStdout}, nil
}

// CompileSources compiles the configuration sources named by the -f flags of cmd into one plan,
// with the --var and --var-file flags. Errors are logged and returned as cli exit errors.
// The returned cleanup removes downloaded configurations, and must be called once the plan has run.
func CompileSources(ctx context.Context, cmd *cli.Command) (*plan.Plan, func(), error) {
	logger := ctxlog.Logger(ctx).With("command", cmd.Name)

	var cleanups []func()

	cleanup := func() {
		for _, c := range cleanups {
			c()
		}
	}

	url := cmd.StringSlice(fileFlag)

	if len(url) == 0 {
		logger.Error("Please specify at least one URL for the configuration file using the --file or -f flag.")
		return nil, cleanup, cli.Exit(nil, 1)
	}

	factory := ctx.Value(commands.FactoryContextKey{}).(commands.CommanderFactory)

	// Create a timeout context for configuration building
	configCtx, configCancel := context.WithTimeout(ctx, time.Duration(cmd.Int(configTimeoutFlag))*time.Second)
	defer configCancel()

	hclVars, err := hclVarsFromFlags(cmd)
	if err != nil {
		logger.Error(err.Error())
		return nil, cleanup, cli.Exit(cliExitStr, 1)
	}

	plans := make([]*plan.Plan, 0, len(url))
	usedHCL := false

	// With several HCL configurations, each --var is shared by all of them, but a configuration
	// usually declares only some of the variables. Ignore unknown variables per configuration and
	// check afterwards that every --var is declared by at least one of them.
	hclOpts := config.HCLBuildOptions{IgnoreUnknownVariables: countHCL(url) > 1}
	declaredVars := make(map[string]struct{})

	for i, u := range url {
		if u == "" {
			logger.Error(fmt.Sprintf("The URL at index %d is empty. Please provide a valid URL.", i))
			return nil, cleanup, cli.Exit(cliExitStr, 1)
		}

		p, c, err := compileSource(ctx, configCtx, factory, u, hclVars, hclOpts, declaredVars)
		if c != nil {
			cleanups = append(cleanups, c)
		}

		if err != nil {
			logger.Error(err.Error())
			return nil, cleanup, cli.Exit(cliExitStr, 1)
		}

		usedHCL = usedHCL || isHCL(u)

		plans = append(plans, p)
	}

	if !usedHCL && len(hclVars) > 0 {
		logger.Warn("--var and --var-file only apply to HCL configurations and were ignored.")
	}

	if hclOpts.IgnoreUnknownVariables {
		if err := checkVarsDeclared(cmd.StringSlice(varFlag), declaredVars); err != nil {
			logger.Error(err.Error())
			return nil, cleanup, cli.Exit(cliExitStr, 1)
		}
	}

	if len(plans) == 0 {
		logger.Error("No runnable commands found in the provided configuration files.")
		return nil, cleanup, cli.Exit(nil, 1)
	}

	p, err := config.Combine(plans...)
	if err != nil {
		logger.Error(err.Error())
		return nil, cleanup, cli.Exit(cliExitStr, 1)
	}

	p.PorchVersion = porch.Version

	return p, cleanup, nil
}

// execute builds the runnables of a plan and runs them, as the execution flags of cmd say.
func execute(ctx context.Context, cmd *cli.Command, ex execution, p *plan.Plan) error {
	logger := ctxlog.Logger(ctx).With("command", cmd.Name)
	runOpts, eventsTarget, toStdout := ex.runOpts, ex.eventsTarget, ex.toStdout

	runOpts.MaskEnv = append(runOpts.MaskEnv, p.MaskEnv...)
	slices.Sort(runOpts.MaskEnv)
	runOpts.MaskEnv = slices.Compact(runOpts.MaskEnv)

	// --mask-env can mask more than the configuration does; IDs are not masked in events.
	if err := p.CheckIDs(runOpts.MaskEnv); err != nil {
		logger.Error(err.Error())
		return cli.Exit(cliExitStr, 1)
	}

	// The run's masks: the store masks events with them, the log output is masked as it is written,
	// and the results are masked before they are shown.
	masks := outputpipe.NewMaskRegistry()
	runOpts.Masks = masks

	// Register the masked values now, porch's own and those the configuration sets, so labels and
	// working directories that contain them are masked from the start, even in build errors and in
	// events about commands that never run.
	for _, name := range runOpts.MaskEnv {
		masks.Add(os.Getenv(name))
	}

	for _, n := range p.Nodes {
		// Values with placeholders are only known when the command runs, which registers them then;
		// their literal parts are registered now.
		for _, v := range n.MaskedValues(runOpts.MaskEnv) {
			masks.Add(v)
		}
	}

	// Mask log lines when they are written, so values registered later (::add-mask::) apply too.
	logMask := outputpipe.NewMasker(masks, writerOnly{ctxlog.Output()})
	prevLogOutput := ctxlog.SetOutput(logMask)

	defer func() {
		ctxlog.SetOutput(prevLogOutput)

		_ = logMask.Close()
	}()

	// Mask log messages and attributes before they are formatted, too: formatting (JSON in debug
	// mode) can escape a value so that the masking of the written bytes no longer matches it.
	ctx = ctxlog.WithMask(ctx, masks.Mask)
	logger = ctxlog.Logger(ctx).With("command", cmd.Name)

	factory := ctx.Value(commands.FactoryContextKey{}).(commands.CommanderFactory)

	topRunnable, err := commands.FromPlan(ctx, p, factory)
	if err != nil {
		logger.Error(fmt.Errorf("%w: %w", ErrBuildConfig, err).Error())
		return cli.Exit(cliExitStr, 1)
	}

	ctx = runbatch.WithRunOptions(ctx, runOpts)

	// Services inside a batch stop when their batch ends; this stops any left over, for example when
	// the TUI returns before the run has finished, so none outlives porch.
	defer runbatch.StopServices(ctx)

	tracing, err := telemetry.Setup(ctx)
	if err != nil {
		logger.Warn(fmt.Sprintf("OpenTelemetry tracing is off: %s", err.Error()))
	}

	// finishTracing ends the trace and sends it, once.
	var tracingOnce sync.Once

	finishTracing := func(status string) {
		tracingOnce.Do(func() {
			if err := tracing.Shutdown(ctx, status); err != nil {
				logger.Warn(err.Error())
			}
		})
	}

	defer finishTracing(runbatch.ResultStatusCancelled.String())

	var events *progress.JSONLReporter

	switch {
	case eventsTarget == "":
	case toStdout:
		events = progress.NewJSONLReporter(cmd.Writer, ex.eventsOpts...)
	default:
		w, closeEvents, err := openEvents(eventsTarget)
		if err != nil {
			logger.Error(err.Error())
			return cli.Exit(cliExitStr, 1)
		}

		defer closeEvents()

		events = progress.NewJSONLReporter(w, ex.eventsOpts...)
	}

	runStart := time.Now()

	// Every consumer of the run's events subscribes to the store, which masks them.
	store := eventstore.New(masks)
	defer store.Close()

	if spans := tracing.Reporter(); spans != nil {
		// Commands ask the spans for their trace context as they start, so they must be up to date.
		store.Subscribe(spans, eventstore.Sync)
	}

	if events != nil {
		store.Subscribe(events, eventstore.Async)
	}

	// finishEvents writes run_finished once, as soon as the run is over, after every event.
	var finishOnce sync.Once

	finishEvents := func(res runbatch.Results) {
		finishOnce.Do(func() {
			// The run is over now; waiting for the events to be written is not part of it.
			elapsed := time.Since(runStart)

			store.Close()

			if events == nil {
				return
			}

			events.RunFinished(res.OverallStatus().String(), elapsed)
			events.Close()
		})
	}

	// Show the run in the TUI, or run it plainly.
	var execErr error

	switch wantTUI(cmd, toStdout) {
	case true:
		// Run with TUI - use TUI-compatible logger that won't interfere with display
		logger.Info("Starting interactive TUI mode...")

		// Hold the log while the TUI is shown, masked as it is written.
		held := new(heldWriter)
		tuiLog := outputpipe.NewMasker(masks, held)
		tuiCtx := ctxlog.WithMask(ctxlog.NewForTUI(ctx, tuiLog), masks.Mask)

		// The TUI shows the whole plan from the start and follows the run's events in the store.
		runner := tui.NewRunner(tuiCtx, p, runStart, masks.Mask,
			tui.WithOutput(store.Output), tui.WithMaskEnv(runOpts.MaskEnv))
		store.Subscribe(runner, eventstore.Async)

		following := events != nil || tracing.Reporter() != nil
		runDone := make(chan struct{})

		go func() {
			defer close(runDone)

			topRunnable.SetProgressReporter(store)
			topRunnable.Run(tuiCtx)

			// The run is over when the runnable finishes, not when the user closes the TUI. Every
			// event has been reported by then, so the store holds the run's results.
			if following {
				r := store.Results(p)

				finishEvents(r)
				finishTracing(r.OverallStatus().String())
			}

			// Deliver every event to the TUI before it is told the run is over.
			store.Close()
		}()

		execErr = runner.Run(tuiCtx, runDone)

		// Print the log held while the TUI was shown; what the run logs from now on is printed as
		// it is written, as the user can close the TUI before the run is over.
		held.release(cmd.Writer)

		if execErr != nil {
			logger.Error(fmt.Sprintf("TUI execution error: %s", execErr.Error()), "error", execErr.Error())
		}

		// The user can close the TUI before the run is over: wait for it, unless porch is stopping,
		// when the commands get a while to report how they stopped.
		select {
		case <-runDone:
		case <-ctx.Done():
			if following {
				select {
				case <-runDone:
				case <-time.After(eventsDrainTimeout):
				}
			}
		}

		_ = tuiLog.Close()
	default:
		// Run in standard mode
		topRunnable.SetProgressReporter(store)

		topRunnable.Run(ctx)
	}

	// The results shown and written are built from the run's events, which the store masked as
	// they were reported. A node that had not finished when the TUI returned says so.
	res := store.Results(p)

	finishEvents(res)
	finishTracing(res.OverallStatus().String())

	// Labels, working directories and errors can contain masked values too (#74). The store masked
	// them with the values known when each event was reported; this adds those registered since.
	res.Mask(masks.Mask)

	var eventsErr error
	if events != nil {
		eventsErr = events.Err()
	}

	if eventsErr != nil {
		logger.Error(eventsErr.Error())
	}

	outFileName := cmd.String(outFlag)
	if outFileName != "" {
		f, err := os.Create(outFileName) // Create the output file if it doesn't exist
		if err != nil {
			logger.Error(fmt.Sprintf("Failed to create output file %s: %s", outFileName, err.Error()))
			return cli.Exit(cliExitStr, 1)
		}

		defer f.Close() //nolint:errcheck

		write := res.WriteBinary
		if strings.EqualFold(filepath.Ext(outFileName), jsonExt) {
			write = res.WriteJSON
		}

		if err := write(f); err != nil {
			logger.Error(fmt.Sprintf("Failed to write results to file %s: %s", outFileName, err.Error()))
			return cli.Exit(cliExitStr, 1)
		}

		logger.Info(fmt.Sprintf("Results written to %s", outFileName))
	}

	opts := runbatch.DefaultOutputOptions()
	opts.IncludeStdErr = !cmd.Bool(noOutputStdErrFlag)
	opts.IncludeStdOut = cmd.Bool(outputStdOutFlag)
	opts.ShowSuccessDetails = cmd.Bool(outputSuccessDetailsFlag)
	opts.ShowDetails = cmd.Bool(showDetailsFlag)

	if !toStdout {
		logger.Info("Displaying results...")

		if err := res.WriteTextWithOptions(cmd.Writer, opts); err != nil {
			logger.Error(fmt.Sprintf("Failed to write results: %s", err.Error()))
			return cli.Exit(nil, 1)
		}
	}

	if eventsErr != nil {
		return cli.Exit(cliExitStr, 1)
	}

	if res.HasError() {
		logger.Error("Some commands failed. See above for details.")
		return cli.Exit(cliExitStr, 1)
	}

	return nil
}

// compileSource compiles a single config source, which may be YAML or HCL, into a plan.
// The names of the variables an HCL configuration declares are added to declaredVars.
// The returned cleanup function, if not nil, must be called once the plan has run.
func compileSource(
	ctx, configCtx context.Context,
	factory commands.CommanderFactory,
	u string,
	hclVars []golden.CliFlagAssignedVariables,
	hclOpts config.HCLBuildOptions,
	declaredVars map[string]struct{},
) (*plan.Plan, func(), error) {
	if !isHCL(u) {
		bytes, err := getURL(ctx, u)
		if err != nil {
			return nil, nil, err
		}

		p, err := config.CompileYAML(configCtx, factory, bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("%w from file %s: %w", ErrBuildConfig, u, err)
		}

		return p, nil, nil
	}

	dir, cleanup, err := resolveHCLDir(ctx, u)
	if err != nil {
		return nil, nil, err
	}

	p, info, err := config.CompileHCL(configCtx, factory, dir, hclVars, hclOpts)
	if err != nil {
		return nil, cleanup, fmt.Errorf("%w from HCL config %s: %w", ErrBuildConfig, u, err)
	}

	for _, name := range info.VariableNames {
		declaredVars[name] = struct{}{}
	}

	return p, cleanup, nil
}

// countHCL returns how many of the config sources are HCL configurations.
func countHCL(urls []string) int {
	n := 0

	for _, u := range urls {
		if isHCL(u) {
			n++
		}
	}

	return n
}

// checkVarsDeclared returns an error if a --var assignment names a variable that none of the
// HCL configurations declare. The assignments have already been validated by ParseVarFlags.
func checkVarsDeclared(vars []string, declared map[string]struct{}) error {
	for _, v := range vars {
		name, _, _ := strings.Cut(v, "=")
		name = strings.TrimSpace(name)

		if _, ok := declared[name]; !ok {
			return fmt.Errorf("%w: %q", ErrUndeclaredVariable, name)
		}
	}

	return nil
}

// getURL retrieves the content from the specified URL using Hashicorp's go-getter.
// It removes the temporary file after reading its content.
func getURL(ctx context.Context, url string) ([]byte, error) {
	dir, fileName, cleanup, err := fetch(ctx, url)
	if err != nil {
		return nil, err
	}

	defer cleanup()

	bytes, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		return nil, errors.Join(ErrGetConfigFile, err)
	}

	return bytes, nil
}

// isHCL reports whether the config source should be treated as an HCL configuration:
// either a local directory, or a path or URL to a *.porch.hcl file.
func isHCL(u string) bool {
	p := u
	if i := strings.Index(p, goGetterRefSeparator); i >= 0 {
		p = p[:i]
	}

	if strings.HasSuffix(p, hclConfigFileSuffix) {
		return true
	}

	fi, err := os.Stat(u)

	return err == nil && fi.IsDir()
}

// resolveHCLDir returns the directory containing the HCL configuration identified by u.
// Local directories and files are used in place. Remote sources are fetched with go-getter;
// the returned cleanup function removes the downloaded copy.
func resolveHCLDir(ctx context.Context, u string) (string, func(), error) {
	if fi, err := os.Stat(u); err == nil {
		if fi.IsDir() {
			return u, func() {}, nil
		}

		return filepath.Dir(u), func() {}, nil
	}

	dir, _, cleanup, err := fetch(ctx, u)
	if err != nil {
		return "", nil, err
	}

	return dir, cleanup, nil
}

// ErrInvalidRunFlag is returned when a run option flag has an invalid value.
var ErrInvalidRunFlag = errors.New("invalid flag value")

// runOptionsFromFlags builds the run-wide options from the command line flags.
func runOptionsFromFlags(cmd *cli.Command) (runbatch.RunOptions, error) {
	o := runbatch.RunOptions{
		CommandTimeout:  cmd.Duration(commandTimeoutFlag),
		KillGracePeriod: cmd.Duration(killGracePeriodFlag),
		FailFast:        cmd.Bool(failFastFlag),
		MaxProcesses:    cmd.Int(maxProcessesFlag),
		LogDir:          cmd.String(logDirFlag),
		LogTailSize:     cmd.Int(logTailSizeFlag),
		MaskEnv:         splitNames(cmd.StringSlice(maskEnvFlag)),
	}

	switch {
	case o.CommandTimeout < 0:
		return o, fmt.Errorf("%w: --%s must not be negative", ErrInvalidRunFlag, commandTimeoutFlag)
	case o.KillGracePeriod < 0:
		return o, fmt.Errorf("%w: --%s must not be negative", ErrInvalidRunFlag, killGracePeriodFlag)
	case o.MaxProcesses < 0:
		return o, fmt.Errorf("%w: --%s must not be negative", ErrInvalidRunFlag, maxProcessesFlag)
	case o.LogTailSize < 0:
		return o, fmt.Errorf("%w: --%s must not be negative", ErrInvalidRunFlag, logTailSizeFlag)
	}

	return o, nil
}

// splitNames splits comma-separated names, trims them and drops empty ones.
func splitNames(values []string) []string {
	var names []string

	for _, v := range values {
		for name := range strings.SplitSeq(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}
	}

	return names
}

// hclVarsFromFlags converts the --var and --var-file flags into golden variable assignments.
func hclVarsFromFlags(cmd *cli.Command) ([]golden.CliFlagAssignedVariables, error) {
	vars, err := hcl.ParseVarFlags(cmd.StringSlice(varFlag), cmd.StringSlice(varFileFlag))
	if err != nil {
		return nil, fmt.Errorf("invalid HCL variable flags: %w", err)
	}

	return vars, nil
}

// fetch downloads the directory containing the file identified by url into a temporary
// directory using Hashicorp's go-getter. It returns that directory, the file name within it,
// and a cleanup function that removes the temporary directory. The caller must call cleanup.
func fetch(ctx context.Context, url string) (string, string, func(), error) {
	if url == "" {
		return "", "", nil, ErrGetConfigFile
	}

	tmpDir, err := os.MkdirTemp("", "porch-getter-*")
	if err != nil {
		return "", "", nil, errors.Join(ErrGetConfigFile, err)
	}

	cleanup := func() {
		os.RemoveAll(tmpDir) //nolint:errcheck
	}

	dir, fileName, err := fetchInto(ctx, url, tmpDir)
	if err != nil {
		cleanup()
		return "", "", nil, err
	}

	return dir, fileName, cleanup, nil
}

func fetchInto(ctx context.Context, url, tmpDir string) (string, string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", "", errors.Join(ErrGetConfigFile, err)
	}

	cli := getter.Client{
		DisableSymlinks: true,
	}

	req := &getter.Request{
		Src:     url,
		Dst:     filepath.Join(tmpDir, "g"),
		Pwd:     wd,
		GetMode: getter.ModeDir,
	}

	var fileName string
	// If it's not a local file URL, we need to download the directory and read the file from there
	// https://github.com/hashicorp/go-getter/issues/98
	if ok, err := getter.Detect(req, &getter.FileGetter{}); !ok || err != nil {
		if err != nil {
			return "", "", errors.Join(ErrGetConfigFile, err)
		}

		var newURL string

		newURL, fileName = splitFileNameFromGetterURL(url)
		if newURL == "" || fileName == "" {
			return "", "", fmt.Errorf("%w: invalid URL format: %s", ErrGetConfigFile, url)
		}

		req.Src = newURL
	}

	if fileName == "" {
		req.Src = filepath.Dir(url)
		fileName = filepath.Base(url)
	}

	res, err := cli.Get(ctx, req)
	if err != nil {
		return "", "", errors.Join(ErrGetConfigFile, err)
	}

	return res.Dst, fileName, nil
}

const (
	goGetterPathSeparator = "//"
	goGetterRefSeparator  = "?"
	minimumGetterParts    = 3 // Minimum parts in a go-getter URL: scheme, host, and path
)

// splitFileNameFromGetterURL splits the URL into the directory and file name.
// It returns the new getter URL without the file name and the file name itself.
// It will append any ref query parameter to the new URL if it exists.
func splitFileNameFromGetterURL(url string) (string, string) {
	var ref, fileName string

	parts := strings.Split(url, goGetterPathSeparator)
	if len(parts) < minimumGetterParts {
		return "", ""
	}

	if strings.Contains(parts[len(parts)-1], goGetterRefSeparator) {
		refSplit := strings.Split(parts[len(parts)-1], goGetterRefSeparator)
		if len(refSplit) > 1 {
			ref = strings.Join(refSplit[1:], "")
		}

		parts[len(parts)-1] = refSplit[0]
	}

	if filepath.Clean(parts[len(parts)-1]) == filepath.Dir(parts[len(parts)-1]) {
		return "", ""
	}

	fileName = filepath.Base(parts[len(parts)-1])
	parts[len(parts)-1] = filepath.Dir(parts[len(parts)-1])

	if parts[len(parts)-1] == "." {
		parts = parts[:len(parts)-1] // Remove the last part which is the file name
	}

	newURL := strings.Join(parts, goGetterPathSeparator)

	if ref != "" {
		newURL += goGetterRefSeparator + ref
	}

	return newURL, fileName
}

// writerOnly hides the Close method of a writer, so closing a Masker that writes to it does not close it.
type writerOnly struct{ io.Writer }

// wantTUI reports whether to show the run in the TUI: as --no-tui or --tui (which can be false)
// say, otherwise when porch writes to a terminal, not in CI, and the events do not go to stdout.
func wantTUI(cmd *cli.Command, toStdout bool) bool {
	switch {
	case cmd.Bool(noTUIFlag):
		return false
	case cmd.IsSet(tuiFlag):
		return cmd.Bool(tuiFlag)
	case toStdout || inCI():
		return false
	}

	w := cmd.Writer
	if w == nil {
		w = cmd.Root().Writer
	}

	f, ok := w.(*os.File)

	return ok && term.IsTerminal(int(f.Fd()))
}

// inCI reports whether porch runs in CI, which sets the CI environment variable.
func inCI() bool {
	switch strings.ToLower(os.Getenv("CI")) {
	case "", "0", "false":
		return false
	default:
		return true
	}
}

// heldWriter holds what is written to it until release, then writes it on, and from then on
// writes straight through. It is safe for concurrent use.
type heldWriter struct {
	mu   sync.Mutex
	held bytes.Buffer
	w    io.Writer
}

// Write implements io.Writer.
func (h *heldWriter) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.w != nil {
		return h.w.Write(p) //nolint:wrapcheck // A writer passes on its destination's errors.
	}

	return h.held.Write(p) //nolint:wrapcheck // bytes.Buffer.Write does not fail.
}

// release writes what was held to w, and makes later writes go straight to w.
func (h *heldWriter) release(w io.Writer) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.w = w
	_, _ = h.held.WriteTo(w)
}
