package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestParseFilter(t *testing.T) {
	tests := []struct {
		name    string
		filter  string
		wantErr bool
		stages  int
		tokens  int // tokens in first stage
	}{
		{name: "identity", filter: ".", stages: 1, tokens: 1},
		{name: "single key", filter: ".name", stages: 1, tokens: 1},
		{name: "nested key", filter: ".user.name", stages: 1, tokens: 2},
		{name: "array index", filter: ".[0]", stages: 1, tokens: 1},
		{name: "key then index", filter: ".items.[0]", stages: 1, tokens: 2},
		{name: "key then index no dot", filter: ".items[0]", stages: 1, tokens: 2},
		{name: "deep nesting", filter: ".a.b.c.d", stages: 1, tokens: 4},
		{name: "index then key", filter: ".[0].name", stages: 1, tokens: 2},
		// Tier 2: iterator
		{name: "iterator", filter: ".[]", stages: 1, tokens: 1},
		{name: "key then iterator", filter: ".items[]", stages: 1, tokens: 2},
		{name: "iterator then key", filter: ".[].name", stages: 1, tokens: 2},
		// Tier 2: pipe
		{name: "pipe two stages", filter: ".a | .b", stages: 2, tokens: 1},
		{name: "pipe three stages", filter: ".a | .b | .c", stages: 3, tokens: 1},
		{name: "pipe with iterator", filter: ".[] | .name", stages: 2, tokens: 1},
		{name: "pipe with identity", filter: ". | .name", stages: 2, tokens: 1},
		// Tier 2: length function
		{name: "length function", filter: "length", stages: 1, tokens: 1},
		{name: "pipe to length", filter: ". | length", stages: 2, tokens: 1},
		{name: "key pipe length", filter: ".items | length", stages: 2, tokens: 1},
		// Errors
		{name: "no leading dot", filter: "name", wantErr: true},
		{name: "unclosed bracket", filter: ".[0", wantErr: true},
		{name: "non-numeric index", filter: ".[abc]", wantErr: true},
		{name: "empty key", filter: "..", wantErr: true},
		{name: "empty pipe stage leading", filter: "| .name", wantErr: true},
		{name: "empty pipe stage trailing", filter: ".name |", wantErr: true},
		{name: "empty pipe stage middle", filter: ".a | | .b", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stages, err := parseFilter(tt.filter)
			if tt.wantErr {
				if err == nil {
					t.Errorf("expected error for filter %q", tt.filter)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(stages) != tt.stages {
				t.Errorf("got %d stages, want %d", len(stages), tt.stages)
			}
			if len(stages[0]) != tt.tokens {
				t.Errorf("first stage: got %d tokens, want %d", len(stages[0]), tt.tokens)
			}
		})
	}
}

func TestApplyFilter(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		// Normal cases (Tier 1)
		{
			name:   "identity returns full object",
			json:   `{"name":"alice","age":30}`,
			filter: ".",
			want:   "{\n  \"age\": 30,\n  \"name\": \"alice\"\n}\n",
		},
		{
			name:   "simple key access",
			json:   `{"name":"alice","age":30}`,
			filter: ".name",
			want:   "\"alice\"\n",
		},
		{
			name:   "numeric value",
			json:   `{"name":"alice","age":30}`,
			filter: ".age",
			want:   "30\n",
		},
		{
			name:   "nested key access",
			json:   `{"user":{"name":"bob","role":"admin"}}`,
			filter: ".user.name",
			want:   "\"bob\"\n",
		},
		{
			name:   "array index",
			json:   `[1,2,3]`,
			filter: ".[1]",
			want:   "2\n",
		},
		{
			name:   "array first element",
			json:   `["a","b","c"]`,
			filter: ".[0]",
			want:   "\"a\"\n",
		},
		{
			name:   "key then array index",
			json:   `{"items":[10,20,30]}`,
			filter: ".items[1]",
			want:   "20\n",
		},
		{
			name:   "nested object in array",
			json:   `{"users":[{"name":"alice"},{"name":"bob"}]}`,
			filter: ".users[1].name",
			want:   "\"bob\"\n",
		},
		{
			name:   "boolean value",
			json:   `{"active":true}`,
			filter: ".active",
			want:   "true\n",
		},
		{
			name:   "null value",
			json:   `{"val":null}`,
			filter: ".val",
			want:   "null\n",
		},
		{
			name:   "missing key returns null",
			json:   `{"name":"alice"}`,
			filter: ".missing",
			want:   "null\n",
		},
		{
			name:   "out of range index returns null",
			json:   `[1,2,3]`,
			filter: ".[10]",
			want:   "null\n",
		},
		{
			name:   "negative index",
			json:   `[1,2,3]`,
			filter: ".[-1]",
			want:   "3\n",
		},
		{
			name:   "deeply nested",
			json:   `{"a":{"b":{"c":{"d":"deep"}}}}`,
			filter: ".a.b.c.d",
			want:   "\"deep\"\n",
		},
		{
			name:   "multibyte key",
			json:   `{"名前":"太郎","年齢":25}`,
			filter: ".名前",
			want:   "\"太郎\"\n",
		},
		{
			name:   "float value",
			json:   `{"pi":3.14}`,
			filter: ".pi",
			want:   "3.14\n",
		},
		{
			name:   "empty object",
			json:   `{}`,
			filter: ".key",
			want:   "null\n",
		},
		{
			name:   "empty array",
			json:   `[]`,
			filter: ".[0]",
			want:   "null\n",
		},
		{
			name:   "nested array access",
			json:   `[[1,2],[3,4]]`,
			filter: ".[1][0]",
			want:   "3\n",
		},
		{
			name:   "string with special chars",
			json:   `{"msg":"hello \"world\""}`,
			filter: ".msg",
			want:   "\"hello \\\"world\\\"\"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestIterator(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		{
			name:   "iterate array",
			json:   `[1,2,3]`,
			filter: ".[]",
			want:   "1\n2\n3\n",
		},
		{
			name:   "iterate string array",
			json:   `["a","b","c"]`,
			filter: ".[]",
			want:   "\"a\"\n\"b\"\n\"c\"\n",
		},
		{
			name:   "iterate object values sorted by key",
			json:   `{"b":2,"a":1}`,
			filter: ".[]",
			want:   "1\n2\n",
		},
		{
			name:   "iterate nested array via key",
			json:   `{"items":[10,20,30]}`,
			filter: ".items[]",
			want:   "10\n20\n30\n",
		},
		{
			name:   "iterate then access key",
			json:   `[{"name":"alice"},{"name":"bob"}]`,
			filter: ".[].name",
			want:   "\"alice\"\n\"bob\"\n",
		},
		{
			name:   "iterate with pipe",
			json:   `[{"id":1},{"id":2}]`,
			filter: ".[] | .id",
			want:   "1\n2\n",
		},
		{
			name:   "key pipe iterate pipe key",
			json:   `{"users":[{"name":"alice"},{"name":"bob"}]}`,
			filter: ".users | .[] | .name",
			want:   "\"alice\"\n\"bob\"\n",
		},
		{
			name:   "empty array iteration",
			json:   `[]`,
			filter: ".[]",
			want:   "",
		},
		{
			name:   "empty object iteration",
			json:   `{}`,
			filter: ".[]",
			want:   "",
		},
		{
			name:   "iterate array of arrays",
			json:   `[[1,2],[3,4]]`,
			filter: ".[]",
			want:   "[\n  1,\n  2\n]\n[\n  3,\n  4\n]\n",
		},
		{
			name:   "nested iterate",
			json:   `[[1,2],[3]]`,
			filter: ".[] | .[]",
			want:   "1\n2\n3\n",
		},
		{
			name:   "iterate multibyte values",
			json:   `["あ","い","う"]`,
			filter: ".[]",
			want:   "\"あ\"\n\"い\"\n\"う\"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestIteratorErrors(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
	}{
		{
			name:   "iterate over string",
			json:   `"hello"`,
			filter: ".[]",
		},
		{
			name:   "iterate over number",
			json:   `42`,
			filter: ".[]",
		},
		{
			name:   "iterate over boolean",
			json:   `true`,
			filter: ".[]",
		},
		{
			name:   "iterate over null",
			json:   `null`,
			filter: ".[]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, _ := runFilter(t, tt.filter, tt.json)
			if code != 1 {
				t.Errorf("expected exit code 1, got %d", code)
			}
		})
	}
}

