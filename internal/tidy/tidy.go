package tidy

import (
	"bytes"
	"encoding/csv"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"sort"

	"github.com/UnitVectorY-Labs/datacur8/internal/config"
	"github.com/UnitVectorY-Labs/datacur8/internal/hcldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/jsonldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/tomldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/yamldata"
	"gopkg.in/yaml.v3"
)

// TidyResult tracks what was tidied
type TidyResult struct {
	Path     string
	Changed  bool   // Whether the file was actually modified
	Original []byte // Original file content
	Tidied   []byte // Tidied file content
}

// TidyFile tidies a single file.
// input is the file format: json, jsonl, ndjson, yaml, csv, hcl, toml.
// dryRun: if true, don't write changes, just report if they would change
// options supplies the CSV input delimiter; omission defaults to comma.
func TidyFile(path string, input string, dryRun bool, options ...*config.CSVOptions) (TidyResult, error) {
	switch input {
	case "jsonl", "ndjson":
		return tidyJSONL(path, dryRun)
	case "json":
		return tidyJSON(path, dryRun)
	case "yaml":
		return tidyYAML(path, dryRun)
	case "toml":
		return tidyTOML(path, dryRun)
	case "hcl":
		return tidyHCL(path, dryRun)
	case "csv":
		var option *config.CSVOptions
		if len(options) > 0 {
			option = options[0]
		}
		return tidyCSV(path, dryRun, option)
	default:
		return TidyResult{Path: path}, fmt.Errorf("unsupported input format: %s", input)
	}
}

func tidyJSON(path string, dryRun bool) (TidyResult, error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("reading file: %w", err)
	}

	// Format raw tokens so large integers and decimal text never round through float64.
	tidiedValue := jsontext.Value(bytes.Clone(original))
	if err := tidiedValue.Format(jsontext.ReorderRawObjects(true), jsontext.WithIndent("  ")); err != nil {
		return TidyResult{Path: path}, fmt.Errorf("parsing JSON: %w", err)
	}
	tidied := append([]byte(tidiedValue), '\n')

	changed := !bytes.Equal(original, tidied)
	if changed && !dryRun {
		if err := os.WriteFile(path, tidied, 0o644); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing file: %w", err)
		}
	}

	return TidyResult{Path: path, Changed: changed, Original: original, Tidied: tidied}, nil
}

func tidyYAML(path string, dryRun bool) (TidyResult, error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("reading file: %w", err)
	}

	data, err := yamldata.Decode(original)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("parsing YAML: %w", err)
	}

	buf := &bytes.Buffer{}
	enc := yaml.NewEncoder(buf)
	enc.SetIndent(2)
	if err := enc.Encode(data); err != nil {
		return TidyResult{Path: path}, fmt.Errorf("marshaling YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return TidyResult{Path: path}, fmt.Errorf("closing YAML encoder: %w", err)
	}
	tidied := buf.Bytes()

	changed := !bytes.Equal(original, tidied)
	if changed && !dryRun {
		if err := os.WriteFile(path, tidied, 0o644); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing file: %w", err)
		}
	}

	return TidyResult{Path: path, Changed: changed, Original: original, Tidied: tidied}, nil
}

func tidyCSV(path string, dryRun bool, options *config.CSVOptions) (TidyResult, error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("reading file: %w", err)
	}

	reader := csv.NewReader(bytes.NewReader(original))
	reader.Comma = options.Rune()
	records, err := reader.ReadAll()
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("parsing CSV: %w", err)
	}

	if len(records) == 0 {
		return TidyResult{Path: path, Changed: false}, nil
	}

	headers := records[0]
	if err := config.CSVHeaders(headers); err != nil {
		return TidyResult{Path: path}, err
	}

	// Build sorted column index
	type colInfo struct {
		name    string
		origIdx int
	}
	cols := make([]colInfo, len(headers))
	for i, h := range headers {
		cols[i] = colInfo{name: h, origIdx: i}
	}
	sort.SliceStable(cols, func(i, j int) bool {
		return cols[i].name < cols[j].name
	})

	// Reorder all rows according to sorted columns
	sorted := make([][]string, len(records))
	for i, row := range records {
		newRow := make([]string, len(cols))
		for j, c := range cols {
			if c.origIdx < len(row) {
				newRow[j] = row[c.origIdx]
			}
		}
		sorted[i] = newRow
	}

	buf := &bytes.Buffer{}
	writer := csv.NewWriter(buf)
	writer.Comma = options.Rune()
	for _, row := range sorted {
		// A blank record would be skipped on re-read. Preserve one empty cell,
		// matching CSV export's encoding.
		if len(row) == 1 && row[0] == "" {
			writer.Flush()
			if err := writer.Error(); err != nil {
				return TidyResult{Path: path}, fmt.Errorf("writing CSV: %w", err)
			}
			buf.WriteString("\"\"\n")
		} else if err := writer.Write(row); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing CSV: %w", err)
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return TidyResult{Path: path}, fmt.Errorf("writing CSV: %w", err)
	}
	tidied := buf.Bytes()

	changed := !bytes.Equal(original, tidied)
	if changed && !dryRun {
		if err := os.WriteFile(path, tidied, 0o644); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing file: %w", err)
		}
	}

	return TidyResult{Path: path, Changed: changed, Original: original, Tidied: tidied}, nil
}

func tidyHCL(path string, dryRun bool) (TidyResult, error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("reading file: %w", err)
	}
	tidied, err := hcldata.Format(original, path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("parsing HCL: %w", err)
	}
	changed := !bytes.Equal(original, tidied)
	if changed && !dryRun {
		if err := os.WriteFile(path, tidied, 0o644); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing file: %w", err)
		}
	}
	return TidyResult{Path: path, Changed: changed, Original: original, Tidied: tidied}, nil
}

func tidyTOML(path string, dryRun bool) (TidyResult, error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("reading file: %w", err)
	}
	tidied, err := tomldata.Format(original, path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("parsing TOML: %w", err)
	}
	changed := !bytes.Equal(original, tidied)
	if changed && !dryRun {
		if err := os.WriteFile(path, tidied, 0o644); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing file: %w", err)
		}
	}
	return TidyResult{Path: path, Changed: changed, Original: original, Tidied: tidied}, nil
}

func tidyJSONL(path string, dryRun bool) (TidyResult, error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("reading file: %w", err)
	}
	tidied, err := jsonldata.Format(original)
	if err != nil {
		return TidyResult{Path: path}, fmt.Errorf("parsing JSONL/NDJSON: %w", err)
	}
	changed := !bytes.Equal(original, tidied)
	if changed && !dryRun {
		if err := os.WriteFile(path, tidied, 0o644); err != nil {
			return TidyResult{Path: path}, fmt.Errorf("writing file: %w", err)
		}
	}
	return TidyResult{Path: path, Changed: changed, Original: original, Tidied: tidied}, nil
}
