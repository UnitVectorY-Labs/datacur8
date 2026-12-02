package tests

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCLIOutputAndWorkspace(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		for _, tc := range []struct {
			name string
			args []string
			code int
			diff bool
		}{
			{"validate", []string{"validate"}, 0, false},
			{"config", []string{"validate", "--config-only"}, 0, false},
			{"export", []string{"export"}, 0, false},
			{"tidy-check", []string{"tidy"}, 5, true},
			{"tidy-write", []string{"tidy", "--write"}, 0, false},
			{"usage", []string{"tidy", "--unknown"}, 1, false},
			{"positional", []string{"validate", "unexpected"}, 1, false},
		} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				copyDir(t, filepath.Join(testsDir(), "tidy_json"), root)
				nested := filepath.Join(root, "nested")
				if err := os.Mkdir(nested, 0755); err != nil {
					t.Fatal(err)
				}
				args := append(append([]string{}, tc.args...), "--format", format, "-C", "..")
				cmd := exec.Command(binaryPath, args...)
				cmd.Dir = nested
				var stdout, stderr strings.Builder
				cmd.Stdout = &stdout
				cmd.Stderr = &stderr
				err := cmd.Run()
				code := 0
				if err != nil {
					e, ok := err.(*exec.ExitError)
					if !ok {
						t.Fatal(err)
					}
					code = e.ExitCode()
				}
				if code != tc.code {
					t.Fatalf("code %d want %d: %s / %s", code, tc.code, stdout.String(), stderr.String())
				}
				if stderr.Len() != 0 {
					t.Fatalf("structured stderr: %s", stderr.String())
				}
				var entries []struct {
					Level string `json:"level" yaml:"level"`
					Diff  string `json:"diff" yaml:"diff"`
				}
				if format == "json" {
					err = json.Unmarshal([]byte(stdout.String()), &entries)
				} else {
					err = yaml.Unmarshal([]byte(stdout.String()), &entries)
				}
				if err != nil || strings.TrimSpace(stdout.String()) == "" {
					t.Fatalf("invalid output %q: %v", stdout.String(), err)
				}
				foundDiff := false
				for _, e := range entries {
					if e.Diff != "" {
						foundDiff = true
						if strings.Contains(e.Diff, "\x1b[") {
							t.Fatal("ANSI in structured diff")
						}
					}
				}
				if foundDiff != tc.diff {
					t.Fatalf("diff=%v want %v: %s", foundDiff, tc.diff, stdout.String())
				}
			})
		}
	}
}

func TestCLINoColor(t *testing.T) {
	for _, args := range [][]string{{"tidy"}, {"tidy", "--no-color"}} {
		cmd := exec.Command(binaryPath, args...)
		cmd.Dir = filepath.Join(testsDir(), "tidy_json")
		cmd.Env = append(os.Environ(), "NO_COLOR=1")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatal("expected diff exit")
		}
		if strings.Contains(string(out), "\x1b[") || !strings.Contains(string(out), "diff --git") {
			t.Fatalf("unexpected diff: %s", out)
		}
	}
}

func TestCLITypeTargetingWrites(t *testing.T) {
	for _, command := range []string{"export", "tidy"} {
		t.Run(command, func(t *testing.T) {
			root := t.TempDir()
			copyDir(t, filepath.Join(testsDir(), "cli_type_selected"), root)
			configPath := filepath.Join(root, ".datacur8")
			raw, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			// Configure an output for each type to prove only the selected one is written.
			cfg := strings.ReplaceAll(string(raw), "    schema:", "    output:\n      path: out/items.json\n      format: json\n    schema:")
			at := strings.Index(cfg, "name: unrelated")
			cfg = cfg[:at] + strings.Replace(cfg[at:], "out/items.json", "out/unrelated.json", 1)
			if err = os.WriteFile(configPath, []byte(cfg), 0644); err != nil {
				t.Fatal(err)
			}
			goodPath := filepath.Join(root, "good.json")
			if err = os.WriteFile(goodPath, []byte("{\"x\":1}\n"), 0644); err != nil {
				t.Fatal(err)
			}
			args := []string{command, "--root", root, "--type", "selected", "--format", "json"}
			if command == "tidy" {
				args = append(args, "--write")
			}
			cmd := exec.Command(binaryPath, args...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			bad, err := os.ReadFile(filepath.Join(root, "bad.json"))
			if err != nil || string(bad) != "broken\n" {
				t.Fatalf("unselected file changed: %q / %v", bad, err)
			}
			if _, err = os.Stat(filepath.Join(root, "out", "unrelated.json")); !os.IsNotExist(err) {
				t.Fatalf("unselected output written: %v", err)
			}
			if command == "export" {
				if _, err = os.Stat(filepath.Join(root, "out", "items.json")); err != nil {
					t.Fatal(err)
				}
			}
			if command == "tidy" {
				good, err := os.ReadFile(goodPath)
				if err != nil || !strings.Contains(string(good), "  \"x\": 1") {
					t.Fatalf("selected file not tidied: %q / %v", good, err)
				}
			}
		})
	}
}

func TestCLITypeForeignKeyDependencies(t *testing.T) {
	root := t.TempDir()
	cfg := `version: "0.0.0"
types:
  - name: child
    input: json
    match: {include: ['^child.json$']}
    schema: {type: object, required: [parent], properties: {parent: {type: string}}}
    constraints:
      - type: foreign_key
        key: $.parent
        references: {type: parent, key: $.id}
  - name: parent
    input: json
    match: {include: ['^parent.json$']}
    schema: {type: object, required: [id, grand], properties: {id: {type: string}, grand: {type: string}}}
    constraints:
      - type: foreign_key
        key: $.grand
        references: {type: grand, key: $.id}
  - name: grand
    input: json
    match: {include: ['^grand.json$']}
    schema: {type: object, required: [id], properties: {id: {type: string}}}
    constraints:
      - type: foreign_key
        key: $.parent
        references: {type: parent, key: $.id}
  - name: unrelated
    input: json
    match: {include: ['^unrelated.json$']}
    schema: {type: object}
`
	for name, body := range map[string]string{".datacur8": cfg, "child.json": `{"parent":"p"}`, "parent.json": `{"id":"p","grand":"g"}`, "grand.json": `{"id":"g","parent":"p"}`, "unrelated.json": "broken"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, grand string
		code        int
	}{{"cycle", `{"id":"g","parent":"p"}`, 0}, {"transitive-schema-error", `{"id":5,"parent":"p"}`, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(root, "grand.json"), []byte(tc.grand), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binaryPath, "validate", "--root", root, "--type", "child", "--format", "json")
			out, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				e, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatal(err)
				}
				code = e.ExitCode()
			}
			if code != tc.code {
				t.Fatalf("code=%d want %d: %s", code, tc.code, out)
			}
			if strings.Contains(string(out), "unrelated") {
				t.Fatalf("unrelated errors reported: %s", out)
			}
			if tc.code != 0 && !strings.Contains(string(out), `"type": "grand"`) {
				t.Fatalf("missing dependency schema error: %s", out)
			}
		})
	}
}