func TestLength(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		{
			name:   "length of array",
			json:   `[1,2,3]`,
			filter: "length",
			want:   "3\n",
		},
		{
			name:   "length of empty array",
			json:   `[]`,
			filter: "length",
			want:   "0\n",
		},
		{
			name:   "length of object",
			json:   `{"a":1,"b":2,"c":3}`,
			filter: "length",
			want:   "3\n",
		},
		{
			name:   "length of empty object",
			json:   `{}`,
			filter: "length",
			want:   "0\n",
		},
		{
			name:   "length of string",
			json:   `"hello"`,
			filter: "length",
			want:   "5\n",
		},
		{
			name:   "length of multibyte string",
			json:   `"こんにちは"`,
			filter: "length",
			want:   "5\n",
		},
		{
			name:   "length of null",
			json:   `null`,
			filter: "length",
			want:   "0\n",
		},
		{
			name:   "length of number (absolute value)",
			json:   `-42`,
			filter: "length",
			want:   "42\n",
		},
		{
			name:   "length of positive number",
			json:   `3.14`,
			filter: "length",
			want:   "3.14\n",
		},
		{
			name:   "length via pipe",
			json:   `{"items":[1,2,3,4,5]}`,
			filter: ".items | length",
			want:   "5\n",
		},
		{
			name:   "length of each element",
			json:   `["ab","cde","f"]`,
			filter: ".[] | length",
			want:   "2\n3\n1\n",
		},
		{
			name:   "length of nested array via key",
			json:   `{"data":{"list":[1,2,3]}}`,
			filter: ".data.list | length",
			want:   "3\n",
		},
		{
			name:   "length of string with emoji",
			json:   `"hello🌍"`,
			filter: "length",
			want:   "6\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestLengthErrors(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
	}{
		{
			name:   "length of boolean",
			json:   `true`,
			filter: "length",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, _ := runFilter(t, tt.filter, tt.json)
			if code != 1 {
				t.Errorf("expected exit code 1, got %d", code)
			}
		})
	}
}

