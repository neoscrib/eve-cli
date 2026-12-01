package cli

import (
	"github.com/spf13/cobra"
	"github.com/tanner/eve-cli/internal/spec"
)

// Character shortcuts use the same spec-derived hierarchy as the other families.
func addCharacter(root *cobra.Command, r *spec.Registry, o *options) {
	addReadFamily(root, r, o, readFamily{
		name:        "character",
		prefix:      "characters",
		description: "Read character data with shortcuts discovered from the ESI specification. Use characters (plural) to manage local profiles. Protected character routes default to the selected profile; other path IDs must be supplied explicitly.",
		example:     "eve character skillqueue --output table\neve character wallet journal --all-pages",
	})
}
