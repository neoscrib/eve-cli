package cli

import (
	"fmt"
	"sort"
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
		example := "eve character " + name
		if !protected(op) {
			example += " character_id=12345678"
		}
		for _, p := range op.Parameters {
			if p.In == "query" && p.Required {
				example += " " + p.Name + "=" + parameterExample(r, p.Schema)
			}
		}
		c := &cobra.Command{
			Use:     name + " [param=value ...]",
			Short:   op.Summary,
			Long:    characterHelp(r, op),
			Example: example + " --output table",
			RunE: func(cmd *cobra.Command, args []string) error {
				return invoke(cmd, r, o, "get", append([]string{op.ID}, args...))
			},
			ValidArgsFunction: func(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
				var choices []string
				for _, p := range op.Parameters {
					key := p.Name + "="
					if strings.Contains(prefix, ".") {
						key = p.In + "." + key
					}
					if strings.HasPrefix(key, prefix) {
						choices = append(choices, key+"\t"+p.In+" "+parameterType(r, p.Schema))
					}
				}
				return choices, cobra.ShellCompDirectiveNoFileComp
			},
		}
		addReadRequestFlags(c, o)
		parent.AddCommand(c)
	}
	if parent.HasSubCommands() {
		root.AddCommand(parent)
	}
}

func characterHelp(r *spec.Registry, op spec.Operation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nRead-only shortcut for eve api call %s.\nEndpoint: GET %s\n", op.Summary, op.ID, op.Path)
	if protected(op) {
		var alternatives []string
		for _, requirement := range op.Security {
			var scopes []string
			for _, names := range requirement {
				scopes = append(scopes, names...)
			}
			sort.Strings(scopes)
			alternatives = append(alternatives, strings.Join(scopes, ", "))
		}
		fmt.Fprintf(&b, "Required scopes: %s\n", strings.Join(alternatives, " OR "))
	}
	b.WriteString("\nParameters (param=value):\n")
	for _, p := range op.Parameters {
		if p.In != "path" && p.In != "query" {
			continue
		}
		requirement := "optional"
		if p.Required {
			requirement = "required"
		}
		if p.In == "path" && p.Name == "character_id" {
			if protected(op) {
				requirement += "; defaults to the selected character"
			} else {
				requirement += "; provide character_id or --character"
			}
		}
		fmt.Fprintf(&b, "  %s (%s, %s; %s)\n", p.Name, p.In, parameterType(r, p.Schema), requirement)
	}
	fmt.Fprintf(&b, "\nUse --character to select a profile, --output table for readable output, or\neve api describe %s for the full contract.\n", op.ID)
	return b.String()
}

func parameterType(r *spec.Registry, schema spec.Object) string {
	schema, err := r.Resolve(schema)
	if err != nil {
		return "value"
	}
	kind := spec.String(schema, "type")
	if kind == "array" {
		items, _ := schema["items"].(map[string]any)
		return "array of " + parameterType(r, items)
	}
	if kind == "" {
		return "value"
	}
	return kind
}

func parameterExample(r *spec.Registry, schema spec.Object) string {
	schema, err := r.Resolve(schema)
	if err != nil {
		return "example"
	}
	if values, ok := schema["enum"].([]any); ok && len(values) > 0 {
		return fmt.Sprint(values[0])
	}
	if value, ok := schema["default"]; ok {
		return fmt.Sprint(value)
	}
	switch spec.String(schema, "type") {
	case "array":
		items, _ := schema["items"].(map[string]any)
		return parameterExample(r, items)
	case "integer", "number":
		if min, ok := schema["minimum"]; ok {
			return fmt.Sprint(min)
		}
		return "1"
	case "boolean":
		return "true"
	default:
		return "example"
	}
}
