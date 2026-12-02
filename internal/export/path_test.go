package export

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UnitVectorY-Labs/datacur8/internal/config"
)

func TestExportConfinedAndAtomic(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside.json", filepath.Join(outside, "absolute.json"), "escape/nested/out.json"} {
		results, errs := Export(nil, []config.TypeDef{{Name: "items", Output: &config.OutputDef{Path: path, Format: "json"}}}, root)
		if len(results) != 0 || len(errs) != 1 {
			t.Fatalf("%s: results=%v errors=%v", path, results, errs)
		}
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatalf("wrote outside root: %v", entries)
	}
	// Replacement unlinks a destination symlink instead of modifying its target.
	target := filepath.Join(outside, "keep.json")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "out.json")); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(root, "out.json", []byte("replacement")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "original" {
		t.Fatalf("modified symlink target: %s", got)
	}
	got, _ = os.ReadFile(filepath.Join(root, "out.json"))
	if string(got) != "replacement" {
		t.Fatalf("missing replacement: %s", got)
	}
	if err := os.Chmod(filepath.Join(root, "out.json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(root, "out.json", []byte("updated")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "out.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("destination permissions changed: %v, %v", info, err)
	}
	// Rename failure preserves the prior destination and cleans staged files.
	if err := os.Mkdir(filepath.Join(root, "directory"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(root, "directory", []byte("bad")); err == nil {
		t.Fatal("replaced directory")
	}
	entries, _ = os.ReadDir(root)
	for _, entry := range entries {
		if len(entry.Name()) > 10 && entry.Name()[:10] == ".datacur8-" {
			t.Fatalf("leaked staged file: %s", entry.Name())
		}
	}
}
