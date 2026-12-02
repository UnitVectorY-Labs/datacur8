package export

import (
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UnitVectorY-Labs/datacur8/internal/config"
	"github.com/UnitVectorY-Labs/datacur8/internal/hcldata"
	"github.com/UnitVectorY-Labs/datacur8/internal/tomldata"
	"gopkg.in/yaml.v3"
)

// ExportResult tracks what was exported
type ExportResult struct {
	TypeName string
	Path     string
	Format   string
	Count    int // number of items exported
}

// Export writes validated items to their configured output files.
// items is a map from type name to ordered slice of parsed data items ([]any where each is map[string]any)
// typeDefs contains the type definitions with output config
// rootDir is the base directory for resolving output paths
// Returns results and any errors
func Export(items map[string][]any, typeDefs []config.TypeDef, rootDir string) ([]ExportResult, []error) {
	var results []ExportResult
	var errs []error

	for _, td := range typeDefs {
		if td.Output == nil {
			continue
		}

		data := items[td.Name]

		relPath, err := config.NormalizeOutputPath(td.Output.Path)
		if err != nil {
			errs = append(errs, fmt.Errorf("output path for %s: %w", td.Name, err))
			continue
		}
		outPath := filepath.Join(rootDir, filepath.FromSlash(relPath))

		format := strings.ToLower(td.Output.Format)

		var content []byte

		switch format {
		case "json":
			content, err = marshalJSON(td.Name, data)
		case "yaml":
			content, err = marshalYAML(td.Name, data)
		case "toml":
			content, err = tomldata.Marshal(td.Name, data)
		case "hcl":
			content, err = hcldata.Marshal(td.Name, data)
		case "csv":
			content, err = marshalCSV(td.Schema, data, td.Output.CSV)
		case "jsonl", "ndjson":
			content, err = marshalJSONL(data)
		default:
			errs = append(errs, fmt.Errorf("unsupported output format %q for type %s", td.Output.Format, td.Name))
			continue
		}

		if err != nil {
			errs = append(errs, fmt.Errorf("marshaling %s output for type %s: %w", format, td.Name, err))
			continue
		}

		if err := writeAtomic(rootDir, filepath.FromSlash(relPath), content); err != nil {
			errs = append(errs, fmt.Errorf("writing output file for %s: %w", td.Name, err))
			continue
		}

		results = append(results, ExportResult{
			TypeName: td.Name,
			Path:     outPath,
			Format:   format,
			Count:    len(data),
		})
	}

	return results, errs
}

func marshalJSON(typeName string, data []any) ([]byte, error) {
	if data == nil {
		data = []any{}
	}
	wrapper := map[string]any{typeName: data}
	out, err := json.Marshal(wrapper, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	return out, nil
}

func marshalYAML(typeName string, data []any) ([]byte, error) {
	if data == nil {
		data = []any{}
	}
	wrapper := map[string]any{typeName: data}
	out, err := yaml.Marshal(wrapper)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func marshalJSONL(data []any) ([]byte, error) {
	var buf []byte
	for _, item := range data {
		line, err := json.Marshal(item, json.Deterministic(true))
		if err != nil {
			return nil, err
		}
		buf = append(buf, line...)
		buf = append(buf, '\n')
	}
	return buf, nil
}

// writeAtomic stages the complete output in the destination directory before
// replacing it. Root operations confine both directory creation and writes,
// including paths containing symlinks, to the repository.
func writeAtomic(rootDir, path string, content []byte) error {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	dir, err := root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	mode := os.FileMode(0o644)
	if info, err := dir.Lstat(filepath.Base(path)); err == nil && info.Mode().IsRegular() {
		mode = info.Mode().Perm()
	}
	temp := ".datacur8-" + rand.Text()
	file, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer dir.Remove(temp)
	if _, err := file.Write(content); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return dir.Rename(temp, filepath.Base(path))
}
