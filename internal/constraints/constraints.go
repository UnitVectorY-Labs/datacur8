package constraints

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/UnitVectorY-Labs/datacur8/internal/config"
	"github.com/UnitVectorY-Labs/datacur8/internal/selector"
)

// Item represents a parsed data item with its metadata.
type Item struct {
	TypeName     string
	FilePath     string
	Data         any               // The parsed data (map[string]any)
	PathCaptures map[string]string // Captured path segments
	RowIndex     int               // Zero-based CSV row; -1 for other formats
	LineNumber   int               // One-based JSONL/NDJSON line; 0 otherwise
}

// Error represents a constraint violation.
type Error struct {
	ConstraintID   string
	ConstraintType string
	TypeName       string
	FilePath       string
	Message        string
	RowIndex       int // -1 if not applicable
	LineNumber     int // 0 if not applicable
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.LineNumber > 0 {
		return fmt.Sprintf("[%s] %s %s (line %d): %s", e.TypeName, e.ConstraintType, e.FilePath, e.LineNumber, e.Message)
	}
	if e.RowIndex >= 0 {
		return fmt.Sprintf("[%s] %s %s (row %d): %s", e.TypeName, e.ConstraintType, e.FilePath, e.RowIndex, e.Message)
	}
	return fmt.Sprintf("[%s] %s %s: %s", e.TypeName, e.ConstraintType, e.FilePath, e.Message)
}

// Evaluate evaluates all constraints across all items.
// items is a map from type name to slice of items.
// Returns errors sorted deterministically.
func Evaluate(items map[string][]Item, typeDefs []config.TypeDef) []Error {
	var errs []Error

	for _, td := range typeDefs {
		typeItems := items[td.Name]
		for ci, cd := range td.Constraints {
			constraintID := cd.ID
			if constraintID == "" {
				constraintID = fmt.Sprintf("#%d", ci)
			}
			var ces []Error
			switch cd.Type {
			case "unique":
				ces = evalUnique(td.Name, constraintID, cd, typeItems)
			case "foreign_key":
				ces = evalForeignKey(td.Name, constraintID, cd, typeItems, items)
			case "path_equals_attr":
				ces = evalPathEqualsAttr(td.Name, constraintID, cd, typeItems)
			}
			errs = append(errs, ces...)
		}
	}

	sort.Slice(errs, func(i, j int) bool {
		if errs[i].TypeName != errs[j].TypeName {
			return errs[i].TypeName < errs[j].TypeName
		}
		if errs[i].ConstraintID != errs[j].ConstraintID {
			return errs[i].ConstraintID < errs[j].ConstraintID
		}
		if errs[i].FilePath != errs[j].FilePath {
			return errs[i].FilePath < errs[j].FilePath
		}
		if errs[i].LineNumber != errs[j].LineNumber {
			return errs[i].LineNumber < errs[j].LineNumber
		}
		if errs[i].RowIndex != errs[j].RowIndex {
			return errs[i].RowIndex < errs[j].RowIndex
		}
		return errs[i].Message < errs[j].Message
	})

	return errs
}

// normalizeKey converts a value to a string key for comparison.
func normalizeKey(v any, caseSensitive bool) string {
	var s string
	switch n := v.(type) {
	case float64:
		// Canonicalize negative zero to match integer zero.
		if n == 0 {
			n = 0
		}
		s = strconv.FormatFloat(n, 'f', -1, 64)
	case float32:
		if n == 0 {
			n = 0
		}
		s = strconv.FormatFloat(float64(n), 'f', -1, 32)
	default:
		s = fmt.Sprint(v)
	}
	if !caseSensitive {
		s = strings.ToLower(s)
	}
	return s
}

