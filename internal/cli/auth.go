package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/config"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

func authConfig() (config.Config, error) {
	c, e := config.Load()
	if id := os.Getenv("EVE_CLIENT_ID"); id != "" {
		c.ClientID = id
	}
	return c, e
}
func authManager(o *options) (*auth.Manager, config.Config, error) {
	c, e := authConfig()
	if e != nil {
		return nil, c, e
	}
	if o.timeout <= 0 {
		return nil, c, fmt.Errorf("timeout must be positive")
	}
	path, e := config.Path()
	if e != nil {
		return nil, c, e
	}
	m, e := o.dependencies.manager(filepath.Dir(path), c.CredentialStore, o.dependencies.service(o.timeout))
	return m, c, e
}
func selectedCharacter(o *options) string {
	if o.character != "" {
		return o.character
	}
	return os.Getenv("EVE_CHARACTER_ID")
}
func printValue(cmd *cobra.Command, o *options, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return writeOutput(cmd, o, b)
}
func credentialsError(e error) error {
	if e == nil {
		return nil
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return &Failure{Code: 5, Err: e}
	}
	return &Failure{Code: 3, Err: e}
}
func addAuth(root *cobra.Command, r *spec.Registry, o *options) {
	parent := &cobra.Command{Use: "auth", Short: "Manage EVE SSO authorizations", Example: "eve auth login --scopes esi-skills.read_skills.v1"}
	root.AddCommand(parent)
	var scopes []string
	var manual, noBrowser, allScopes bool
	var loginTimeout time.Duration
	login := &cobra.Command{Use: "login [scope=scope ...]", Short: "Log in a character with native SSO and PKCE", Long: "Open EVE SSO in your system browser using the bundled eve-cli client ID and loopback callback, and save a verified character profile. No developer application setup or client secret is required. The first login becomes active; later logins do not change the active character. To use your own application, override client_id in configuration or EVE_CLIENT_ID and register the configured redirect_uri with that application.", Example: "eve auth login --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1\neve auth login --manual --no-browser --scopes esi-skills.read_skills.v1", RunE: func(cmd *cobra.Command, args []string) error {
		if loginTimeout <= 0 {
			return fmt.Errorf("login-timeout must be positive")
		}
		if allScopes && (cmd.Flags().Changed("scopes") || len(args) > 0) {
			return fmt.Errorf("--all-scopes cannot be combined with --scopes or scope= arguments")
		}
		clean, e := loginScopes(r, scopes, args, allScopes)
		if e != nil {
			return e
		}
		m, c, e := authManager(o)
		if e != nil {
			return e
		}
		if c.ClientID == "" {
			return fmt.Errorf("configure client_id or EVE_CLIENT_ID before SSO login")
		}
		if _, e := auth.CallbackURI(c.RedirectURI); e != nil {
			return e
		}
		if c.CredentialStore == "file" {
			fmt.Fprintln(cmd.ErrOrStderr(), "Using explicit file credential storage; tokens are plaintext in restricted-permission files.")
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), loginTimeout)
		defer cancel()
		service := o.dependencies.service(o.timeout)
		result, e := service.Login(ctx, c.ClientID, c.RedirectURI, clean, manual, noBrowser, cmd.InOrStdin(), func(raw string) {
			fmt.Fprintf(cmd.ErrOrStderr(), "Authorize this character in your browser:\n%s\n", raw)
			if manual {
				fmt.Fprintln(cmd.ErrOrStderr(), "Paste the complete callback URL here after authorizing:")
			}
		})
		if e != nil {
			return credentialsError(e)
		}
		if e = m.SaveLogin(ctx, result.Identity, c.ClientID, result.Token); e != nil {
			return credentialsError(e)
		}
		return printValue(cmd, o, result.Identity)
	}}
	login.Flags().StringSliceVar(&scopes, "scopes", nil, "Scopes to request, comma-separated or repeated (default: identity only)")
	login.Flags().BoolVar(&allScopes, "all-scopes", false, "Request every OAuth scope in the loaded ESI specification (including write scopes; must be enabled for your developer app)")
	login.Flags().BoolVar(&manual, "manual", false, "Paste the full callback URL instead of listening on loopback")
	login.Flags().BoolVar(&noBrowser, "no-browser", false, "Print the authorization URL without opening a browser")
	login.Flags().DurationVar(&loginTimeout, "login-timeout", 5*time.Minute, "Maximum time to complete SSO login")
	parent.AddCommand(login)
	parent.AddCommand(&cobra.Command{Use: "status", Short: "Show character authorizations and expiry without revealing credentials", Example: "eve auth status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		m, _, e := authManager(o)
		if e != nil {
			return e
		}
		p, e := m.List(cmd.Context())
		if e != nil {
			return credentialsError(e)
		}
		return printValue(cmd, o, p)
	}})
	parent.AddCommand(&cobra.Command{Use: "refresh", Short: "Refresh and persist the selected character's tokens", Example: "eve auth refresh --character 12345678", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		m, c, e := authManager(o)
		if e != nil {
			return e
		}
		p, _, e := m.Access(cmd.Context(), selectedCharacter(o), c.ClientID, true)
		if e != nil {
			return credentialsError(e)
		}
		return printValue(cmd, o, p)
	}})
	parent.AddCommand(&cobra.Command{Use: "scopes", Short: "List available scopes from the official bundled registry", Example: "eve auth scopes", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		names := []string{}
		for s := range availableScopes(r) {
			names = append(names, s)
		}
		sort.Strings(names)
		return printValue(cmd, o, names)
	}})
	var all bool
	logout := &cobra.Command{Use: "logout", Short: "Remove local credentials and profile (does not revoke CCP consent)", Example: "eve auth logout --character 12345678", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if all && selectedCharacter(o) != "" {
			return fmt.Errorf("--all and character selection are mutually exclusive")
		}
		m, _, e := authManager(o)
		if e != nil {
			return e
		}
		return credentialsError(m.Remove(cmd.Context(), selectedCharacter(o), all))
	}}
	logout.Flags().BoolVar(&all, "all", false, "Remove all locally stored character authorizations")
	parent.AddCommand(logout)
	characters := &cobra.Command{Use: "characters", Short: "List and select EVE character profiles", Example: "eve characters list"}
	root.AddCommand(characters)
	characters.AddCommand(&cobra.Command{Use: "list", Short: "List stored character identities, scopes, and active selection", Example: "eve characters list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		m, _, e := authManager(o)
		if e != nil {
			return e
		}
		p, e := m.List(cmd.Context())
		if e != nil {
			return credentialsError(e)
		}
		return printValue(cmd, o, p)
	}})
	characters.AddCommand(&cobra.Command{Use: "use <character-name-or-id>", Short: "Select the default character without changing other profiles", Example: "eve characters use 12345678", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		m, _, e := authManager(o)
		if e != nil {
			return e
		}
		p, e := m.Use(cmd.Context(), args[0])
		if e != nil {
			return credentialsError(e)
		}
		return printValue(cmd, o, p)
	}})
	characters.AddCommand(&cobra.Command{Use: "remove <character-name-or-id>", Short: "Remove a character and its local tokens", Example: "eve characters remove 12345678", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		m, _, e := authManager(o)
		if e != nil {
			return e
		}
		return credentialsError(m.Remove(cmd.Context(), args[0], false))
	}})
}
func availableScopes(r *spec.Registry) map[string]bool {
	scopes := map[string]bool{}
	for _, op := range r.Operations {
		for _, requirement := range op.Security {
			for scheme, names := range requirement {
				if scheme == "OAuth2" {
					for _, name := range names {
						scopes[name] = true
					}
				}
			}
		}
	}
	return scopes
}
func protected(op spec.Operation) bool {
	if len(op.Security) == 0 {
		return false
	}
	for _, alternative := range op.Security {
		if len(alternative) == 0 {
			return false
		}
	}
	return true
}

// loginScopes derives explicit consent requests from the same registry as dispatch.
func loginScopes(r *spec.Registry, scopes, args []string, all bool) ([]string, error) {
	known := availableScopes(r)
	if all && (len(scopes) > 0 || len(args) > 0) {
		return nil, fmt.Errorf("--all-scopes cannot be combined with explicit scopes")
	}
	requested := []string{}
	if all {
		for scope := range known {
			requested = append(requested, scope)
		}
	} else {
		for _, s := range scopes {
			requested = append(requested, strings.Fields(s)...)
		}
		for _, arg := range args {
			k, v, ok := strings.Cut(arg, "=")
			if !ok || k != "scope" {
				return nil, fmt.Errorf("expected scope=name or --scopes name1,name2")
			}
			requested = append(requested, strings.Fields(strings.ReplaceAll(v, ",", " "))...)
		}
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, s := range requested {
		if !known[s] {
			return nil, fmt.Errorf("unknown scope %q; use eve auth scopes", s)
		}
		if !seen[s] {
			clean = append(clean, s)
			seen[s] = true
		}
	}
	sort.Strings(clean)
	return clean, nil
}