func TestPipe(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		{
			name:   "identity pipe key",
			json:   `{"name":"alice"}`,
			filter: ". | .name",
			want:   "\"alice\"\n",
		},
		{
			name:   "key pipe key",
			json:   `{"user":{"name":"bob"}}`,
			filter: ".user | .name",
			want:   "\"bob\"\n",
		},
		{
			name:   "three stage pipe",
			json:   `{"a":{"b":{"c":"deep"}}}`,
			filter: ".a | .b | .c",
			want:   "\"deep\"\n",
		},
		{
			name:   "pipe fan out then collect",
			json:   `[{"x":1},{"x":2},{"x":3}]`,
			filter: ".[] | .x",
			want:   "1\n2\n3\n",
		},
		{
			name:   "pipe with length after iterate",
			json:   `[{"items":[1,2]},{"items":[3,4,5]}]`,
			filter: ".[] | .items | length",
			want:   "2\n3\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestApplyFilterErrors(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
	}{
		{
			name:   "key access on array",
			json:   `[1,2,3]`,
			filter: ".name",
		},
		{
			name:   "index access on object",
			json:   `{"name":"alice"}`,
			filter: ".[0]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, _ := runFilter(t, tt.filter, tt.json)
			if code != 1 {
				t.Errorf("expected exit code 1, got %d", code)
			}
		})
	}
}

func TestInvalidJSON(t *testing.T) {
	code, _, stderr := runFilter(t, ".", "not json")
	if code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}
	if !strings.Contains(stderr, "invalid JSON") {
		t.Errorf("expected 'invalid JSON' in stderr, got %q", stderr)
	}
}

func TestEmptyInput(t *testing.T) {
	code, stdout, stderr := runFilter(t, ".", "")
	if code != 0 {
		t.Errorf("expected exit code 0 for empty input, got %d", code)
	}
	if stdout != "" || stderr != "" {
		t.Errorf("expected no output, got stdout %q, stderr %q", stdout, stderr)
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		stdin    string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{
			name:     "version flag",
			args:     []string{"--version"},
			wantCode: 0,
			wantOut:  "gf-jq version 0.1.0\n",
		},
		{
			name:     "missing filter",
			args:     []string{},
			wantCode: 2,
			wantErr:  "missing filter",
		},
		{
			name:     "stdin input",
			args:     []string{".name"},
			stdin:    `{"name":"test"}`,
			wantCode: 0,
			wantOut:  "\"test\"\n",
		},
		{
			name:     "stdin with hyphen",
			args:     []string{".x", "-"},
			stdin:    `{"x":42}`,
			wantCode: 0,
			wantOut:  "42\n",
		},
		{
			name:     "invalid filter",
			args:     []string{"name"},
			stdin:    `{}`,
			wantCode: 2,
			wantErr:  "invalid filter",
		},
		{
			name:     "pipe via stdin",
			args:     []string{".items | .[]"},
			stdin:    `{"items":[1,2,3]}`,
			wantCode: 0,
			wantOut:  "1\n2\n3\n",
		},
		{
			name:     "length via stdin",
			args:     []string{"length"},
			stdin:    `[1,2,3,4]`,
			wantCode: 0,
			wantOut:  "4\n",
		},
		{
			name:     "empty pipe stage error",
			args:     []string{".a | | .b"},
			stdin:    `{}`,
			wantCode: 2,
			wantErr:  "empty pipeline stage",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, strings.NewReader(tt.stdin), &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code: got %d, want %d (stderr: %s)", code, tt.wantCode, stderr.String())
			}
			if tt.wantOut != "" && stdout.String() != tt.wantOut {
				t.Errorf("stdout: got %q, want %q", stdout.String(), tt.wantOut)
			}
			if tt.wantErr != "" && !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr: got %q, want it to contain %q", stderr.String(), tt.wantErr)
			}
		})
	}
}

func TestRunWithFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "test.json")
	os.WriteFile(file, []byte(`{"items":[{"id":1},{"id":2}]}`), 0644)

	var stdout, stderr bytes.Buffer
	code := run([]string{".items[0].id", file}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	if stdout.String() != "1\n" {
		t.Errorf("got %q, want %q", stdout.String(), "1\n")
	}
}

func TestRunWithNonExistentFile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{".", "/nonexistent/file.json"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}
}