// evalUnique checks the "unique" constraint.
func evalUnique(typeName, constraintID string, cd config.ConstraintDef, items []Item) []Error {
	sel, err := selector.Parse(cd.Key)
	if err != nil {
		return []Error{{
			ConstraintID:   constraintID,
			ConstraintType: "unique",
			TypeName:       typeName,
			FilePath:       "",
			Message:        fmt.Sprintf("invalid selector %q: %v", cd.Key, err),
			RowIndex:       -1,
		}}
	}

	caseSensitive := cd.IsCaseSensitive()
	if cd.Scope == "type" || cd.Scope == "" {
		return evalUniqueTypeScope(typeName, constraintID, cd, sel, caseSensitive, items)
	}

	// Explicit item scope checks uniqueness within each item.
	return evalUniqueItemScope(typeName, constraintID, cd, sel, caseSensitive, items)
}

// evalUniqueTypeScope enforces uniqueness of every selected value across all items of the type.
func evalUniqueTypeScope(typeName, constraintID string, cd config.ConstraintDef, sel *selector.Selector, caseSensitive bool, items []Item) []Error {
	type seen struct {
		filePath   string
		rowIndex   int
		lineNumber int
	}
	index := make(map[string][]seen)

	for _, item := range items {
		vals, _ := sel.Evaluate(item.Data)
		for _, value := range vals {
			key := normalizeKey(value, caseSensitive)
			index[key] = append(index[key], seen{filePath: item.FilePath, rowIndex: item.RowIndex, lineNumber: item.LineNumber})
		}
	}

	var errs []Error
	for key, entries := range index {
		if len(entries) < 2 {
			continue
		}
		for _, e := range entries {
			errs = append(errs, Error{
				ConstraintID:   constraintID,
				ConstraintType: "unique",
				TypeName:       typeName,
				FilePath:       e.filePath,
				Message:        fmt.Sprintf("duplicate value %q for key %s", key, cd.Key),
				RowIndex:       e.rowIndex,
				LineNumber:     e.lineNumber,
			})
		}
	}

	return errs
}

// evalUniqueItemScope enforces uniqueness within each individual item.
func evalUniqueItemScope(typeName, constraintID string, cd config.ConstraintDef, sel *selector.Selector, caseSensitive bool, items []Item) []Error {
	var errs []Error

	for _, item := range items {
		vals, _ := sel.Evaluate(item.Data)
		seen := make(map[string]bool)
		for _, v := range vals {
			key := normalizeKey(v, caseSensitive)
			if seen[key] {
				errs = append(errs, Error{
					ConstraintID:   constraintID,
					ConstraintType: "unique",
					TypeName:       typeName,
					FilePath:       item.FilePath,
					Message:        fmt.Sprintf("duplicate value %q for key %s within item", key, cd.Key),
					RowIndex:       item.RowIndex,
					LineNumber:     item.LineNumber,
				})
			}
			seen[key] = true
		}
	}

	return errs
}

// evalForeignKey checks the "foreign_key" constraint.
func evalForeignKey(typeName, constraintID string, cd config.ConstraintDef, items []Item, allItems map[string][]Item) []Error {
	if cd.References == nil {
		return []Error{{
			ConstraintID:   constraintID,
			ConstraintType: "foreign_key",
			TypeName:       typeName,
			FilePath:       "",
			Message:        "missing references definition",
			RowIndex:       -1,
		}}
	}

	keySel, err := selector.Parse(cd.Key)
	if err != nil {
		return []Error{{
			ConstraintID:   constraintID,
			ConstraintType: "foreign_key",
			TypeName:       typeName,
			FilePath:       "",
			Message:        fmt.Sprintf("invalid key selector %q: %v", cd.Key, err),
			RowIndex:       -1,
		}}
	}

	refSel, err := selector.Parse(cd.References.Key)
	if err != nil {
		return []Error{{
			ConstraintID:   constraintID,
			ConstraintType: "foreign_key",
			TypeName:       typeName,
			FilePath:       "",
			Message:        fmt.Sprintf("invalid references.key selector %q: %v", cd.References.Key, err),
			RowIndex:       -1,
		}}
	}

	caseSensitive := cd.IsCaseSensitive()

	// Build lookup index from every selected value in the referenced type
	refItems := allItems[cd.References.Type]
	refIndex := make(map[string]bool)
	for _, ri := range refItems {
		vals, _ := refSel.Evaluate(ri.Data)
		for _, value := range vals {
			refIndex[normalizeKey(value, caseSensitive)] = true
		}
	}

	var errs []Error
	for _, item := range items {
		vals, _ := keySel.Evaluate(item.Data)
		for _, value := range vals {
			key := normalizeKey(value, caseSensitive)
			if !refIndex[key] {
				errs = append(errs, Error{
					ConstraintID:   constraintID,
					ConstraintType: "foreign_key",
					TypeName:       typeName,
					FilePath:       item.FilePath,
					Message:        fmt.Sprintf("foreign key %q not found in %s.%s", key, cd.References.Type, cd.References.Key),
					RowIndex:       item.RowIndex,
					LineNumber:     item.LineNumber,
				})
			}
		}
	}

	return errs
}

