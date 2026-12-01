package cli

import (
	"github.com/neoscrib/eve-cli/internal/output"
	"github.com/spf13/cobra"
)

func filterResponse(cmd *cobra.Command, o *options, b []byte) ([]byte, error) {
	if o.query == nil {
		return b, nil
	}
	return o.query.Apply(cmd.Context(), b, o.queryTimeout)
}
func writeOutput(cmd *cobra.Command, o *options, b []byte) error {
	filtered, e := filterResponse(cmd, o, b)
	if e != nil {
		return e
	}
	return output.Write(cmd.OutOrStdout(), filtered, o.format, o.compact)
}
