package cli

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/tanner/eve-cli/internal/spec"
)

// Character shortcuts are derived from direct GET resources, never a separate
// list of operation IDs or scopes. Nested resources remain available via api.
func addCharacter(root *cobra.Command, r *spec.Registry, o *options) {
	parent := &cobra.Command{
		Use:     "character",
		Short:   "Read character data with shortcuts discovered from the ESI specification",
		Long:    "Read character data through spec-derived GET shortcuts. Use characters (plural) to manage local profiles. Arguments use param=value; --character selects a profile. Output defaults to JSON. Use --output table for readable rows.",
		Example: "eve character skillqueue --output table\neve character skills --character 'Your Pilot Name'",
	}
	resources := map[string][]spec.Operation{}
	for _, op := range r.Operations {
		parts := strings.Split(strings.Trim(op.Path, "/"), "/")
		if op.Method != "GET" || len(parts) != 3 || parts[0] != "characters" || parts[1] != "{character_id}" {
			continue
		}
		name := strings.ReplaceAll(parts[2], "_", "-")
		if name == "" || name == "help" || strings.ContainsAny(name, "{} \t\r\n") {
			continue
		}
		resources[name] = append(resources[name], op)
	}
	for name, ops := range resources {
		if len(ops) != 1 {
			continue // Do not guess between operations that normalize to the same name.
		}
		op := ops[0]
		c := newReadShortcut(r, op, o, []string{"character", name})
		parent.AddCommand(c)
	}
	if parent.HasSubCommands() {
		root.AddCommand(parent)
	}
}
