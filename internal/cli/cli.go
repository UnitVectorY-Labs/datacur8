package cli

import (
	"bytes"
	"encoding/csv"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/UnitVectorY-Labs/datacur8/internal/config"
	"github.com/UnitVectorY-Labs/datacur8/internal/constraints"
	"github.com/UnitVectorY-Labs/datacur8/internal/discovery"
	"github.com/UnitVectorY-Labs/datacur8/internal/export"
	"github.com/UnitVectorY-Labs/datacur8/internal/hcldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/jsonldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/tidy"
	"github.com/UnitVectorY-Labs/datacur8/internal/tomldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/yamldata"
	"gopkg.in/yaml.v3"
)

// Exit codes
const (
	ExitOK            = 0
	ExitConfigInvalid = 1
	ExitDataInvalid   = 2
	ExitExportFailure = 3
	ExitTidyFailure   = 4
	ExitTidyCheckDiff = 5
)

// reportEntry is a structured error/warning for JSON/YAML output.
type reportEntry struct {
	Level   string `json:"level" yaml:"level"`
	Type    string `json:"type,omitempty" yaml:"type,omitempty"`
	File    string `json:"file,omitempty" yaml:"file,omitempty"`
	Row     *int   `json:"row,omitempty" yaml:"row,omitempty"`
	Line    *int   `json:"line,omitempty" yaml:"line,omitempty"`
	Message string `json:"message" yaml:"message"`
	Diff    string `json:"diff,omitempty" yaml:"diff,omitempty"`
}

// RunValidate runs the validate command.
// configOnly: if true, only validate config, not data.
// format: output format (text, json, yaml) - from --format flag, overrides config.
// version: CLI version string.
// Returns exit code.
func RunValidate(configOnly bool, format string, version string, options ...Options) int {
	r := newReporter(format)
	defer r.flush()
	opts := commandOptions(options)
	rootDir, err := resolveRoot(opts.Root)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return ExitConfigInvalid
	}
	cfg, _, code := loadAndValidateConfig(format, version, rootDir, r)
	if code != ExitOK {
		return code
	}

	selected, err := selectTypes(cfg.Types, opts.Types)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return ExitConfigInvalid
	}

	if configOnly {
		return ExitOK
	}

	if len(cfg.Types) == 0 {
		r.status("info", "no types configured")
		return ExitOK
	}

	files, discoverErrs := discovery.Discover(rootDir, cfg.Types)
	if len(discoverErrs) > 0 {
		r.report(toReportEntries("error", "discovery", discoverErrs))
		return ExitConfigInvalid
	}

	items, parseEntries, schemaEntries := parseAndValidateFiles(filterFiles(files, referencedTypes(cfg.Types, selected)), cfg, rootDir)

	constraintErrs := constraints.Evaluate(items, cfg.Types)
	constraintEntries := constraintErrorsToEntries(constraintErrs)

	allEntries := append(parseEntries, schemaEntries...)
	allEntries = append(allEntries, filterEntries(constraintEntries, selected)...)

	if len(allEntries) > 0 {
		r.report(allEntries)
		return ExitDataInvalid
	}

	return ExitOK
}

