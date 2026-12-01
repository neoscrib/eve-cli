// Update the committed snapshot for the reviewed date in internal/spec.
package main

import (
	"context"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"os"
	"time"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run() error {
	c := esi.New(60 * time.Second)
	response, e := c.Do(context.Background(), esi.Request{Method: "GET", URL: spec.Source}, true)
	if e != nil {
		return e
	}
	r, e := spec.Load(response.Body)
	if e != nil {
		return e
	}
	info, _ := r.Document["info"].(map[string]any)
	if spec.String(info, "version") != spec.CompatibilityDate {
		return fmt.Errorf("specification date changed: review CompatibilityDate before updating")
	}
	if e := os.WriteFile("internal/spec/openapi.json", response.Body, 0644); e != nil {
		return e
	}
	fmt.Printf("Updated %d operations from %s\n", len(r.Operations), spec.Source)
	return nil
}
