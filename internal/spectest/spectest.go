// Package spectest validates JSON against the schemas of the pinned specs,
// fetched into .specs/ by `make specs`.
package spectest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v4"
)

const docURL = "https://specs.meadowboard.invalid/openapi/v1.json"

var (
	once     sync.Once
	compiler *jsonschema.Compiler
	loadErr  error
	mu       sync.Mutex
	cache    = map[string]*jsonschema.Schema{}
)

// SpecsDir returns the directory the pinned specs are fetched into.
func SpecsDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", ".specs")
}

func load() {
	path := filepath.Join(SpecsDir(), "openapi", "v1.yaml")
	data, err := os.ReadFile(path) //nolint:gosec // a fixed path inside the repository
	if err != nil {
		loadErr = err
		return
	}
	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		loadErr = err
		return
	}
	// Round-trip through JSON, so the schema library sees JSON values.
	js, err := json.Marshal(doc)
	if err != nil {
		loadErr = err
		return
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		loadErr = err
		return
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(docURL, v); err != nil {
		loadErr = err
		return
	}
	compiler = c
}

// Validate fails the test when value, encoded as JSON, doesn't match the
// schema components/schemas/<name> of the pinned OpenAPI document.
func Validate(t testing.TB, name string, value any) {
	t.Helper()
	once.Do(load)
	if loadErr != nil {
		t.Fatalf("load the pinned specs (run `make specs` first): %v", loadErr)
	}
	mu.Lock()
	s, ok := cache[name]
	if !ok {
		var err error
		s, err = compiler.Compile(docURL + "#/components/schemas/" + name)
		if err != nil {
			mu.Unlock()
			t.Fatalf("compile schema %s: %v", name, err)
		}
		cache[name] = s
	}
	mu.Unlock()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(inst); err != nil {
		t.Errorf("%s does not match the specs:\n%s\n%v", name, raw, err)
	}
}