// RunExport runs the export command.
// format: output format (text, json, yaml) - from --format flag.
// version: CLI version string.
// Returns exit code.
func RunExport(format string, version string, options ...Options) int {
	r := newReporter(format)
	defer r.flush()
	opts := commandOptions(options)
	rootDir, err := resolveRoot(opts.Root)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return ExitConfigInvalid
	}
	cfg, _, code := loadAndValidateConfig(format, version, rootDir, r)
	if code != ExitOK {
		return code
	}

	selected, err := selectTypes(cfg.Types, opts.Types)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return ExitConfigInvalid
	}

	if len(cfg.Types) == 0 {
		r.status("info", "no types configured")
		return ExitOK
	}

	files, discoverErrs := discovery.Discover(rootDir, cfg.Types)
	if len(discoverErrs) > 0 {
		r.report(toReportEntries("error", "discovery", discoverErrs))
		return ExitConfigInvalid
	}

	items, parseEntries, schemaEntries := parseAndValidateFiles(filterFiles(files, referencedTypes(cfg.Types, selected)), cfg, rootDir)

	constraintErrs := constraints.Evaluate(items, cfg.Types)
	constraintEntries := constraintErrorsToEntries(constraintErrs)

	allEntries := append(parseEntries, schemaEntries...)
	allEntries = append(allEntries, filterEntries(constraintEntries, selected)...)

	if len(allEntries) > 0 {
		r.report(allEntries)
		return ExitDataInvalid
	}

	// Check if any types define output
	hasOutput := false
	for _, td := range selected {
		if td.Output != nil {
			hasOutput = true
			break
		}
	}
	if !hasOutput {
		r.status("info", "no types define output")
		return ExitOK
	}

	// Collect export data
	exportData := make(map[string][]any)
	for typeName, typeItems := range items {
		for _, item := range typeItems {
			exportData[typeName] = append(exportData[typeName], item.Data)
		}
	}

	results, exportErrs := export.Export(exportData, selected, rootDir)
	if len(exportErrs) > 0 {
		r.report(toReportEntries("error", "export", exportErrs))
		return ExitExportFailure
	}

	for _, result := range results {
		r.status("info", fmt.Sprintf("exported %d items to %s (%s)", result.Count, result.Path, result.Format))
	}

	return ExitOK
}

// RunTidy runs the tidy command.
// writeChanges: if true, rewrite files; otherwise run in check mode and print diffs.
// format: output format (text, json, yaml) - from --format flag.
// version: CLI version string.
// Returns exit code.
func RunTidy(writeChanges bool, format string, version string, options ...Options) int {
	r := newReporter(format)
	defer r.flush()
	opts := commandOptions(options)
	rootDir, err := resolveRoot(opts.Root)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return ExitConfigInvalid
	}
	cfg, _, code := loadAndValidateConfig(format, version, rootDir, r)
	if code != ExitOK {
		return code
	}

	selected, err := selectTypes(cfg.Types, opts.Types)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return ExitConfigInvalid
	}

	if !cfg.Tidy.IsEnabled() {
		r.status("info", "tidy is disabled")
		return ExitOK
	}

	if len(cfg.Types) == 0 {
		r.status("info", "no types configured")
		return ExitOK
	}

	files, discoverErrs := discovery.Discover(rootDir, cfg.Types)
	if len(discoverErrs) > 0 {
		r.report(toReportEntries("error", "discovery", discoverErrs))
		return ExitConfigInvalid
	}

	var tidyErrors []reportEntry
	var changed []string

	for _, f := range filterFiles(files, selected) {
		absPath := filepath.Join(rootDir, f.Path)
		result, err := tidy.TidyFile(absPath, f.TypeDef.Input, !writeChanges, f.TypeDef.CSV)
		if err != nil {
			entry := reportEntry{
				Level:   "error",
				Type:    f.TypeName,
				File:    f.Path,
				Message: err.Error(),
			}
			var lineErr *jsonldata.Error
			if errors.As(err, &lineErr) {
				entry.Line = new(lineErr.Line)
			}
			tidyErrors = append(tidyErrors, entry)
			continue
		}

		if result.Changed {
			changed = append(changed, f.Path)
			if !writeChanges {
				if r.structured() {
					r.report([]reportEntry{{Level: "info", Type: f.TypeName, File: f.Path, Message: "needs formatting", Diff: tidy.RenderUnifiedDiff(f.Path, result.Original, result.Tidied)}})
				} else if useColor(opts.NoColor) {
					fmt.Fprint(os.Stderr, tidy.RenderColorUnifiedDiff(f.Path, result.Original, result.Tidied))
				} else {
					fmt.Fprint(os.Stderr, tidy.RenderUnifiedDiff(f.Path, result.Original, result.Tidied))
				}
			}
		}
	}

	if len(tidyErrors) > 0 {
		r.report(tidyErrors)
		return ExitTidyFailure
	}

	if writeChanges {
		for _, p := range changed {
			r.status("info", "tidied: "+p)
		}
		return ExitOK
	}

	if len(changed) == 0 {
		return ExitOK
	}

	r.status("info", fmt.Sprintf("tidy check failed: %d file(s) need formatting", len(changed)))
	r.status("info", "run `datacur8 tidy --write` to apply changes")
	return ExitTidyCheckDiff
}

