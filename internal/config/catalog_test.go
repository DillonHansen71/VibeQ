package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCatalogKeepsModelSpecificEfforts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GROK_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":{"alpha":{"info":{"reasoning_efforts":[{"value":"xhigh"},{"value":"high"}]}},"fast":{"info":{"supports_reasoning_effort":false}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	c := ModelCatalog{Efforts: map[string][]string{}}
	c.grok(func(string, ...string) []byte { return []byte("Available models:\n * alpha (default)\n - fast\n") })
	if !slices.Equal(c.Models, []string{"alpha", "fast"}) || !slices.Equal(c.Efforts[""], []string{"xhigh", "high"}) || c.Efforts["fast"] == nil || len(c.Efforts["fast"]) != 0 {
		t.Fatal(c)
	}
	c.opencode(func(string, ...string) []byte {
		return []byte("local/one\n{\n\"providerID\":\"local\",\"id\":\"one\",\"variants\":{\"turbo\":{},\"deep\":{}}\n}\nlocal/two\n{\n\"providerID\":\"local\",\"id\":\"two\",\"variants\":{}\n}\n")
	})
	if !slices.Equal(c.Efforts["local/one"], []string{"deep", "turbo"}) || c.Efforts["local/two"] == nil {
		t.Fatal(c)
	}
	c.codex(func(string, ...string) []byte {
		return []byte(`{"models":[{"slug":"one","visibility":"list","supported_reasoning_levels":[{"effort":"ultra"},{"effort":"xhigh"}]},{"slug":"two","visibility":"hide"}]}`)
	})
	if !slices.Equal(c.Efforts["one"], []string{"ultra", "xhigh"}) || slices.Contains(c.Models, "two") {
		t.Fatal(c)
	}
}