func TestRunMultipleFiles(t *testing.T) {
	dir := t.TempDir()
	file1 := filepath.Join(dir, "a.json")
	file2 := filepath.Join(dir, "b.json")
	os.WriteFile(file1, []byte(`{"v":1}`), 0644)
	os.WriteFile(file2, []byte(`{"v":2}`), 0644)

	var stdout, stderr bytes.Buffer
	code := run([]string{".v", file1, file2}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	if stdout.String() != "1\n2\n" {
		t.Errorf("got %q, want %q", stdout.String(), "1\n2\n")
	}
}

// TestRunContinuesAfterBadFile checks that later files are still read, and that their success
// does not hide an earlier failure.
func TestRunContinuesAfterBadFile(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	good := filepath.Join(dir, "good.json")
	for file, content := range map[string]string{broken: "{\"v\":1}\n{", good: `{"v":2}`} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name    string
		first   string
		wantOut string
		wantErr string
	}{
		{name: "broken JSON", first: broken, wantOut: "1\n2\n", wantErr: broken + ": value 2: invalid JSON"},
		{name: "stdin between files", first: "-", wantOut: "0\n2\n", wantErr: "(standard input): value 2"},
		{name: "missing file", first: filepath.Join(dir, "missing.json"), wantOut: "2\n", wantErr: "missing.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{".v", tt.first, good}, strings.NewReader("{\"v\":0}\n{"), &stdout, &stderr)
			if code != 1 {
				t.Errorf("exit code: got %d, want 1", code)
			}
			if stdout.String() != tt.wantOut {
				t.Errorf("stdout: got %q, want %q", stdout.String(), tt.wantOut)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr: got %q, want it to contain %q", stderr.String(), tt.wantErr)
			}
		})
	}
}

func TestLargeJSON(t *testing.T) {
	input := `{"data":{"nested":{"value":999}}}`
	code, stdout, _ := runFilter(t, ".data.nested.value", input)
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if strings.TrimSpace(stdout) != "999" {
		t.Errorf("got %q", stdout)
	}
}

func TestUnknownFunction(t *testing.T) {
	// "unknown" is not a valid function, but it starts without "." so parseFilter should reject it
	_, err := parseFilter("unknown")
	if err == nil {
		t.Fatal("expected error for unknown bare word")
	}
}

func TestKeys(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		{
			name:   "keys of object",
			json:   `{"b":2,"a":1,"c":3}`,
			filter: "keys",
			want:   "[\n  \"a\",\n  \"b\",\n  \"c\"\n]\n",
		},
		{
			name:   "keys of empty object",
			json:   `{}`,
			filter: "keys",
			want:   "[]\n",
		},
		{
			name:   "keys of array",
			json:   `["x","y","z"]`,
			filter: "keys",
			want:   "[\n  0,\n  1,\n  2\n]\n",
		},
		{
			name:   "keys of empty array",
			json:   `[]`,
			filter: "keys",
			want:   "[]\n",
		},
		{
			name:   "keys via pipe",
			json:   `{"data":{"x":1,"y":2}}`,
			filter: ".data | keys",
			want:   "[\n  \"x\",\n  \"y\"\n]\n",
		},
		{
			name:   "keys with multibyte keys",
			json:   `{"名前":"太郎","年齢":25}`,
			filter: "keys",
			want:   "[\n  \"名前\",\n  \"年齢\"\n]\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestKeysErrors(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
	}{
		{name: "keys of null", json: `null`, filter: "keys"},
		{name: "keys of string", json: `"hello"`, filter: "keys"},
		{name: "keys of number", json: `42`, filter: "keys"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, _ := runFilter(t, tt.filter, tt.json)
			if code != 1 {
				t.Errorf("expected exit code 1, got %d", code)
			}
		})
	}
}

func TestValues(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		{
			name:   "values of object sorted by key",
			json:   `{"b":2,"a":1,"c":3}`,
			filter: "values",
			want:   "[\n  1,\n  2,\n  3\n]\n",
		},
		{
			name:   "values of empty object",
			json:   `{}`,
			filter: "values",
			want:   "[]\n",
		},
		{
			name:   "values of array",
			json:   `[10,20,30]`,
			filter: "values",
			want:   "[\n  10,\n  20,\n  30\n]\n",
		},
		{
			name:   "values via pipe",
			json:   `{"data":{"x":1,"y":2}}`,
			filter: ".data | values",
			want:   "[\n  1,\n  2\n]\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestValuesErrors(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
	}{
		{name: "values of null", json: `null`, filter: "values"},
		{name: "values of string", json: `"hello"`, filter: "values"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, _ := runFilter(t, tt.filter, tt.json)
			if code != 1 {
				t.Errorf("expected exit code 1, got %d", code)
			}
		})
	}
}

