package cli

import (
	"strings"

	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

type readFamily struct{ name, prefix, description, example string }

func addReadFamilies(root *cobra.Command, r *spec.Registry, o *options) {
	for _, family := range []readFamily{
		{"corporation", "corporations", "Read corporation data. Supply corporation_id explicitly; --character only selects the authorizing profile. ESI may require corporation roles in addition to scopes.", "eve corporation get corporation_id=1000033"},
		{"market", "markets", "Read market prices, order books, and history. Region and structure IDs must be supplied explicitly.", "eve market orders region_id=10000002 order_type=sell type_id=34 --output table"},
		{"universe", "universe", "Browse universe catalogs and look up individual objects. Catalog commands list entries; their get subcommands accept the documented object ID.", "eve universe types get type_id=34"},
	} {
		addReadFamily(root, r, o, family)
	}
}

func addReadFamily(root *cobra.Command, r *spec.Registry, o *options, family readFamily) {
	parent := &cobra.Command{Use: family.name, Short: strings.SplitN(family.description, ".", 2)[0], Long: family.description + "\nArguments use param=value. Output defaults to JSON; use --output table for readable rows.", Example: family.example}
	resources := map[string][]spec.Operation{}
	for _, op := range r.Operations {
		path, ok := readFamilyPath(op, family.prefix)
		if ok {
			key := strings.Join(path, "/")
			resources[key] = append(resources[key], op)
		}
	}
	for key, ops := range resources {
		if len(ops) != 1 {
			continue
		}
		parts := strings.Split(key, "/")
		group := parent
		for i, part := range parts[:len(parts)-1] {
			next := directChild(group, part)
			if next == nil {
				next = &cobra.Command{
					Use:     part,
					Short:   "Browse " + strings.Join(append([]string{family.name}, parts[:i+1]...), " ") + " operations",
					Example: "eve " + strings.Join(append([]string{family.name}, parts[:i+1]...), " ") + " --help",
				}
				group.AddCommand(next)
			}
			group = next
		}
		leaf := newReadShortcut(r, ops[0], o, append([]string{family.name}, parts...))
		if existing := directChild(group, leaf.Name()); existing != nil {
			// A resource can be invoked itself and also have nested/detail children.
			leaf.AddCommand(existing.Commands()...)
			group.RemoveCommand(existing)
		}
		group.AddCommand(leaf)
	}
	if parent.HasSubCommands() {
		root.AddCommand(parent)
	}
}

// Literal route segments become commands; IDs stay explicit param=value inputs.
// A trailing path parameter becomes "get", keeping catalog and detail routes distinct.
func readFamilyPath(op spec.Operation, prefix string) ([]string, bool) {
	parts := strings.Split(strings.Trim(op.Path, "/"), "/")
	if op.Method != "GET" || len(parts) < 2 || parts[0] != prefix {
		return nil, false
	}
	var names []string
	for _, part := range parts[1:] {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			continue
		}
		name := strings.ReplaceAll(part, "_", "-")
		if name == "" || name == "help" || strings.ContainsAny(name, "{} \t\r\n") {
			return nil, false
		}
		names = append(names, name)
	}
	if strings.HasPrefix(parts[len(parts)-1], "{") {
		names = append(names, "get")
	}
	return names, len(names) > 0
}

func directChild(parent *cobra.Command, name string) *cobra.Command {
	for _, child := range parent.Commands() {
		if child.Name() == name {
			return child
		}
	}
	return nil
}
