package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/names"
	"github.com/neoscrib/eve-cli/internal/output"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

func validateNameOptions(o *options) error {
	if o.nameTTL < 0 || o.staticNameTTL < 0 {
		return fmt.Errorf("name cache TTLs must be nonnegative (0 retains names until refresh)")
	}
	if o.lookupLimit < 0 || o.lookupLimit > 10000 {
		return fmt.Errorf("lookup-limit must be between 0 and 10000")
	}
	if o.lookupTimeout <= 0 {
		return fmt.Errorf("lookup-timeout must be positive")
	}
	return nil
}
func nameResolver(r *spec.Registry, c *esi.Client, o *options, language, userAgent string) (*names.Resolver, error) {
	base, e := names.Directory()
	if e != nil {
		return nil, e
	}
	cache, e := names.Namespace(base, o.date, language)
	if e != nil {
		return nil, e
	}
	return &names.Resolver{Registry: r, Client: c, Cache: cache, Options: names.Options{DynamicTTL: o.nameTTL, StaticTTL: o.staticNameTTL, Refresh: o.refreshNames, NoCache: o.noCache, Limit: o.lookupLimit, MaxRequests: 32, CompatibilityDate: o.date, Language: language, UserAgent: userAgent}}, nil
}
func writeAPIResponse(cmd *cobra.Command, b []byte, r *spec.Registry, op spec.Operation, o *options, client *esi.Client, request esi.Request) error {
	filtered, e := filterResponse(cmd, o, b)
	if e != nil {
		return e
	}
	b = filtered
	if o.format != "table" && o.format != "md" && o.format != "markdown" {
		return output.Write(cmd.OutOrStdout(), b, o.format, o.compact)
	}
	table := output.TableOptions{Markdown: o.format != "table", Context: cmd.Context(), ScalarField: scalarIDField(op.Path)}
	if o.resolveIDs {
		table.Resolve = func(ctx context.Context, keys []names.Key) (map[names.Key]string, error) {
			language := request.Header.Get("Accept-Language")
			if language == "" {
				language = "en"
			}
			resolver, e := nameResolver(r, client, o, language, request.Header.Get("User-Agent"))
			if e != nil {
				if !o.quiet {
					fmt.Fprintln(cmd.ErrOrStderr(), "Name cache unavailable; leaving IDs numeric.")
				}
				return nil, nil
			}
			parent := ctx
			ctx, cancel := context.WithTimeout(ctx, o.lookupTimeout)
			defer cancel()
			resolved, report := resolver.Resolve(ctx, keys)
			if parent.Err() != nil {
				return nil, parent.Err()
			}
			if !o.quiet {
				if report.Unresolved > 0 {
					fmt.Fprintf(cmd.ErrOrStderr(), "Could not resolve %d IDs within lookup limits; leaving them numeric.\n", report.Unresolved)
				}
				if report.CacheError {
					fmt.Fprintln(cmd.ErrOrStderr(), "Some public names could not be saved to the name cache.")
				}
			}
			return resolved, nil
		}
	}
	return output.WriteTable(cmd.OutOrStdout(), b, table)
}
func scalarIDField(path string) string {
	switch path {
	case "/alliances":
		return "alliance_id"
	case "/corporations/npccorps":
		return "corporation_id"
	case "/universe/types":
		return "type_id"
	case "/universe/groups":
		return "group_id"
	case "/universe/categories":
		return "category_id"
	case "/universe/regions":
		return "region_id"
	case "/universe/constellations":
		return "constellation_id"
	case "/universe/systems":
		return "solar_system_id"
	}
	return "value"
}
func addNameCache(root *cobra.Command, r *spec.Registry, o *options) {
	parent := &cobra.Command{Use: "cache", Short: "Manage local caches", Example: "eve cache names refresh"}
	group := &cobra.Command{Use: "names", Short: "Manage cached public ID names (credentials are stored separately)", Example: "eve cache names refresh"}
	root.AddCommand(parent)
	parent.AddCommand(group)
	group.AddCommand(&cobra.Command{Use: "path", Short: "Show the public name-cache root", Example: "eve cache names path", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path, e := names.Directory()
		if e != nil {
			return e
		}
		return printValue(cmd, o, path)
	}})
	group.AddCommand(&cobra.Command{Use: "refresh", Short: "Refresh cached names for the selected compatibility date and language", Long: "Refresh public names already present in the selected cache namespace, including static names. Requests use the official ESI contract. Bounded by --lookup-limit, --lookup-timeout, and 32 lookup requests; run again with a narrower table and --refresh-names for any remaining IDs.", Example: "eve cache names refresh --lookup-limit 10000 --lookup-timeout 1m", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if e := validateNameOptions(o); e != nil {
			return e
		}
		if o.noCache {
			return fmt.Errorf("cache refresh cannot be combined with --no-cache")
		}
		if o.timeout <= 0 {
			return fmt.Errorf("timeout must be positive")
		}
		cfg, e := authConfig()
		if e != nil {
			return e
		}
		resolver, e := nameResolver(r, o.dependencies.client(o.timeout), o, o.nameLanguage, cfg.UserAgent)
		if e != nil {
			return e
		}
		keys, e := resolver.Cache.Keys(10000)
		if e != nil {
			return e
		}
		resolver.Options.Refresh = true
		ctx, cancel := context.WithTimeout(cmd.Context(), o.lookupTimeout)
		defer cancel()
		_, report := resolver.Resolve(ctx, keys)
		if e = printValue(cmd, o, report); e != nil {
			return e
		}
		if report.Unresolved > 0 || report.CacheError {
			return fmt.Errorf("name cache refresh incomplete; some IDs could not be resolved or saved")
		}
		return nil
	}})
	group.PersistentFlags().StringVar(&o.nameLanguage, "language", "en", "Name-cache language: en, de, fr, ja, ru, zh, ko, es")
	group.AddCommand(&cobra.Command{Use: "clear", Short: "Remove public cached names for all dates and languages", Example: "eve cache names clear", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path, e := names.Directory()
		if e != nil {
			return e
		} // Delete only the dedicated public-name cache, never config or credentials.
		if filepath.Base(path) != "names" {
			return fmt.Errorf("invalid name cache path")
		}
		return os.RemoveAll(path)
	}})
}
