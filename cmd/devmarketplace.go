package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Evaneos/cplugins/internal/claude"
)

// Claude Code loads a directory-marketplace plugin from the marketplace folder
// and ignores its installPath, so dev repoints the marketplace at the checkout
// holding the dev path (`claude plugin marketplace add`) and records, under
// the dev state's "marketplaces" key, its previous source and the checkout it
// set, for undev and repair to point it back.

type marketplaceRecord struct {
	origin   string // source before dev repointed it
	checkout string // source dev set
}

func (s *devState) marketplace(name string) marketplaceRecord {
	entry, _ := s.marketplaces[name].(map[string]any)
	origin, _ := entry["origin"].(string)
	checkout, _ := entry["checkout"].(string)
	return marketplaceRecord{origin: origin, checkout: checkout}
}

func (s *devState) marketplaceNames() []string {
	names := make([]string, 0, len(s.marketplaces))
	for name := range s.marketplaces {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *devState) recordMarketplace(name string, r marketplaceRecord) error {
	s.marketplaces[name] = map[string]any{"origin": r.origin, "checkout": r.checkout}
	return s.save()
}

func (s *devState) forgetMarketplace(name string) error {
	if _, ok := s.marketplaces[name]; !ok {
		return nil
	}
	delete(s.marketplaces, name)
	return s.save()
}

// devKeysUnder returns the recorded dev-mode keys of marketplace name, other
// than except, whose dev path exists inside dir.
func (s *devState) devKeysUnder(name, dir, except string) []string {
	var keys []string
	for _, key := range s.keys() {
		if key == except || marketplaceOfKey(key) != name {
			continue
		}
		if p := s.path(key); isUnder(p, dir) && isPluginDir(p) {
			keys = append(keys, key)
		}
	}
	return keys
}

func marketplaceOfKey(key string) string {
	i := strings.LastIndex(key, "@")
	if i < 0 {
		return ""
	}
	return key[i+1:]
}

// checkoutRoot walks up from devPath to the tree whose marketplace.json
// declares marketplace mpName and lists plugin name at devPath. Returns "" when
// devPath lies in no such tree.
func checkoutRoot(mpName, name, devPath string) string {
	for dir := devPath; ; dir = filepath.Dir(dir) {
		if got, err := claude.MarketplaceName(dir); err == nil && got == mpName {
			if src, err := claude.PluginSourceDir(dir, name); err == nil && samePath(src, devPath) {
				return dir
			}
			return ""
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// samePath reports whether a and b name the same directory once symlinks are
// resolved (macOS /var → /private/var). A path that no longer exists compares
// as written.
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

func isUnder(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// pointMarketplace makes Claude Code load the marketplace from dir. A
// marketplace already added under the same name is repointed, its installed
// plugins kept.
func pointMarketplace(dir string) error {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return fmt.Errorf("repointing a directory marketplace needs the claude CLI in PATH: %w", err)
	}
	if out, err := exec.Command(bin, "plugin", "marketplace", "add", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("claude plugin marketplace add %s: %w\n%s", dir, err, out)
	}
	return nil
}

// repointForDev points the directory marketplace of plugin at the checkout
// holding devPath, or back at its recorded origin when devPath lies in it.
// A devPath outside any checkout of the marketplace only gets a warning.
// The returned undo points the marketplace back where it was, for a dev that
// fails afterwards.
func repointForDev(out, warn io.Writer, state *devState, plugin *claude.Plugin, mp *claude.Marketplace, devPath string) (undo func(), err error) {
	noop := func() {}
	root := checkoutRoot(mp.Name, plugin.Name, devPath)
	if root == "" {
		fmt.Fprintf(warn, "⚠ %s comes from directory marketplace %q, which Claude Code loads from %s. Point dev at the plugin inside a checkout of the marketplace (a git worktree, say) to load it from there.\n", plugin.Key, mp.Name, mp.SourcePath)
		return noop, nil
	}

	rec := state.marketplace(mp.Name)
	if rec.checkout != "" && !samePath(root, rec.checkout) {
		if others := state.devKeysUnder(mp.Name, rec.checkout, plugin.Key); len(others) > 0 {
			return noop, fmt.Errorf("%s is in dev mode from %s, the checkout marketplace %q points at: undev it first", others[0], rec.checkout, mp.Name)
		}
	}

	prev := rec
	restoreRecord := func() {
		if prev.origin == "" {
			_ = state.forgetMarketplace(mp.Name)
		} else {
			_ = state.recordMarketplace(mp.Name, prev)
		}
	}
	undo = func() {
		if pointMarketplace(mp.SourcePath) == nil {
			restoreRecord()
		}
	}

	switch {
	case rec.origin != "" && samePath(root, rec.origin):
		if err := pointMarketplace(rec.origin); err != nil {
			return noop, err
		}
		fmt.Fprintf(out, "marketplace %s → %s (back at its source)\n", mp.Name, rec.origin)
		return undo, state.forgetMarketplace(mp.Name)
	case samePath(root, mp.SourcePath):
		return noop, nil
	}

	if rec.origin == "" {
		rec.origin = mp.SourcePath
	}
	rec.checkout = root
	if err := state.recordMarketplace(mp.Name, rec); err != nil {
		return noop, fmt.Errorf("recording marketplace origin: %w", err)
	}
	if err := pointMarketplace(root); err != nil {
		restoreRecord()
		return noop, err
	}
	fmt.Fprintf(out, "marketplace %s → %s (all its plugins load from there)\n", mp.Name, root)
	return undo, nil
}

// restoreMarketplace points marketplace name back at its recorded origin once
// no dev path is left in the checkout dev set, or that checkout is gone. A
// marketplace removed or repointed since only has its record dropped. Reports
// whether it repointed the marketplace.
func restoreMarketplace(out io.Writer, state *devState, marketplaces map[string]*claude.Marketplace, name string) (bool, error) {
	rec := state.marketplace(name)
	if rec.origin == "" {
		return false, nil
	}
	mp, ok := marketplaces[name]
	if !ok || !mp.IsDirectory() || !samePath(mp.SourcePath, rec.checkout) {
		return false, state.forgetMarketplace(name)
	}
	if _, err := os.Stat(rec.checkout); err == nil && len(state.devKeysUnder(name, rec.checkout, "")) > 0 {
		return false, nil
	}
	if err := pointMarketplace(rec.origin); err != nil {
		return false, err
	}
	fmt.Fprintf(out, "marketplace %s → %s (back at its source)\n", name, rec.origin)
	return true, state.forgetMarketplace(name)
}