func TestSelect(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		filter string
		want   string
	}{
		{
			name:   "select equal number",
			json:   `[{"name":"alice","age":30},{"name":"bob","age":25}]`,
			filter: `.[] | select(.age == 30)`,
			want:   "{\n  \"age\": 30,\n  \"name\": \"alice\"\n}\n",
		},
		{
			name:   "select greater than",
			json:   `[{"v":1},{"v":5},{"v":3}]`,
			filter: `.[] | select(.v > 2)`,
			want:   "{\n  \"v\": 5\n}\n{\n  \"v\": 3\n}\n",
		},
		{
			name:   "select less than",
			json:   `[{"v":1},{"v":5},{"v":3}]`,
			filter: `.[] | select(.v < 4)`,
			want:   "{\n  \"v\": 1\n}\n{\n  \"v\": 3\n}\n",
		},
		{
			name:   "select greater equal",
			json:   `[{"v":1},{"v":2},{"v":3}]`,
			filter: `.[] | select(.v >= 2)`,
			want:   "{\n  \"v\": 2\n}\n{\n  \"v\": 3\n}\n",
		},
		{
			name:   "select less equal",
			json:   `[{"v":1},{"v":2},{"v":3}]`,
			filter: `.[] | select(.v <= 2)`,
			want:   "{\n  \"v\": 1\n}\n{\n  \"v\": 2\n}\n",
		},
		{
			name:   "select not equal",
			json:   `[{"v":1},{"v":2},{"v":3}]`,
			filter: `.[] | select(.v != 2)`,
			want:   "{\n  \"v\": 1\n}\n{\n  \"v\": 3\n}\n",
		},
		{
			name:   "select string equal",
			json:   `[{"name":"alice"},{"name":"bob"},{"name":"alice"}]`,
			filter: `.[] | select(.name == "alice")`,
			want:   "{\n  \"name\": \"alice\"\n}\n{\n  \"name\": \"alice\"\n}\n",
		},
		{
			name:   "select truthiness true",
			json:   `[{"active":true,"name":"a"},{"active":false,"name":"b"},{"active":true,"name":"c"}]`,
			filter: `.[] | select(.active)`,
			want:   "{\n  \"active\": true,\n  \"name\": \"a\"\n}\n{\n  \"active\": true,\n  \"name\": \"c\"\n}\n",
		},
		{
			name:   "select truthiness null excluded",
			json:   `[{"v":1},{"v":null},{"v":3}]`,
			filter: `.[] | select(.v)`,
			want:   "{\n  \"v\": 1\n}\n{\n  \"v\": 3\n}\n",
		},
		{
			name:   "select none match",
			json:   `[{"v":1},{"v":2}]`,
			filter: `.[] | select(.v > 10)`,
			want:   "",
		},
		{
			name:   "select all match",
			json:   `[{"v":5},{"v":10}]`,
			filter: `.[] | select(.v > 0)`,
			want:   "{\n  \"v\": 5\n}\n{\n  \"v\": 10\n}\n",
		},
		{
			name:   "select with nested key",
			json:   `[{"user":{"role":"admin"}},{"user":{"role":"guest"}}]`,
			filter: `.[] | select(.user.role == "admin")`,
			want:   "{\n  \"user\": {\n    \"role\": \"admin\"\n  }\n}\n",
		},
		{
			name:   "select null comparison",
			json:   `[{"v":null},{"v":1}]`,
			filter: `.[] | select(.v == null)`,
			want:   "{\n  \"v\": null\n}\n",
		},
		{
			name:   "select then access key",
			json:   `[{"name":"alice","age":30},{"name":"bob","age":25}]`,
			filter: `.[] | select(.age > 28) | .name`,
			want:   "\"alice\"\n",
		},
		{
			name:   "select with multibyte string",
			json:   `[{"名前":"太郎"},{"名前":"花子"}]`,
			filter: `.[] | select(.名前 == "太郎")`,
			want:   "{\n  \"名前\": \"太郎\"\n}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.json)
			if code != 0 {
				t.Fatalf("exit code %d, stderr: %s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestSelectErrors(t *testing.T) {
	tests := []struct {
		name   string
		filter string
	}{
		{name: "empty select", filter: "select()"},
		{name: "invalid value in select", filter: `select(.x == abc)`},
		{name: "text after the value", filter: `select(.x == 1 and .y == 2)`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseFilter(tt.filter)
			if err == nil {
				t.Errorf("expected error for filter %q", tt.filter)
			}
		})
	}
}

func TestParseFilterTier3(t *testing.T) {
	tests := []struct {
		name    string
		filter  string
		wantErr bool
		stages  int
	}{
		{name: "keys function", filter: "keys", stages: 1},
		{name: "values function", filter: "values", stages: 1},
		{name: "pipe to keys", filter: ". | keys", stages: 2},
		{name: "pipe to values", filter: ".data | values", stages: 2},
		{name: "select basic", filter: `select(.age > 30)`, stages: 1},
		{name: "select with pipe", filter: `.[] | select(.v == 1)`, stages: 2},
		{name: "empty select error", filter: "select()", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stages, err := parseFilter(tt.filter)
			if tt.wantErr {
				if err == nil {
					t.Errorf("expected error for filter %q", tt.filter)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(stages) != tt.stages {
				t.Errorf("got %d stages, want %d", len(stages), tt.stages)
			}
		})
	}
}

func TestJSONLines(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		filter   string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{
			name:    "one value per line",
			input:   "{\"kind\":\"start\"}\n{\"kind\":\"stop\"}\n",
			filter:  ".kind",
			wantOut: "\"start\"\n\"stop\"\n",
		},
		{
			name:    "select across lines",
			input:   "{\"id\":1,\"ok\":true}\n{\"id\":2,\"ok\":false}\n{\"id\":3,\"ok\":true}\n",
			filter:  "select(.ok) | .id",
			wantOut: "1\n3\n",
		},
		{
			name:    "mixed value types",
			input:   "1\n\"a\"\nnull\ntrue\n[]\n",
			filter:  ".",
			wantOut: "1\n\"a\"\nnull\ntrue\n[]\n",
		},
		{
			name:    "values spanning several lines",
			input:   "{\n  \"v\": 1\n}\n{\n  \"v\": 2\n}\n",
			filter:  ".v",
			wantOut: "1\n2\n",
		},
		{
			name:    "blank lines, CRLF and no trailing newline",
			input:   "\n{\"v\":1}\r\n\r\n{\"v\":2}",
			filter:  ".v",
			wantOut: "1\n2\n",
		},
		{
			name:    "whitespace only",
			input:   " \n\n",
			filter:  ".",
			wantOut: "",
		},
		{
			name:     "broken line stops after earlier results",
			input:    "{\"v\":1}\n{\"v\":}\n{\"v\":3}\n",
			filter:   ".v",
			wantCode: 1,
			wantOut:  "1\n",
			wantErr:  "invalid JSON",
		},
		{
			name:     "truncated last line",
			input:    "{\"v\":1}\n{\"v\":",
			filter:   ".v",
			wantCode: 1,
			wantOut:  "1\n",
			wantErr:  "invalid JSON",
		},
		{
			name:     "filter error skips only that value",
			input:    "{\"v\":1}\n[]\n{\"v\":3}\n",
			filter:   ".v",
			wantCode: 1,
			wantOut:  "1\n3\n",
			wantErr:  "cannot index",
		},
		{
			name:     "error names the position of the value",
			input:    "{\"v\":1}\n[]\n{\"v\":",
			filter:   ".v",
			wantCode: 1,
			wantOut:  "1\n",
			wantErr:  "(standard input): value 2: cannot index array with key \"v\"\ngf-jq: (standard input): value 3: invalid JSON",
		},
		{
			name:    "missing parent reads as null",
			input:   "{\"u\":{\"n\":[1]}}\n{\"u\":null}\n{}\n",
			filter:  ".u.n[0]",
			wantOut: "1\nnull\nnull\n",
		},
		{
			name:    "select keeps values whose parent is missing",
			input:   "{\"u\":{\"n\":\"a\"},\"id\":1}\n{\"u\":null,\"id\":2}\n{\"id\":3}\n",
			filter:  `select(.u.n != "a") | .id`,
			wantOut: "2\n3\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.input)
			if code != tt.wantCode {
				t.Errorf("exit code: got %d, want %d (stderr: %s)", code, tt.wantCode, stderr)
			}
			if stdout != tt.wantOut {
				t.Errorf("stdout: got %q, want %q", stdout, tt.wantOut)
			}
			if tt.wantErr == "" && stderr != "" {
				t.Errorf("unexpected stderr: %q", stderr)
			}
			if !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("stderr: got %q, want it to contain %q", stderr, tt.wantErr)
			}
		})
	}
}

