package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/UnitVectorY-Labs/datacur8/internal/config"
	"github.com/UnitVectorY-Labs/datacur8/internal/discovery"
	"golang.org/x/term"
)

// Options controls workspace and type targeting without changing the process directory.
type Options struct {
	Root    string
	Types   []string
	NoColor bool
}

func commandOptions(options []Options) Options {
	if len(options) > 0 {
		return options[0]
	}
	return Options{}
}

func resolveRoot(root string) (string, error) {
	if root == "" {
		root = "."
	}
	return filepath.Abs(root)
}

func selectTypes(types []config.TypeDef, names []string) ([]config.TypeDef, error) {
	if len(names) == 0 {
		return types, nil
	}
	requested := make(map[string]bool)
	for _, name := range names {
		requested[name] = true
	}
	var selected []config.TypeDef
	for _, td := range types {
		if requested[td.Name] {
			selected = append(selected, td)
			delete(requested, td.Name)
		}
	}
	for _, name := range names {
		if requested[name] {
			return nil, fmt.Errorf("unknown type %q", name)
		}
	}
	return selected, nil
}

func filterFiles(files []discovery.DiscoveredFile, selected []config.TypeDef) []discovery.DiscoveredFile {
	names := make(map[string]bool)
	for _, td := range selected {
		names[td.Name] = true
	}
	var filtered []discovery.DiscoveredFile
	for _, f := range files {
		if names[f.TypeName] {
			filtered = append(filtered, f)
		}
	}
	return filtered
}

func filterEntries(entries []reportEntry, selected []config.TypeDef) []reportEntry {
	names := make(map[string]bool)
	for _, td := range selected {
		names[td.Name] = true
	}
	var filtered []reportEntry
	for _, e := range entries {
		if names[e.Type] {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

func useColor(disabled bool) bool {
	_, noColor := os.LookupEnv("NO_COLOR")
	return !disabled && !noColor && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(os.Stderr.Fd()))
}

// reporter buffers machine output so each invocation emits exactly one document.
// Text retains the command's existing stderr-oriented diagnostics and status.
type reporter struct {
	format  string
	entries []reportEntry
}

func newReporter(format string) *reporter { return &reporter{format: format, entries: []reportEntry{}} }
func (r *reporter) structured() bool      { return r.format == "json" || r.format == "yaml" }
func (r *reporter) report(entries []reportEntry) {
	if r.structured() {
		r.entries = append(r.entries, entries...)
		return
	}
	reportErrors("text", entries)
}
func (r *reporter) status(level, message string) {
	if r.structured() {
		r.report([]reportEntry{{Level: level, Message: message}})
		return
	}
	if level == "warning" {
		fmt.Fprint(os.Stderr, "warning: ")
	}
	fmt.Fprintln(os.Stderr, message)
}
func (r *reporter) flush() {
	if r.structured() {
		reportErrors(r.format, r.entries)
	}
}

// referencedTypes includes foreign-key targets so selection preserves referential validation.
func referencedTypes(all, selected []config.TypeDef) []config.TypeDef {
	names := make(map[string]bool)
	for _, td := range selected {
		names[td.Name] = true
	}
	for {
		changed := false
		for _, td := range all {
			if !names[td.Name] {
				continue
			}
			for _, c := range td.Constraints {
				if c.Type == "foreign_key" && c.References != nil && !names[c.References.Type] {
					names[c.References.Type] = true
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	var result []config.TypeDef
	for _, td := range all {
		if names[td.Name] {
			result = append(result, td)
		}
	}
	return result
}

// ReportUsageError emits a command-line error in the requested diagnostic format.
func ReportUsageError(format, message string) int {
	r := newReporter(format)
	r.report([]reportEntry{{Level: "error", Type: "cli", Message: message}})
	r.flush()
	return ExitConfigInvalid
}