// loadAndValidateConfig loads the .datacur8 config, applies defaults, validates it,
// and resolves the output format. Returns the config, resolved format, and exit code.
func loadAndValidateConfig(formatOverride string, version string, rootDir string, r *reporter) (*config.Config, string, int) {
	resolvedFormat := "text"
	if formatOverride != "" {
		resolvedFormat = formatOverride
	}

	switch resolvedFormat {
	case "text", "json", "yaml":
		// valid
	default:
		fmt.Fprintf(os.Stderr, "error: --format %q is not valid; must be text, json, or yaml\n", resolvedFormat)
		return nil, "text", ExitConfigInvalid
	}

	configPath := filepath.Join(rootDir, ".datacur8")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: ".datacur8 not found in repository root. Use --root to select a repository."}})
		return nil, resolvedFormat, ExitConfigInvalid
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		r.report([]reportEntry{{Level: "error", Type: "config", Message: err.Error()}})
		return nil, resolvedFormat, ExitConfigInvalid
	}

	warnings, errs := config.Validate(cfg, version)
	for _, w := range warnings {
		r.status("warning", w)
	}

	if len(errs) > 0 {
		r.report(toReportEntries("error", "config", errs))
		return nil, resolvedFormat, ExitConfigInvalid
	}

	return cfg, resolvedFormat, ExitOK
}

// parseAndValidateFiles parses each discovered file and validates against schema.
// Returns the constraint items map, parse errors, and schema errors.
func parseAndValidateFiles(files []discovery.DiscoveredFile, cfg *config.Config, roots ...string) (
	map[string][]constraints.Item, []reportEntry, []reportEntry,
) {
	items := make(map[string][]constraints.Item)
	var parseEntries []reportEntry
	var schemaEntries []reportEntry

	for _, f := range files {
		rootDir, _ := os.Getwd()
		if len(roots) > 0 {
			rootDir = roots[0]
		}
		absPath := filepath.Join(rootDir, f.Path)

		rawData, err := os.ReadFile(absPath)
		if err != nil {
			parseEntries = append(parseEntries, reportEntry{
				Level:   "error",
				Type:    f.TypeName,
				File:    f.Path,
				Message: fmt.Sprintf("reading file: %v", err),
			})
			continue
		}

		parsed, perrs := parseDataFile(rawData, f.TypeDef.Input, f.TypeDef, f.Path)
		parseEntries = append(parseEntries, perrs...)

		if len(perrs) > 0 {
			continue
		}

		for i, data := range parsed {
			rowIndex := -1
			lineNumber := 0
			if f.TypeDef.Input == "csv" {
				rowIndex = i
			}
			if f.TypeDef.Input == "jsonl" || f.TypeDef.Input == "ndjson" {
				lineNumber = i + 1
			}

			schemaErrs := f.TypeDef.CompiledSchema.ValidateItem(data)
			for _, se := range schemaErrs {
				entry := reportEntry{
					Level:   "error",
					Type:    f.TypeName,
					File:    f.Path,
					Message: se.Error(),
				}
				if rowIndex >= 0 {
					entry.Row = new(rowIndex)
				}
				if lineNumber > 0 {
					entry.Line = new(lineNumber)
				}
				schemaEntries = append(schemaEntries, entry)
			}

			items[f.TypeName] = append(items[f.TypeName], constraints.Item{
				TypeName:     f.TypeName,
				FilePath:     f.Path,
				Data:         data,
				PathCaptures: f.PathCaptures,
				RowIndex:     rowIndex,
				LineNumber:   lineNumber,
			})
		}
	}

	return items, parseEntries, schemaEntries
}