// TestStreaming checks that a result is printed before the input ends, as `gf-tail -f | gf-jq` needs.
func TestStreaming(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() {
		code := run([]string{".v"}, inR, outW, io.Discard)
		outW.Close()
		inR.Close() // if run returned early, fail the pending write below instead of blocking it
		done <- code
	}()

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()

	for _, want := range []string{"1", "2"} {
		if _, err := io.WriteString(inW, `{"v":`+want+"}\n"); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-lines:
			if got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no output for value %s while input is still open", want)
		}
	}

	inW.Close()
	if code := <-done; code != 0 {
		t.Errorf("exit code: got %d, want 0", code)
	}
}

func TestReadError(t *testing.T) {
	r := io.MultiReader(strings.NewReader("{\"v\":1}\n"), iotest.ErrReader(errors.New("disk failure")))
	var stdout, stderr bytes.Buffer
	code := run([]string{".v"}, r, &stdout, &stderr)
	if code != 1 {
		t.Errorf("exit code: got %d, want 1", code)
	}
	if stdout.String() != "1\n" {
		t.Errorf("stdout: got %q, want %q", stdout.String(), "1\n")
	}
	if want := "read error: disk failure"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr: got %q, want it to contain %q", stderr.String(), want)
	}
}

// TestNumbersKeepTheirDigits guards against reading numbers as float64, which silently changes
// integers above 2^53 and rejects values such as 1e999.
func TestNumbersKeepTheirDigits(t *testing.T) {
	tests := []struct {
		name   string
		filter string
		input  string
		want   string
	}{
		{name: "large integer", filter: ".", input: "9007199254740993", want: "9007199254740993\n"},
		{name: "large integer inside an array", filter: ".", input: "[1234567890123456789]", want: "[\n  1234567890123456789\n]\n"},
		{name: "spelling is kept", filter: ".[]", input: "[1.0,1.10,1e2,-0]", want: "1.0\n1.10\n1e2\n-0\n"},
		{name: "beyond the float64 range", filter: ".", input: "1\n1e999\n3", want: "1\n1e999\n3\n"},
		{name: "select == tells large integers apart", filter: "select(. == 9007199254740993)", input: "9007199254740992\n9007199254740993", want: "9007199254740993\n"},
		{name: "select > tells large integers apart", filter: "select(. > 12345678901234567890)", input: "12345678901234567890\n12345678901234567891", want: "12345678901234567891\n"},
		{name: "select compares by value, not spelling", filter: "select(. == 100)", input: "100\n100.0\n1e2\n101", want: "100\n100.0\n1e2\n"},
		{name: "select orders values beyond the float64 range", filter: "select(. > 5)", input: "1e999\n-1e999", want: "1e999\n"},
		{name: "length of a large negative integer", filter: "length", input: "-9007199254740993", want: "9007199254740993\n"},
		{name: "select on a computed length", filter: "length | select(. >= 2)", input: "[1]\n[1,2]", want: "2\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFilter(t, tt.filter, tt.input)
			if code != 0 || stderr != "" {
				t.Errorf("exit code %d, stderr: %q", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got %q, want %q", stdout, tt.want)
			}
		})
	}
}

