package cli

import (
	"fmt"
	"github.com/neoscrib/eve-cli/internal/config"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
	"os"
	"path/filepath"
	"time"
)

func snapshotPath(date string) (string, error) {
	if _, e := time.Parse("2006-01-02", date); e != nil {
		return "", fmt.Errorf("compatibility date must be YYYY-MM-DD")
	}
	p, e := config.Path()
	if e != nil {
		return "", e
	}
	return filepath.Join(filepath.Dir(p), "spec-"+date+".json"), nil
}
func loadRegistry(date string) (*spec.Registry, error) {
	path, e := snapshotPath(date)
	if e != nil {
		return nil, e
	}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return spec.Bundled()
	}
	if e != nil {
		return nil, e
	}
	r, e := spec.Load(b)
	if e != nil {
		return nil, fmt.Errorf("invalid cached specification %s: %w", path, e)
	}
	return r, nil
}
func addSpec(api *cobra.Command, o *options) {
	parent := &cobra.Command{Use: "spec", Short: "Maintain the local official OpenAPI snapshot", Example: "eve api spec update"}
	api.AddCommand(parent)
	parent.AddCommand(&cobra.Command{Use: "update", Short: "Fetch and validate the official spec for the selected compatibility date", Example: "eve api spec update --compatibility-date 2026-08-18", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path, e := snapshotPath(o.date)
		if e != nil {
			return e
		}
		if o.timeout <= 0 {
			return fmt.Errorf("timeout must be positive")
		}
		req := esi.Request{Method: "GET", URL: "https://esi.evetech.net/meta/openapi.json?compatibility_date=" + o.date}
		req.Header = make(map[string][]string)
		req.Header.Set("Accept", "application/openapi+json")
		req.Header.Set("User-Agent", "eve/"+Version)
		response, e := esi.New(o.timeout).Do(cmd.Context(), req, true)
		if e != nil {
			return e
		}
		if _, e := spec.Load(response.Body); e != nil {
			return fmt.Errorf("official specification validation failed: %w", e)
		}
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return e
		}
		f, e := os.CreateTemp(filepath.Dir(path), ".spec-*")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		if _, e = f.Write(response.Body); e != nil {
			f.Close()
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		if e = os.Rename(f.Name(), path); e != nil {
			return e
		}
		if !o.quiet {
			fmt.Fprintf(cmd.ErrOrStderr(), "Updated official specification: %s\n", path)
		}
		return nil
	}})
}
