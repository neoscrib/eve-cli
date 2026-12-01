package cli

import (
	"encoding/json"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/config"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/output"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var Version = "0.1.0-dev"

type dependencies struct {
	manager func(string, string, auth.Provider) (*auth.Manager, error)
	service func(time.Duration) *auth.Service
	client  func(time.Duration) *esi.Client
}
type options struct {
	jq                                                  string
	queryTimeout                                        time.Duration
	query                                               *output.Query
	resolveIDs, refreshNames                            bool
	nameTTL, staticNameTTL, lookupTimeout               time.Duration
	lookupLimit                                         int
	nameLanguage                                        string
	dependencies                                        dependencies
	format, date, body, bodyFile, character, datasource string
	compact, dryRun, noCache, quiet, verbose, allPages  bool
	timeout                                             time.Duration
	page, maxPages                                      int
	headers                                             []string
}

func New(out, errOut io.Writer) (*cobra.Command, error) {
	return newCommand(out, errOut, dependencies{})
}
func newCommand(out, errOut io.Writer, d dependencies) (*cobra.Command, error) {
	cfg, e := config.Load()
	if e != nil {
		return nil, e
	}
	r, e := loadRegistry(cfg.CompatibilityDate)
	if e != nil {
		return nil, e
	}
	return commandTree(out, errOut, d, cfg, r)
}

// Documentation builds the real command tree with portable defaults and the
// bundled specification. It never reads user configuration, profiles, or caches.
func Documentation(out, errOut io.Writer) (*cobra.Command, error) {
	r, err := spec.Bundled()
	if err != nil {
		return nil, err
	}
	return commandTree(out, errOut, dependencies{}, config.Defaults(), r)
}

func commandTree(out, errOut io.Writer, d dependencies, cfg config.Config, r *spec.Registry) (*cobra.Command, error) {
	if d.manager == nil {
		d.manager = auth.NewManager
	}
	if d.service == nil {
		d.service = auth.NewService
	}
	if d.client == nil {
		d.client = esi.New
	}
	dynamicTTL, e := time.ParseDuration(cfg.NameCacheTTL)
	if e != nil || dynamicTTL < 0 {
		return nil, fmt.Errorf("invalid config name_cache_ttl")
	}
	staticTTL, e := time.ParseDuration(cfg.StaticNameCacheTTL)
	if e != nil || staticTTL < 0 {
		return nil, fmt.Errorf("invalid config static_name_cache_ttl")
	}
	o := &options{dependencies: d}
	root := &cobra.Command{Use: "eve", Short: "Explore EVE Online's official ESI API", Example: "eve api list filter=skills", SilenceUsage: true, SilenceErrors: true}
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if o.jq == "" {
			return nil
		}
		if o.format == "raw" {
			return fmt.Errorf("--jq cannot be combined with --output raw")
		}
		if o.queryTimeout <= 0 {
			return fmt.Errorf("jq-timeout must be positive")
		}
		var err error
		o.query, err = output.CompileQuery(o.jq)
		return err
	}
	root.SetOut(out)
	root.SetErr(errOut)
	f := root.PersistentFlags()
	f.StringVar(&o.jq, "jq", "", "jq expression applied to JSON before output formatting and table ID resolution")
	f.DurationVar(&o.queryTimeout, "jq-timeout", 2*time.Second, "Maximum JSON query evaluation time")
	f.StringVar(&o.format, "output", "json", "Output: json, jsonl, table, md (markdown), raw")
	f.BoolVar(&o.compact, "compact", false, "Emit compact JSON")
	f.DurationVar(&o.timeout, "timeout", 30*time.Second, "HTTP request timeout")
	f.StringVar(&o.date, "compatibility-date", cfg.CompatibilityDate, "Reviewed API date (YYYY-MM-DD)")
	f.BoolVar(&o.quiet, "quiet", false, "Suppress diagnostics")
	f.BoolVar(&o.verbose, "verbose", false, "Show operation diagnostics without credentials")
	f.StringVar(&o.character, "character", "", "Character profile name or ID (defaults to EVE_CHARACTER_ID, then active profile)")
	f.StringVar(&o.datasource, "datasource", "tranquility", "ESI datasource (tranquility)")
	f.BoolVar(&o.noCache, "no-cache", false, "Bypass in-memory HTTP cache")
	f.BoolVar(&o.resolveIDs, "resolve-ids", cfg.ResolveIDs, "Resolve recognized IDs to names in API tables")
	f.BoolVar(&o.refreshNames, "refresh-names", false, "Refresh names used by API tables, including static names")
	f.DurationVar(&o.nameTTL, "name-cache-ttl", dynamicTTL, "TTL for changeable names (0 retains until refresh)")
	f.DurationVar(&o.staticNameTTL, "static-name-cache-ttl", staticTTL, "TTL for static names (0 retains until refresh)")
	f.IntVar(&o.lookupLimit, "lookup-limit", 1000, "Maximum uncached IDs to look up for a table (0 uses cached names only, maximum 10000)")
	f.DurationVar(&o.lookupTimeout, "lookup-timeout", 10*time.Second, "Total time budget for table name lookups")
	root.AddCommand(&cobra.Command{Use: "version", Short: "Print build version", Example: "eve version", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		b, _ := json.Marshal(map[string]string{"version": Version, "compatibility_date": spec.CompatibilityDate})
		return writeOutput(cmd, o, b)
	}})
	api := &cobra.Command{Use: "api", Short: "Discover and invoke operations from the bundled official OpenAPI contract", Example: "eve api describe GetCharactersCharacterIdSkills"}
	root.AddCommand(api)
	api.AddCommand(&cobra.Command{Use: "list [filter=text]", Short: "List operations offline", Example: "eve api list filter=skills", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		filter := ""
		if len(args) > 0 {
			if !strings.HasPrefix(args[0], "filter=") {
				return fmt.Errorf("expected filter=text")
			}
			filter = strings.ToLower(strings.TrimPrefix(args[0], "filter="))
		}
		ops := []spec.Operation{}
		for _, op := range r.Operations {
			if strings.Contains(strings.ToLower(op.ID+" "+op.Path+" "+op.Summary), filter) {
				ops = append(ops, op)
			}
		}
		b, _ := json.Marshal(ops)
		return writeOutput(cmd, o, b)
	}})
	api.AddCommand(&cobra.Command{Use: "describe <operation-or-path>", Short: "Show parameters, request schemas, scopes, and responses", Example: "eve api describe GetCharactersCharacterIdSkills", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		op, _, e := r.Find(args[0], "")
		if e != nil {
			return e
		}
		b, _ := json.Marshal(r.Description(op))
		return writeOutput(cmd, o, b)
	}})
	examples := map[string]string{
		"call":   "eve api call GetCharactersCharacterIdSkills --output table",
		"get":    "eve api get /status --compact",
		"post":   "eve api post /universe/names --body '[34,35,36]' --dry-run",
		"put":    "eve api put /characters/12345678/mail/42 body.read=true --dry-run",
		"delete": "eve api delete /characters/12345678/mail/42 --dry-run",
	}
	for _, method := range []string{"call", "get", "post", "put", "delete"} {
		method := method
		c := &cobra.Command{Use: method + " <operation-or-path> [param=value ...]", Short: "Invoke a documented ESI operation", Example: examples[method], Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return invoke(cmd, r, o, method, args) }}
		c.Long = c.Short
		if method == "post" || method == "put" || method == "delete" {
			c.Long = "Invokes an ESI WRITE operation. Explicit invocation authorizes the request without prompting. Use --dry-run to inspect it first."
		}
		c.Long += "\n\nJSON bodies accept --body/--body-file or documented body.field=value assignments.\nStrings are literal; numbers and booleans use JSON syntax. Repeat scalar-array\nfields for each item. Nested object fields use dots; arrays of objects require JSON.\nDo not combine assignments with --body or --body-file. Inspect schemas with eve api describe."
		flags := c.Flags()
		flags.StringVar(&o.body, "body", "", "JSON request body")
		flags.StringVar(&o.bodyFile, "body-file", "", "Read JSON body from file, or - for stdin")
		addReadRequestFlags(c, o)
		c.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			choices := []string{}
			if len(args) == 0 {
				for _, op := range r.Operations {
					if (method == "call" || strings.EqualFold(method, op.Method)) && strings.HasPrefix(op.ID, toComplete) {
						choices = append(choices, op.ID+"\t"+op.Summary)
					}
				}
			} else {
				m := strings.ToUpper(method)
				if method == "call" {
					m = ""
				}
				if op, _, e := r.Find(args[0], m); e == nil {
					for _, p := range op.Parameters {
						value := p.Name + "="
						if strings.HasPrefix(value, toComplete) {
							choices = append(choices, value+"\t"+p.In+" parameter")
						}
					}
					for _, field := range r.BodyFields(op) {
						value := "body." + field.Path + "="
						if strings.HasPrefix(value, toComplete) {
							choices = append(choices, value+"\tbody "+parameterType(r, field.Schema))
						}
					}
				}
			}
			return choices, cobra.ShellCompDirectiveNoFileComp
		}
		api.AddCommand(c)
	}
	addAuth(root, r, o)
	addCharacter(root, r, o)
	addReadFamilies(root, r, o)
	addAgents(root, r, o)
	addConfig(root, out, o)
	addSpec(api, o)
	addNameCache(root, r, o)
	return root, nil
}

