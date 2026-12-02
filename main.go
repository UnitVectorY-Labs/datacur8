package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/UnitVectorY-Labs/datacur8/internal/cli"
)

var Version = "dev" // This will be set by the build systems to the release version
var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$`)

func buildVersionOutput(projectName, version string) string {
	normalized := version
	if versionPattern.MatchString(normalized) && !strings.HasPrefix(normalized, "v") {
		normalized = "v" + normalized
	}

	return fmt.Sprintf("%s version %s (%s, %s/%s)", projectName, normalized, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

func usage() {
	fmt.Fprintln(os.Stderr, `Usage: datacur8 <command> [flags]

Commands:
  validate    Validate configuration and data files
  export      Export validated data to configured outputs
  tidy        Normalize file formatting for stable diffs
  version     Print the version

Run 'datacur8 <command> --help' for more information on a command.`)
}

// main is the entry point for the datacur8 command-line tool.
func main() {
	// Set the build version from the build info if not set by the build system
	if Version == "dev" || Version == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			if bi.Main.Version != "" && bi.Main.Version != "(devel)" {
				Version = bi.Main.Version
			}
		}
	}

	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "help", "--help", "-help", "-h":
		usage()
		os.Exit(0)

	case "validate", "export", "tidy":
		os.Exit(runCommand(os.Args[1], os.Args[2:]))

	case "version":
		fmt.Println(buildVersionOutput("datacur8", Version))
		os.Exit(0)

	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}

// runCommand shares workspace, output, and targeting flags across data commands.
func runCommand(command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	var options cli.Options
	flags.StringVar(&options.Root, "root", "", "Repository root containing .datacur8 (default: current directory)")
	flags.StringVar(&options.Root, "C", "", "Alias for --root")
	flags.BoolVar(&options.NoColor, "no-color", false, "Disable ANSI colors")
	flags.Func("type", "Type to process (repeat to select multiple types)", func(name string) error {
		options.Types = append(options.Types, name)
		return nil
	})
	format := flags.String("format", "", "Output format: text, json, or yaml (default: text)")
	var configOnly, write bool
	if command == "validate" {
		flags.BoolVar(&configOnly, "config-only", false, "Only validate configuration")
	}
	if command == "tidy" {
		flags.BoolVar(&write, "write", false, "Rewrite files (default: check-only diff)")
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprintf(os.Stderr, "Usage: datacur8 %s [flags]\n\nFlags:\n", command)
			flags.SetOutput(os.Stderr)
			flags.PrintDefaults()
			return 0
		}
		return cli.ReportUsageError(requestedFormat(args), err.Error())
	}
	if flags.NArg() > 0 {
		return cli.ReportUsageError(requestedFormat(args), "unexpected argument: "+flags.Arg(0))
	}
	switch command {
	case "validate":
		return cli.RunValidate(configOnly, *format, Version, options)
	case "export":
		return cli.RunExport(*format, Version, options)
	default:
		return cli.RunTidy(write, *format, Version, options)
	}
}

// Capture the requested output format even when another flag fails parsing first.
func requestedFormat(args []string) string {
	format := ""
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if (arg == "--format" || arg == "-format") && i+1 < len(args) {
			format = args[i+1]
		}
		if strings.HasPrefix(arg, "--format=") {
			format = strings.TrimPrefix(arg, "--format=")
		}
		if strings.HasPrefix(arg, "-format=") {
			format = strings.TrimPrefix(arg, "-format=")
		}
	}
	return format
}