// parseDataFile parses raw file bytes into a slice of data items.
// JSON, YAML, HCL, and TOML produce one item; CSV one per row; JSONL/NDJSON one per line.
func parseDataFile(raw []byte, inputFormat string, td *config.TypeDef, filePath string) (items []map[string]any, entries []reportEntry) {
	defer func() {
		for i := range entries {
			entries[i].Type = td.Name
		}
	}()
	switch inputFormat {
	case "jsonl", "ndjson":
		data, err := jsonldata.Parse(raw)
		if err != nil {
			entry := reportEntry{Level: "error", File: filePath, Message: fmt.Sprintf("parsing JSONL/NDJSON: %v", err)}
			var lineErr *jsonldata.Error
			if errors.As(err, &lineErr) {
				entry.Line = new(lineErr.Line)
			}
			return nil, []reportEntry{entry}
		}
		return data, nil
	case "json":
		return parseJSON(raw, filePath)
	case "yaml":
		return parseYAML(raw, filePath)
	case "toml":
		data, err := tomldata.Parse(raw, filePath)
		if err != nil {
			return nil, []reportEntry{{Level: "error", File: filePath, Message: fmt.Sprintf("parsing TOML: %v", err)}}
		}
		return []map[string]any{data}, nil
	case "hcl":
		data, err := hcldata.Parse(raw, filePath)
		if err != nil {
			return nil, []reportEntry{{Level: "error", File: filePath, Message: fmt.Sprintf("parsing HCL: %v", err)}}
		}
		return []map[string]any{data}, nil
	case "csv":
		return parseCSV(raw, td, filePath)
	default:
		return nil, []reportEntry{{
			Level:   "error",
			File:    filePath,
			Message: fmt.Sprintf("unsupported input format: %s", inputFormat),
		}}
	}
}

func parseJSON(raw []byte, filePath string) ([]map[string]any, []reportEntry) {
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, []reportEntry{{
			Level:   "error",
			File:    filePath,
			Message: fmt.Sprintf("parsing JSON: %v", err),
		}}
	}
	if data == nil {
		return nil, []reportEntry{{Level: "error", File: filePath, Message: "parsing JSON: document must be a JSON object"}}
	}
	return []map[string]any{data}, nil
}

func parseYAML(raw []byte, filePath string) ([]map[string]any, []reportEntry) {
	data, err := yamldata.Decode(raw)
	if err != nil {
		return nil, []reportEntry{{
			Level:   "error",
			File:    filePath,
			Message: fmt.Sprintf("parsing YAML: %v", err),
		}}
	}
	return []map[string]any{data}, nil
}

func parseCSV(raw []byte, td *config.TypeDef, filePath string) ([]map[string]any, []reportEntry) {
	reader := csv.NewReader(bytes.NewReader(raw))
	reader.Comma = td.CSV.Rune()
	records, err := reader.ReadAll()
	if err != nil {
		return nil, []reportEntry{{
			Level:   "error",
			File:    filePath,
			Message: fmt.Sprintf("parsing CSV: %v", err),
		}}
	}

	if len(records) == 0 {
		return nil, []reportEntry{{
			Level:   "error",
			File:    filePath,
			Message: "CSV file is empty (no header row)",
		}}
	}

	headers := records[0]
	if err := config.CSVHeaders(headers); err != nil {
		return nil, []reportEntry{{Level: "error", File: filePath, Message: err.Error()}}
	}

	// Extract schema property types for type conversion
	propTypes := schemaPropertyTypes(td.Schema)

	// Extract required properties
	requiredProps := schemaRequiredProperties(td.Schema)

	// Validate headers: unknown headers are invalid
	var headerErrors []reportEntry
	for _, h := range headers {
		if _, ok := propTypes[h]; !ok {
			headerErrors = append(headerErrors, reportEntry{
				Level:   "error",
				File:    filePath,
				Message: fmt.Sprintf("CSV header %q not found in schema properties", h),
			})
		}
	}

	// Validate all required properties are in headers
	headerSet := make(map[string]bool, len(headers))
	for _, h := range headers {
		headerSet[h] = true
	}
	for _, req := range requiredProps {
		if !headerSet[req] {
			headerErrors = append(headerErrors, reportEntry{
				Level:   "error",
				File:    filePath,
				Message: fmt.Sprintf("required property %q missing from CSV headers", req),
			})
		}
	}

	if len(headerErrors) > 0 {
		return nil, headerErrors
	}

	var items []map[string]any
	var parseErrors []reportEntry

	for i, row := range records[1:] {
		item := make(map[string]any, len(headers))
		rowHasError := false

		for j, h := range headers {
			val := ""
			if j < len(row) {
				val = row[j]
			}

			propType := propTypes[h]
			converted, err := convertCSVValue(val, propType)
			if err != nil {
				parseErrors = append(parseErrors, reportEntry{
					Level:   "error",
					File:    filePath,
					Row:     new(i),
					Message: fmt.Sprintf("row %d, column %q: %v", i, h, err),
				})
				rowHasError = true
				continue
			}
			item[h] = converted
		}

		if !rowHasError {
			items = append(items, item)
		}
	}

	if len(parseErrors) > 0 {
		return nil, parseErrors
	}

	return items, nil
}