// failingWriter accepts the first n bytes, then fails like a full disk.
type failingWriter struct{ n int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if len(p) > w.n {
		written := w.n
		w.n = 0
		return written, errors.New("disk full")
	}
	w.n -= len(p)
	return len(p), nil
}

// TestWriteError covers each kind of result, since `gf-jq ... > file` must not report success for a cut-off file.
func TestWriteError(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		value string
	}{
		{name: "object", args: []string{"."}, value: `{"a":1}`},
		{name: "compact object", args: []string{"-c", "."}, value: `{"a":1}`},
		{name: "string", args: []string{"."}, value: `"a"`},
		{name: "raw string", args: []string{"-r", "."}, value: `"a"`},
		{name: "number", args: []string{"."}, value: `1`},
		{name: "null", args: []string{"."}, value: `null`},
		{name: "boolean", args: []string{"."}, value: `true`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			input := strings.Repeat(tt.value+"\n", 3)
			code := run(tt.args, strings.NewReader(input), &failingWriter{n: 1}, &stderr)
			if code != 1 {
				t.Errorf("exit code: got %d, want 1", code)
			}
			if want := "gf-jq: write error: disk full\n"; stderr.String() != want {
				t.Errorf("stderr: got %q, want %q", stderr.String(), want)
			}
		})
	}
}

// TestWriteErrorStopsAllFiles checks that no more input is read once the output is broken.
func TestWriteErrorStopsAllFiles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.json")
	if err := os.WriteFile(file, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	stdin := strings.NewReader("1")
	code := run([]string{".", file, "-"}, stdin, &failingWriter{n: 1}, &stderr)
	if code != 1 {
		t.Errorf("exit code: got %d, want 1", code)
	}
	if want := "gf-jq: write error: disk full\n"; stderr.String() != want {
		t.Errorf("stderr: got %q, want %q", stderr.String(), want)
	}
	if stdin.Len() == 0 {
		t.Error("stdin was read after the output failed")
	}
}

// TestCompare lists, for each pair of values, the operators that hold.
func TestCompare(t *testing.T) {
	tests := []struct {
		name  string
		left  string
		right string
		want  string
	}{
		{name: "string before", left: `"2024-01-15"`, right: `"2024-02-01"`, want: "!= < <="},
		{name: "string after", left: `"b"`, right: `"a"`, want: "!= > >="},
		{name: "string equal", left: `"a"`, right: `"a"`, want: "== >= <="},
		{name: "null and null", left: `null`, right: `null`, want: "=="},
		{name: "null and number", left: `null`, right: `1`, want: "!="},
		{name: "number and null", left: `1`, right: `null`, want: "!="},
		{name: "number and string", left: `1`, right: `"1"`, want: "!="},
		{name: "integers", left: `9`, right: `10`, want: "!= < <="},
		{name: "negative integers", left: `-9`, right: `-10`, want: "!= > >="},
		{name: "negative and positive", left: `-10`, right: `9`, want: "!= < <="},
		{name: "zero spellings", left: `-0`, right: `0.0e5`, want: "== >= <="},
		{name: "zero and small", left: `0`, right: `1e-400`, want: "!= < <="},
		{name: "same value, other spelling", left: `120`, right: `1.20E+2`, want: "== >= <="},
		{name: "same small value, other spelling", left: `0.0012`, right: `12e-4`, want: "== >= <="},
		{name: "prefix digits", left: `0.12`, right: `0.123`, want: "!= < <="},
		{name: "digits beyond float64", left: `1700000000.123456789`, right: `1700000000.123456780`, want: "!= > >="},
		{name: "integer and fraction beyond float64", left: `9007199254740993`, right: `9007199254740992.0`, want: "!= > >="},
		{name: "exponents beyond float64", left: `1e400`, right: `1e500`, want: "!= < <="},
		{name: "negative exponents beyond float64", left: `-1e400`, right: `-1e500`, want: "!= > >="},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, op := range []string{"==", "!=", ">", "<", ">=", "<="} {
				code, stdout, stderr := runFilter(t, "select(. "+op+" "+tt.right+")", tt.left)
				if code != 0 {
					t.Fatalf("%s: exit code %d, stderr: %s", op, code, stderr)
				}
				if stdout != "" {
					got = append(got, op)
				}
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("%s ? %s: got %q, want %q", tt.left, tt.right, strings.Join(got, " "), tt.want)
			}
		})
	}
}