func addReadRequestFlags(c *cobra.Command, o *options) {
	flags := c.Flags()
	flags.StringArrayVar(&o.headers, "header", nil, "Explicit header key=value; Authorization is forbidden")
	flags.BoolVar(&o.dryRun, "dry-run", false, "Validate and print request without sending")
	flags.IntVar(&o.page, "page", 0, "Page number for documented page parameters")
	flags.BoolVar(&o.allPages, "all-pages", false, "Collect records using documented page-number, before/after, or legacy ID pagination (bounded)")
	flags.IntVar(&o.maxPages, "max-pages", 100, "Maximum pages to retrieve (1-1000)")
}

func invoke(cmd *cobra.Command, r *spec.Registry, o *options, method string, args []string) error {
	if e := validateNameOptions(o); e != nil {
		return e
	}
	if o.format != "json" && o.format != "jsonl" && o.format != "table" && o.format != "raw" && o.format != "md" && o.format != "markdown" {
		return fmt.Errorf("invalid output format")
	}
	if o.timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	if _, e := time.Parse("2006-01-02", o.date); e != nil {
		return fmt.Errorf("compatibility date must be YYYY-MM-DD")
	}
	if o.datasource != "tranquility" {
		return fmt.Errorf("only tranquility is supported by this snapshot")
	}
	if o.maxPages < 1 || o.maxPages > 1000 {
		return fmt.Errorf("max-pages must be 1-1000")
	}
	if o.page < 0 {
		return fmt.Errorf("page must be positive")
	}
	m := strings.ToUpper(method)
	if method == "call" {
		m = ""
	}
	op, paths, e := r.Find(args[0], m)
	if e != nil {
		return e
	}
	pairs, e := esi.Parse(args[1:])
	if e != nil {
		return e
	}

	selector := selectedCharacter(o)
	var profile auth.Profile
	manager, cfg, e := authManager(o)
	if e != nil {
		return e
	}
	needsAuth := protected(op)
	if needsAuth && !o.dryRun {
		profile, e = manager.Selected(cmd.Context(), selector)
		if e != nil {
			return credentialsError(e)
		}
	}
	fill := ""
	if profile.ID != "" {
		fill = profile.ID
	} else if selector != "" {
		if _, err := strconv.ParseInt(selector, 10, 64); err == nil {
			fill = selector
		} else {
			p, err := manager.Selected(cmd.Context(), selector)
			if err != nil {
				return credentialsError(err)
			}
			fill = p.ID
		}
	} else if needsAuth && o.dryRun {
		if p, err := manager.Selected(cmd.Context(), ""); err == nil {
			fill = p.ID
		}
	}
	has := paths["character_id"] != ""
	target := paths["character_id"]
	for _, pair := range pairs {
		if pair.Key == "character_id" || pair.Key == "path.character_id" {
			has = true
			target = pair.Value
		}
	}
	if needsAuth && isCharacterResource(op) && !o.dryRun && target != "" && target != profile.ID {
		return fmt.Errorf("character_id differs from selected profile; select the matching character with --character")
	}
	if !has && fill != "" && isCharacterResource(op) {
		for _, p := range op.Parameters {
			if p.In == "path" && p.Name == "character_id" {
				pairs = append(pairs, esi.Pair{Key: "path.character_id", Value: fill})
			}
		}
	}
	if o.page > 0 {
		pairs = append(pairs, esi.Pair{Key: "query.page", Value: fmt.Sprint(o.page)})
	}
	var paging paginationPlan
	if o.allPages {
		paging, e = preparePagination(r, op, pairs, o)
		if e != nil {
			return e
		}
	}
	if o.body != "" && o.bodyFile != "" {
		return fmt.Errorf("--body and --body-file are mutually exclusive")
	}
	if cmd.Flags().Changed("body") || cmd.Flags().Changed("body-file") {
		for _, pair := range pairs {
			if strings.HasPrefix(pair.Key, "body.") {
				return fmt.Errorf("body.field assignments cannot be combined with --body or --body-file")
			}
		}
	}
	body := []byte(o.body)
	if o.bodyFile != "" {
		var rd io.Reader
		if o.bodyFile == "-" {
			rd = cmd.InOrStdin()
		} else {
			f, e := os.Open(o.bodyFile)
			if e != nil {
				return e
			}
			defer f.Close()
			rd = f
		}
		body, e = io.ReadAll(io.LimitReader(rd, esi.MaxResponseBytes+1))
		if e != nil {
			return e
		}
		if len(body) > esi.MaxResponseBytes {
			return fmt.Errorf("request body too large")
		}
	}
	req, e := esi.Build(r, op, paths, pairs, body, o.date)
	if e != nil {
		return e
	}
	for _, h := range o.headers {
		key, value, ok := strings.Cut(h, "=")
		if !ok || key == "" {
			return fmt.Errorf("expected --header key=value")
		}
		if strings.EqualFold(key, "Authorization") || strings.EqualFold(key, "Proxy-Authorization") || strings.EqualFold(key, "Cookie") {
			return fmt.Errorf("credential headers are managed and cannot be supplied")
		}
		if strings.EqualFold(key, "X-Compatibility-Date") || strings.EqualFold(key, "Host") || strings.EqualFold(key, "X-Tenant") {
			return fmt.Errorf("managed header %s", key)
		}
		if strings.ContainsAny(key+value, "\r\n") {
			return fmt.Errorf("invalid header")
		}
		req.Header.Set(key, value)
	}
	req.Header.Set("User-Agent", cfg.UserAgent)
	if o.dryRun {
		b, _ := json.Marshal(req)
		return writeOutput(cmd, o, b)
	}
	if needsAuth {
		if !auth.ScopesSatisfied(op.Security, profile.Scopes) {
			return &Failure{Code: 4, Err: fmt.Errorf("missing required scopes %v; reauthorize with eve auth login --scopes <required-scopes>", op.Security)}
		}
		current, token, err := manager.Access(cmd.Context(), profile.ID, cfg.ClientID, false)
		if err != nil {
			return credentialsError(err)
		}
		if !auth.ScopesSatisfied(op.Security, current.Scopes) {
			return &Failure{Code: 4, Err: fmt.Errorf("refreshed token lacks required scopes; reauthorize with eve auth login --scopes <required-scopes>")}
		}
		req.Header.Set("Authorization", "Bearer "+token.AccessToken)
		req.RateIdentity = cfg.ClientID + ":" + current.ID
	}
	if o.verbose && !o.quiet {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s %s (%s)\n", op.Method, op.Path, op.ID)
	}
	client := o.dependencies.client(o.timeout)
	response, e := client.Do(cmd.Context(), req, o.noCache)
	if e != nil {
		return fmt.Errorf("%s: %w", op.ID, e)
	}
	if !o.allPages {
		return writeAPIResponse(cmd, response.Body, r, op, o, client, req)
	}
	render := func(b []byte) error { return writeAPIResponse(cmd, b, r, op, o, client, req) }
	if paging.cursor != nil {
		e = paginateCursor(cmd, client, req, response, o, r, paging, render)
	} else if paging.id != nil {
		e = paginateID(cmd, client, req, response, o, r, paging.id, render)
	} else {
		e = paginate(cmd, client, req, response, o, render)
	}
	if e != nil {
		return &Failure{Code: 7, Err: e}
	}
	return nil
}
func addConfig(root *cobra.Command, out io.Writer, o *options) {
	c := &cobra.Command{Use: "config", Short: "Manage non-secret configuration", Example: "eve config show"}
	root.AddCommand(c)
	c.AddCommand(&cobra.Command{Use: "path", Short: "Show configuration file path", Example: "eve config path", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		p, e := config.Path()
		if e != nil {
			return e
		}
		b, _ := json.Marshal(p)
		return writeOutput(cmd, o, b)
	}}, &cobra.Command{Use: "show", Short: "Show non-secret configuration", Example: "eve config show", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		cfg, e := config.Load()
		if e != nil {
			return e
		}
		b, _ := json.Marshal(cfg)
		return writeOutput(cmd, o, b)
	}}, &cobra.Command{Use: "set <key> <value>", Short: "Set configuration (client_id, redirect_uri, credential_store, compatibility_date, user_agent, resolve_ids, name_cache_ttl, static_name_cache_ttl)", Example: "eve config set client_id your-application-id", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, e := config.Load()
		if e != nil {
			return e
		}
		switch args[0] {
		case "resolve_ids":
			v, e := strconv.ParseBool(args[1])
			if e != nil {
				return fmt.Errorf("resolve_ids must be true or false")
			}
			cfg.ResolveIDs = v
		case "name_cache_ttl", "static_name_cache_ttl":
			duration, e := time.ParseDuration(args[1])
			if e != nil || duration < 0 {
				return fmt.Errorf("TTL must be a nonnegative Go duration, e.g. 24h or 0")
			}
			if args[0] == "name_cache_ttl" {
				cfg.NameCacheTTL = args[1]
			} else {
				cfg.StaticNameCacheTTL = args[1]
			}
		case "credential_store":
			if args[1] != "keyring" && args[1] != "file" {
				return fmt.Errorf("credential_store must be keyring or file")
			}
			if cfg.CredentialStore != args[1] {
				path, err := config.Path()
				if err != nil {
					return err
				}
				m, err := auth.NewManager(filepath.Dir(path), cfg.CredentialStore, nil)
				if err != nil {
					return err
				}
				profiles, err := m.List(cmd.Context())
				if err != nil {
					return err
				}
				if len(profiles.Characters) > 0 {
					return fmt.Errorf("log out all profiles with eve auth logout --all before changing credential_store")
				}
			}
			cfg.CredentialStore = args[1]
		case "client_id":
			cfg.ClientID = args[1]
		case "redirect_uri":
			cfg.RedirectURI = args[1]
		case "user_agent":
			cfg.UserAgent = args[1]
		case "compatibility_date":
			if _, e := time.Parse("2006-01-02", args[1]); e != nil {
				return e
			}
			cfg.CompatibilityDate = args[1]
		default:
			return fmt.Errorf("unknown configuration key %q", args[0])
		}
		return config.Save(cfg)
	}})
}
