package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Evaneos/cplugins/internal/claude"
	"github.com/spf13/cobra"
)

var devCmd = &cobra.Command{
	Use:   "dev <plugin@marketplace> <path>",
	Short: "Point a plugin's installPath directly to a local source directory",
	Long: `Patch installed_plugins.json so the plugin loads directly from a local
directory instead of the marketplace cache. Changes to the source are
immediately reflected on the next /reload-plugins without any session restart.

For a directory marketplace, when path is the plugin's folder inside another
checkout of that marketplace (a git worktree, say), dev also repoints the
marketplace at that checkout, for all its plugins; undev points it back.`,
	Args:              cobra.ExactArgs(2),
	ValidArgsFunction: completeDevArgs,
	RunE:              runDev,
}

func init() {
	rootCmd.AddCommand(devCmd)
}

func runDev(cmd *cobra.Command, args []string) error {
	plugins, err := claude.ParseInstalledPlugins(installedPluginsPath())
	if err != nil {
		return fmt.Errorf("reading installed plugins: %w", err)
	}

	key := args[0]
	plugin, ok := plugins[key]
	if !ok {
		return fmt.Errorf("plugin %q not found in installed_plugins.json", key)
	}

	devPath, err := filepath.EvalSymlinks(args[1])
	if err != nil {
		return fmt.Errorf("resolving path %q: %w", args[1], err)
	}

	pluginJSON := filepath.Join(devPath, ".claude-plugin", "plugin.json")
	if _, err := os.Stat(pluginJSON); err != nil {
		return fmt.Errorf("no plugin.json at %s — is this a valid plugin directory?", pluginJSON)
	}

	state := loadDevState(cmd.ErrOrStderr())
	marketplaces, err := claude.ParseMarketplaces(marketplacesPath())
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "⚠ reading marketplaces: %v; a directory marketplace is left as is\n", err)
	}
	undoRepoint := func() {}
	if mp, ok := marketplaces[plugin.Marketplace]; ok && mp.IsDirectory() {
		if undoRepoint, err = repointForDev(cmd.OutOrStdout(), cmd.ErrOrStderr(), state, plugin, mp, devPath); err != nil {
			return err
		}
	}
	if err := state.record(key, devPath); err != nil {
		undoRepoint()
		return fmt.Errorf("recording dev mode: %w", err)
	}
	if err := claude.PatchInstallPaths(installedPluginsPath(), key, func(_, _ string) string {
		return devPath
	}); err != nil {
		_ = state.forget(key)
		undoRepoint()
		return fmt.Errorf("patching installPath: %w", err)
	}

	fmt.Fprintf(cmd.OutOrStdout(), "dev: %s → %s\n", key, devPath)
	fmt.Fprintln(cmd.OutOrStdout(), "Run /reload-plugins in Claude Code to pick up changes.")
	return nil
}

func completeDevArgs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return completeInstalledPlugins(cmd, args, toComplete)
	default:
		return nil, cobra.ShellCompDirectiveDefault
	}
}
