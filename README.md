# go-progress

Terminal progress for Go programs. One display serializes operation updates,
durable log lines and terminal cleanup. The application owns scheduling,
cancellation of the underlying work, localized text and outcome decisions.

## Try it

Use Go 1.27.5 or later from this checkout.

~~~sh
go run ./examples/demo
go run ./examples/demo -preset hierarchical
go run ./examples/demo -preset operations -mode plain
go run ./examples/demo -preset compact -width 56 -ascii
go run ./examples/demo -preset workers -mode silent
~~~

The demo uses synthetic data. Its standard and operations examples deliberately
show a warning and a failure. No files or network connections are required
by the compiled demo. Progress goes to stderr. Use -mode live to record ANSI
frames and -delay 200ms to slow the examples down.

## Basic usage

~~~go
import progress "github.com/marcuoli/go-progress"

func process(ctx context.Context, items []string) (err error) {
    p := progress.New(ctx, progress.WithLayout(progress.Sequential))
    defer func() { err = errors.Join(err, p.Close()) }()
    bar := p.Bar("Processing", int64(len(items)))
    for _, item := range items {
        if err := ctx.Err(); err != nil {
            return err
        }
        bar.SetDetail(item)
        // Do the work here. Call bar.Fail on error.
        bar.Increment()
    }
    bar.Complete()
    return nil
}
~~~

Import context and errors from the standard library for this snippet. Send
user-visible text only. ANSI stripping cannot redact secrets.

## Presets

| WithLayout | Behavior |
| --- | --- |
| Standard | Active rows above an optional Overall bar and outcome footer |
| Hierarchical | Descendants stay together in discovery order, with step and task clocks |
| Operations | Standard with millisecond timestamps on results |
| Sequential | One displayed activity with current and total elapsed times |
| Transfer | Throughput and estimated time remaining for measured work |
| Workers | Active workers before counters, with independent average rates |
| Compact | Short labels, 16-cell preferred bar, single elapsed clock |

Explicit options override preset defaults in either order. WithWorkerLimit
limits visible rows only. A fixed WithSize caps the detected terminal width
and height. Without a console, forced live mode defaults to 100 by 25.
The preferred bar width is 48 cells, with at least seven cells required.
On narrow screens the renderer drops optional fields or the bar before
shortening the identity. Detailed lines retain complete identifiers.

## Behavior

- Detect chooses live output for supported terminals and Plain otherwise.
  Plain emits starts, 10% milestones and results. Silent suppresses everything.
  Use WithMode(Silent) for machine-readable commands. AIX always uses the
  line renderer when enabled. Use WithColors(Never) for monochrome or
  WithUnicode(Never) for ASCII marks. Automatic color honors NO_COLOR.
- WithTheme accepts one-cell glyphs for bounds, filler, padding, tips and
  spinners. A custom theme explicitly overrides bar and spinner glyphs.
  WithLabels localizes outcome and metric names.
- A Display owns one writer. Avoid other writes to the terminal until Close.
  Calls are serialized with output. A blocking writer stalls updates and
  must eventually return. Do not call back into the display from its writer.
  Structural events render immediately. Counter changes coalesce at the
  configured refresh (200 ms by default). Idle clocks use one-second updates.
- A nonpositive total means unknown. Estimate marks approximate totals with
  a tilde and suppresses ETA. SetTotal can revise work during discovery.
  Increment and Add never imply success. Live percentages stop at 99 until
  an explicit exact completion. Reader counts bytes read, including data
  returned at EOF. The caller closes its own reader and checks copy errors.
- Children have independent counters. SetWaiting starts a separate clock
  without timeout colors. SetTimeout colors the current step at 50% and
  80% by default and never enforces deadlines. Complete, Warn, Fail, Skip
  and Cancel are terminal. The first outcome wins. The caller decides how
  child results affect the parent. Completing a parent with live children
  cancels the unfinished group. A closed display ignores late events.
- Close cancels remaining rows, joins the timer loop and returns output and
  console restoration errors. Context cancellation also stops the display.
  Always check ctx.Err separately. Summary returns an aligned plain-text
  count of terminal outcomes, including children and explicit Overall tasks.
- mpb supplies the bar and spinner fillers. go-textoutput normalizes display
  labels and formats Summary. Terminal frames use display-cell measurements,
  buffered replacement and Windows native cursor positioning when VT fails.