func TestCompareBooleans(t *testing.T) {
	for filter, want := range map[string]string{
		"select(. == true)": "true\n",
		"select(. != true)": "false\n",
	} {
		if _, stdout, _ := runFilter(t, filter, "true false"); stdout != want {
			t.Errorf("%s: got %q, want %q", filter, stdout, want)
		}
	}
	if code, _, stderr := runFilter(t, "select(. > false)", "true"); code != 1 || !strings.Contains(stderr, "cannot compare booleans") {
		t.Errorf("ordering booleans: exit code %d, stderr %q", code, stderr)
	}
}

// TestCompareHugeNumber keeps the cost of a comparison in line with the length of the input:
// a quadratic conversion would take minutes here instead of milliseconds.
func TestCompareHugeNumber(t *testing.T) {
	huge := strings.Repeat("7", 10_000_000)
	done := make(chan string, 1)
	go func() {
		_, stdout, _ := runFilter(t, "select(. > 5)", huge)
		done <- stdout
	}()
	select {
	case stdout := <-done:
		if stdout != huge+"\n" {
			t.Error("the number was dropped or changed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("comparison did not finish in 10 seconds")
	}
}

func TestOutputFlags(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{name: "raw string", args: []string{"-r", ".v"}, stdin: `{"v":"りんご"}`, want: "りんご\n"},
		{name: "raw string unescapes", args: []string{"-r", "."}, stdin: `"a\"b\\c\td\ne\u003c&"`, want: "a\"b\\c\td\ne<&\n"},
		{name: "raw empty string", args: []string{"-r", "."}, stdin: `""`, want: "\n"},
		{name: "raw leaves non-strings unchanged", args: []string{"-r", ".[]"}, stdin: `[1,1.5,null,true,["a"]]`, want: "1\n1.5\nnull\ntrue\n[\n  \"a\"\n]\n"},
		{name: "raw with JSON Lines and select", args: []string{"-r", `select(.state == "done") | .id`}, stdin: "{\"id\":\"a\",\"state\":\"done\"}\n{\"id\":\"b\",\"state\":\"new\"}\n{\"id\":\"c\",\"state\":\"done\"}\n", want: "a\nc\n"},
		{name: "compact object", args: []string{"-c", "."}, stdin: "{\n  \"b\": [1, 2],\n  \"a\": \"x\"\n}", want: "{\"a\":\"x\",\"b\":[1,2]}\n"},
		{name: "compact keeps string quotes", args: []string{"-c", "."}, stdin: `"x"`, want: "\"x\"\n"},
		{name: "compact JSON Lines round trip", args: []string{"-c", "select(.v > 1)"}, stdin: "{\"v\":1}\n{\"v\":2}\n{\"v\":3}\n", want: "{\"v\":2}\n{\"v\":3}\n"},
		{name: "raw and compact together", args: []string{"-r", "-c", ".[]"}, stdin: `["a",{"b":"c"}]`, want: "a\n{\"b\":\"c\"}\n"},
		{name: "HTML characters are not escaped", args: []string{"-c", "."}, stdin: `{"u":"a=1&b=<2>"}`, want: "{\"u\":\"a=1&b=<2>\"}\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "input.json")
			if err := os.WriteFile(file, []byte(tt.stdin), 0o600); err != nil {
				t.Fatal(err)
			}
			// stdin and file arguments take separate paths through run
			for source, args := range map[string][]string{
				"stdin": tt.args,
				"file":  append(slices.Clone(tt.args), file),
			} {
				var stdout, stderr bytes.Buffer
				code := run(args, strings.NewReader(tt.stdin), &stdout, &stderr)
				if code != 0 {
					t.Fatalf("%s: exit code %d, stderr: %s", source, code, stderr.String())
				}
				if stdout.String() != tt.want {
					t.Errorf("%s: got %q, want %q", source, stdout.String(), tt.want)
				}
			}
		})
	}
}

// runFilter runs gf-jq with a single filter argument, reading input from stdin.
// Tests go through run so that they keep working when the functions behind it change.
func runFilter(t *testing.T, filter, input string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run([]string{filter}, strings.NewReader(input), &out, &errOut)
	return code, out.String(), errOut.String()
}
