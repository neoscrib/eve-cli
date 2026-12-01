// docs generates the website reference from the CLI's own command metadata.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/neoscrib/eve-cli/internal/cli"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
)

type navigation struct {
	Text      string       `json:"text"`
	Link      string       `json:"link"`
	Collapsed bool         `json:"collapsed,omitempty"`
	Items     []navigation `json:"items,omitempty"`
}

func main() {
	out := flag.String("output", "website", "Website source directory")
	flag.Parse()
	if err := generate(*out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(out string) error {
	root, err := cli.Documentation(io.Discard, io.Discard)
	if err != nil {
		return err
	}
	root.InitDefaultCompletionCmd()
	commands := []*cobra.Command{}
	var walk func(*cobra.Command) navigation
	walk = func(command *cobra.Command) navigation {
		command.DisableAutoGenTag = true
		commands = append(commands, command)
		node := navigation{Text: command.Name(), Link: "/commands/" + commandFile(command)}
		for _, child := range command.Commands() {
			if child.Hidden || !child.IsAvailableCommand() || child.IsAdditionalHelpTopicCommand() {
				continue
			}
			node.Items = append(node.Items, walk(child))
		}
		node.Collapsed = len(node.Items) > 0
		return node
	}
	navigationTree := walk(root)
	directory := filepath.Join(out, "commands")
	if err := os.MkdirAll(directory, 0755); err != nil {
		return err
	}
	// Clean only our generated command pages so removed aliases cannot linger.
	previous, err := filepath.Glob(filepath.Join(directory, "eve*.md"))
	if err != nil {
		return err
	}
	for _, path := range previous {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, command := range commands {
		name := commandFile(command)
		if seen[name] {
			return fmt.Errorf("duplicate documentation path %s", name)
		}
		seen[name] = true
		command.Long = referenceSynopsis(command)
		var markdown bytes.Buffer
		if err := doc.GenMarkdownCustom(command, &markdown, func(link string) string { return "./" + link }); err != nil {
			return err
		}
		text := strings.Replace(markdown.String(), "## "+command.CommandPath()+"\n", "# "+command.CommandPath()+"\n", 1)
		text = strings.ReplaceAll(text, "\n### ", "\n## ")
		front := fmt.Sprintf("---\ntitle: %q\neditLink: false\n---\n\n", command.CommandPath())
		text = front + text
		if err := os.WriteFile(filepath.Join(directory, name+".md"), []byte(text), 0644); err != nil {
			return err
		}
	}
	index := fmt.Sprintf("# CLI reference\n\nThe %d command pages below are generated from the CLI and bundled ESI specification\n(reviewed compatibility date **%s**). Local profiles and configuration are never used.\n\nUse `eve --help` or `eve COMMAND --help` for the commands in your installed version.\nA refreshed local specification can change the shortcuts available in that installation.\n\nArguments use `param=value`; options use flags such as `--output table`.\nSee the [behavior reference](../reference.md) for authentication, output, pagination, and write policy.\n\n## Command families\n\n", len(commands), spec.CompatibilityDate)
	index += "- [eve](./eve.md) — global options and top-level commands\n"
	for _, child := range root.Commands() {
		if child.Hidden || !child.IsAvailableCommand() || child.IsAdditionalHelpTopicCommand() {
			continue
		}
		index += fmt.Sprintf("- [%s](./%s.md) — %s\n", child.CommandPath(), commandFile(child), child.Short)
	}
	if err := os.WriteFile(filepath.Join(directory, "index.md"), []byte(index), 0644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(out, ".vitepress"), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(navigationTree.Items, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, ".vitepress", "commands.json"), append(data, '\n'), 0644); err != nil {
		return err
	}
	for _, name := range []string{"reference.md", "releasing.md"} {
		data, err := os.ReadFile(filepath.Join("docs", name))
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(string(data), "[README](../README.md)", "[getting started guide](./guide/getting-started.md)")
		if err := os.WriteFile(filepath.Join(out, name), []byte(text), 0644); err != nil {
			return err
		}
	}
	fmt.Printf("Generated %d command pages and the behavior/release references\n", len(commands))
	return nil
}

func commandFile(command *cobra.Command) string {
	return strings.ReplaceAll(command.CommandPath(), " ", "_")
}

// Shortcut help is plain text for terminals. Present its existing metadata as
// labeled fields and lists without duplicating endpoint or parameter contracts.
func referenceSynopsis(command *cobra.Command) string {
	if !strings.Contains(command.Long, "\nParameters (param=value):\n") {
		return command.Long
	}
	lines := strings.Split(command.Long, "\n")
	if len(lines) > 0 && lines[0] == command.Short {
		lines = lines[1:]
	}
	var result []string
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "Read-only shortcut for "):
			invocation := strings.TrimSuffix(strings.TrimPrefix(line, "Read-only shortcut for "), ".")
			result = append(result, "Read-only shortcut for `"+invocation+"`.", "")
		case strings.HasPrefix(line, "Endpoint: "):
			result = append(result, "**Endpoint:** `"+strings.TrimPrefix(line, "Endpoint: ")+"`", "")
		case strings.HasPrefix(line, "Required scopes: "):
			result = append(result, "**Required scopes:** `"+strings.TrimPrefix(line, "Required scopes: ")+"`", "")
		case line == "Parameters (param=value):":
			result = append(result, "**Parameters (`param=value`):**", "")
		case strings.HasPrefix(line, "  ") && strings.Contains(line, " ("):
			name, details, _ := strings.Cut(strings.TrimSpace(line), " (")
			result = append(result, "- `"+name+"` ("+details)
		default:
			result = append(result, line)
		}
	}
	return strings.TrimSpace(strings.Join(result, "\n"))
}