## Custom panels

Applications with their own localized rows can use
`github.com/marcuoli/go-progress/panel`. Pass a console adapter and a
nonblocking View callback returning the current count, estimated total
and footer text. Publish immutable state before calling Refresh. Permanent
lines go through Write. Close joins the renderer before the caller releases
its console. The default footer uses 28 cells and a shaded or ASCII bar.
Start and Spinner support separate timed steps with optional plain-text
heartbeats. The interactive panel requires a platform supported by mpb.

## License

Universal Permissive License (UPL) 1.0. See [LICENSE](LICENSE).

## Development

~~~sh
go mod verify
go test ./...
go vet ./...
go test -race ./...
~~~

Race checks require a supported native target and a C compiler.
## Maintainer validation

Before integration, run the public verification workflow's checks and the
following required offline gate from the module root with GOWORK=off.
Cache dependencies first. Set GO_STANDARDS to the absolute path of the
go-standards v0.6.0 CLI for Windows or Linux amd64. The test verifies the
platform digest before executing a private temporary copy.

Required maintainer step: set GO_STANDARDS_RUNNER to the absolute path of
scripts/unused.py from the verified private go-standards v0.6.0 tag and
GO_STANDARDS_TOOLS to its trusted analyzer directory. Use Go 1.27.5 on PATH,
Python 3.9+ (python on Windows, python3 on Linux), cached dependencies and
a project-specific STATICCHECK_CACHE. Follow the tagged README for tool pins,
including its separate ineffassign module. Keep the runner, tools, registry
and output outside public source and logs.

The full gate runs Staticcheck U1000 and ineffassign across the active module,
including tests. It runs deadcode when there are main packages, including
examples. Review non-main reachability with API owners. It cannot prove an
API is unused elsewhere. Exit 1 from the runner means findings and exit 2
means incomplete analysis. Report these separately from policy findings.

Install the matching private `registry.json` beside the executable in a
trusted read-only directory. The gate checks its SHA-256 and requires exact
entries for `go-progress`, `display`, `table`. Keep the inventory
outside the repository. Verify API compatibility at the pinned SDK version
separately.

```sh
go mod verify
go test -count=1 -v -run '^TestStandards$' . -args -standards
```

Ordinary builds and tests need no scanner. The local policy includes tests
and all build variants, rejects module replacements and duplicate blocks,
and reports cross-directory reuse suggestions separately. Examples use the
public API. The standalone panel stays independent of internal fillers,
and fillers stay independent of panel, examples and text formatting.

The workspace policy compares temporary Go sources from this module and
the selected go-textoutput module in the local cache. It checks for copies
of display.TargetLabel and table.WriteSpaceTable, which own short label
normalization and space-aligned tables. Matching is structural. Review
advisories even when the gate passes. Missing tools, incomplete scans and
violations fail validation.

### Optional private health report

After the standards gate, place the matching native standards-index asset
beside the CLI. With the same environment and a trusted v0.6.0 scripts
directory, run `python -B scripts/health_check.py PRIVATE_OUTPUT` on Windows
or use python3 on Linux. Choose a fresh external directory per platform.
The command runs offline coverage with CGO disabled and writes the profile,
manifest, JSON and SARIF there. Add `--baseline PRIOR_JSON` only for a
comparable snapshot. Exit 1 indicates findings and 2 incomplete analysis.
Keep reports private. Example reachability alone cannot establish API usage.

### Optional private timing review

After warming the compiler cache with the standards and health checks,
run `python -B scripts/performance_check.py PRIVATE_OUTPUT --host HOST_CLASS`
from the clean module root with the same trusted v0.6.0 scripts. Use python3
on Linux. Health uses the pinned registry contracts. Timing measures two
uncached TestStandards runs, while source suggestions cover the module.
The 15-second package and 30-second wall budgets are initial advisory
thresholds. They do not establish regressions or savings.

Supply distinct comparable reports via repeated `--baseline FILE` or
same-revision `--peer FILE`. Use `--benchmark FILE` and repeated
`--profile NAME=FILE` for existing inputs described in PERFORMANCE.md.
Keep events, stderr, statuses and JSON, Markdown and SARIF reports private.
