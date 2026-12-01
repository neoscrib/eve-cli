package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/esi"
)

func TestSchemaErrorsStopBeforeNetworkAndKeepStdoutEmpty(t *testing.T) {
	_, d := setupProfiles(t)
	d.client = func(time.Duration) *esi.Client { t.Fatal("invalid request reached the HTTP boundary"); return nil }
	for _, tt := range []struct {
		args   []string
		reason string
	}{
		{[]string{"api", "put", "/characters/12345678/mail/42", "--body", `{"labels":[3,3]}`}, "unique"},
		{[]string{"api", "put", "/characters/12345678/mail/42", "body.labels=3", "body.labels=3"}, "unique"},
		{[]string{"api", "get", "/characters/12345678/freelance-jobs/sensitive-invalid-value/participation"}, "uuid"},
		{[]string{"market", "orders", "region_id=10000002", "order_type=sell", "type_id=+34"}, "number"},
	} {
		var out, diagnostics bytes.Buffer
		root, err := newCommand(&out, &diagnostics, d)
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(tt.args)
		err = root.Execute()
		if ExitCode(err) != 2 || out.Len() != 0 || !strings.Contains(err.Error(), tt.reason) || strings.Contains(err.Error(), "sensitive-invalid-value") {
			t.Fatal("unexpected validation output", tt.args, err, out.String())
		}
	}
}
