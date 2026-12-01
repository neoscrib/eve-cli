package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

func isCharacterResource(op spec.Operation) bool {
	return op.Path == "/characters/{character_id}" || strings.HasPrefix(op.Path, "/characters/{character_id}/")
}

func newReadShortcut(r *spec.Registry, op spec.Operation, o *options, commandPath []string) *cobra.Command {
	example := "eve " + strings.Join(commandPath, " ")
	for _, p := range op.Parameters {
		if p.In != "path" && p.In != "query" || !p.Required {
			continue
		}
		if p.In == "path" && p.Name == "character_id" && isCharacterResource(op) && protected(op) {
			continue
		}
		value := parameterExample(r, p.Schema)
		if p.In == "path" && p.Name == "character_id" && isCharacterResource(op) {
			value = "12345678"
		}
		example += " " + p.Name + "=" + value
	}
	c := &cobra.Command{
		Use:     commandPath[len(commandPath)-1] + " [param=value ...]",
		Short:   op.Summary,
		Long:    readShortcutHelp(r, op),
		Example: example + " --output table",
		Args:    cobra.ArbitraryArgs,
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
	return c
}

func readShortcutHelp(r *spec.Registry, op spec.Operation) string {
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
		if p.In == "path" && p.Name == "character_id" && isCharacterResource(op) {
			if protected(op) {
				requirement += "; defaults to the selected character"
			} else {
				requirement += "; provide character_id or --character"
			}
		}
		fmt.Fprintf(&b, "  %s (%s, %s; %s)\n", p.Name, p.In, parameterType(r, p.Schema), requirement)
	}
	if !isCharacterResource(op) {
		b.WriteString("\nAll path IDs must be supplied explicitly; --character selects authentication only.\n")
	}
	if cursor, err := r.CursorPagination(op); err == nil && cursor != nil {
		fmt.Fprintf(&b, "\nPagination: --all-pages collects %s records into an array using before/after cursors.\nThe default scan walks backwards; after=TOKEN walks forwards. --max-pages includes\nthe empty terminal page. Single-page requests retain their cursor envelope.\n", cursor.RecordsField)
	}
	if id, err := r.IDPagination(op); err == nil && id != nil {
		fmt.Fprintf(&b, "\nPagination: --all-pages collects older records using %s and deduplicates %s.\nAn optional %s=ID starts at that boundary. --max-pages counts the terminal\nrequest; failures emit no partial output. --page applies only to numbered routes.\n", id.Parameter, id.IDField, id.Parameter)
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
	if spec.String(schema, "format") == "uuid" {
		return "00000000-0000-4000-8000-000000000000"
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