// schemaPropertyTypes extracts property name -> type from a JSON Schema map.
func schemaPropertyTypes(schemaMap map[string]any) map[string]string {
	types := make(map[string]string)
	props, ok := schemaMap["properties"].(map[string]any)
	if !ok {
		return types
	}
	for name, v := range props {
		propSchema, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if t, ok := propSchema["type"].(string); ok {
			types[name] = t
		}
	}
	return types
}

// schemaRequiredProperties extracts the "required" array from a JSON Schema map.
func schemaRequiredProperties(schemaMap map[string]any) []string {
	req, ok := schemaMap["required"].([]any)
	if !ok {
		return nil
	}
	var result []string
	for _, v := range req {
		if s, ok := v.(string); ok {
			result = append(result, s)
		}
	}
	return result
}

// convertCSVValue converts a CSV string value to the appropriate Go type based on schema type.
func convertCSVValue(val string, schemaType string) (any, error) {
	switch schemaType {
	case "boolean":
		if val == "" {
			return nil, fmt.Errorf("empty value for boolean type")
		}
		lower := strings.ToLower(val)
		switch lower {
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, fmt.Errorf("invalid boolean value: %q", val)
		}

	case "number":
		if val == "" {
			return nil, fmt.Errorf("empty value for number type")
		}
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number value: %q", val)
		}
		return f, nil

	case "integer":
		if val == "" {
			return nil, fmt.Errorf("empty value for integer type")
		}
		i, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid integer value: %q", val)
		}
		return float64(i), nil

	default:
		// "string" or unknown types: return as-is
		return val, nil
	}
}

// reportErrors outputs errors in the given format.
func reportErrors(format string, entries []reportEntry) {
	switch format {
	case "json":
		_ = json.MarshalWrite(os.Stdout, entries, json.Deterministic(true), jsontext.WithIndent("  "))
		_, _ = fmt.Fprintln(os.Stdout)
	case "yaml":
		_ = yaml.NewEncoder(os.Stdout).Encode(entries)
	default:
		for _, e := range entries {
			parts := []string{"error:"}
			if e.Type != "" {
				parts = append(parts, fmt.Sprintf("[%s]", e.Type))
			}
			if e.File != "" {
				parts = append(parts, e.File)
			}
			if e.Line != nil {
				parts = append(parts, fmt.Sprintf("(line %d)", *e.Line))
			}
			if e.Row != nil {
				parts = append(parts, fmt.Sprintf("(row %d)", *e.Row))
			}
			parts = append(parts, e.Message)
			fmt.Fprintln(os.Stderr, strings.Join(parts, " "))
		}
	}
}

// toReportEntries converts a slice of errors into reportEntry values.
func toReportEntries(level, category string, errs []error) []reportEntry {
	entries := make([]reportEntry, len(errs))
	for i, e := range errs {
		entries[i] = reportEntry{
			Level:   level,
			Type:    category,
			Message: e.Error(),
		}
	}
	return entries
}

// constraintErrorsToEntries converts constraint errors to report entries.
func constraintErrorsToEntries(errs []constraints.Error) []reportEntry {
	entries := make([]reportEntry, len(errs))
	for i, e := range errs {
		entries[i] = reportEntry{
			Level:   "error",
			Type:    e.TypeName,
			File:    e.FilePath,
			Message: fmt.Sprintf("[%s] %s", e.ConstraintType, e.Message),
		}
		if e.LineNumber > 0 {
			entries[i].Line = new(e.LineNumber)
		}
		if e.RowIndex >= 0 {
			entries[i].Row = new(e.RowIndex)
		}
	}
	return entries
}

//go:fix inline
func intPtr(i int) *int { return new(i) }
