package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neoscrib/eve-cli/internal/config"
	"github.com/neoscrib/eve-cli/internal/spec"
)

func TestDocumentationIgnoresLocalConfigurationAndCachedSpec(t *testing.T) {
	isolateConfig(t)
	t.Setenv("EVE_CHARACTER_ID", "sensitive-local-character")
	t.Setenv("EVE_CLIENT_ID", "sensitive-local-client")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`invalid-sensitive-local-config`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "spec-"+spec.CompatibilityDate+".json"), []byte(`invalid-sensitive-local-spec`), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := New(&out, &out); err == nil {
		t.Fatal("fixture did not invalidate normal CLI initialization")
	}
	root, err := Documentation(&out, &out)
	if err != nil {
		t.Fatal("documentation read local files", err)
	}
	if root.PersistentFlags().Lookup("compatibility-date").DefValue != spec.CompatibilityDate || root.PersistentFlags().Lookup("character").DefValue != "" || root.PersistentFlags().Lookup("name-cache-ttl").DefValue != "24h0m0s" {
		t.Fatal("documentation defaults depend on local settings")
	}
	command, _, err := root.Find([]string{"character", "skillqueue"})
	if err != nil || command.Name() != "skillqueue" {
		t.Fatal("bundled command missing", err)
	}
	if err := command.Help(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "sensitive-local") || !strings.Contains(out.String(), "esi-skills.read_skillqueue.v1") {
		t.Fatal("documentation leaked local values or lost scope metadata", out.String())
	}
}