// evalPathEqualsAttr checks the "path_equals_attr" constraint.
func evalPathEqualsAttr(typeName, constraintID string, cd config.ConstraintDef, items []Item) []Error {
	if cd.References == nil {
		return []Error{{
			ConstraintID:   constraintID,
			ConstraintType: "path_equals_attr",
			TypeName:       typeName,
			FilePath:       "",
			Message:        "missing references definition",
			RowIndex:       -1,
		}}
	}

	attrSel, err := selector.Parse(cd.References.Key)
	if err != nil {
		return []Error{{
			ConstraintID:   constraintID,
			ConstraintType: "path_equals_attr",
			TypeName:       typeName,
			FilePath:       "",
			Message:        fmt.Sprintf("invalid references.key selector %q: %v", cd.References.Key, err),
			RowIndex:       -1,
		}}
	}

	caseSensitive := cd.IsCaseSensitive()

	var errs []Error
	for _, item := range items {
		pathVal, ok := resolvePathSelector(cd.PathSelector, item.PathCaptures)
		if !ok {
			errs = append(errs, Error{
				ConstraintID:   constraintID,
				ConstraintType: "path_equals_attr",
				TypeName:       typeName,
				FilePath:       item.FilePath,
				Message:        fmt.Sprintf("path_selector %q not found in path captures", cd.PathSelector),
				RowIndex:       item.RowIndex,
				LineNumber:     item.LineNumber,
			})
			continue
		}

		vals, _ := attrSel.Evaluate(item.Data)
		if len(vals) == 0 {
			errs = append(errs, Error{
				ConstraintID:   constraintID,
				ConstraintType: "path_equals_attr",
				TypeName:       typeName,
				FilePath:       item.FilePath,
				Message:        fmt.Sprintf("attribute selector %s resolved to no values", cd.References.Key),
				RowIndex:       item.RowIndex,
				LineNumber:     item.LineNumber,
			})
			continue
		}
		if len(vals) > 1 {
			errs = append(errs, Error{
				ConstraintID:   constraintID,
				ConstraintType: "path_equals_attr",
				TypeName:       typeName,
				FilePath:       item.FilePath,
				Message:        fmt.Sprintf("attribute selector %s resolved to multiple values; expected scalar", cd.References.Key),
				RowIndex:       item.RowIndex,
				LineNumber:     item.LineNumber,
			})
			continue
		}

		attrVal := normalizeKey(vals[0], caseSensitive)
		pv := pathVal
		if !caseSensitive {
			pv = strings.ToLower(pv)
		}

		if pv != attrVal {
			errs = append(errs, Error{
				ConstraintID:   constraintID,
				ConstraintType: "path_equals_attr",
				TypeName:       typeName,
				FilePath:       item.FilePath,
				Message:        fmt.Sprintf("path value %q does not match attribute value %q", pathVal, normalizeKey(vals[0], true)),
				RowIndex:       item.RowIndex,
				LineNumber:     item.LineNumber,
			})
		}
	}

	return errs
}

// resolvePathSelector extracts the value from path captures for the given path_selector.
func resolvePathSelector(pathSelector string, captures map[string]string) (string, bool) {
	// Built-in selectors: path.file, path.parent, path.ext
	// Custom captures: path.<capture_name> maps to captures[<capture_name>]
	// All are stored in captures with the full key (e.g., "path.file")
	v, ok := captures[pathSelector]
	return v, ok
}
