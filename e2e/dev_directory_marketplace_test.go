package e2e_test

// dev_directory_marketplace_test.go covers dev, undev and repair for a plugin
// of a directory marketplace, which dev repoints at the checkout holding the
// dev path.

import (
	"os"
	"path/filepath"
	"testing"
)

// marketplaceSourcePath returns the source path known_marketplaces.json
// records for mpName.
func marketplaceSourcePath(t *testing.T, home, mpName string) string {
	t.Helper()
	var mps map[string]struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
	}
	readJSON(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), &mps)
	return mps[mpName].Source.Path
}

// declaredMarketplacePath returns the source path the user settings declare
// for mpName in extraKnownMarketplaces.
func declaredMarketplacePath(t *testing.T, home, mpName string) string {
	t.Helper()
	var settings struct {
		Extra map[string]struct {
			Source struct {
				Path string `json:"path"`
			} `json:"source"`
		} `json:"extraKnownMarketplaces"`
	}
	readJSON(t, filepath.Join(home, ".claude", "settings.json"), &settings)
	return settings.Extra[mpName].Source.Path
}

// newCheckout writes a second copy of the marketplace tree, as a git worktree
// of the marketplace repository would hold it. Returns its resolved root.
func newCheckout(t *testing.T, mpName string, plugins []pluginSpec) string {
	t.Helper()
	dir := t.TempDir()
	writeMarketplaceTree(t, dir, mpName, plugins)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func setupDirectoryMarketplace(t *testing.T, plugins []pluginSpec) (home, origin string) {
	t.Helper()
	home = setupHome(t)
	newMarketplace(t, home, "test-mp", plugins)
	for _, p := range plugins {
		installPlugin(t, home, p.name+"@test-mp")
	}
	return home, marketplaceSourcePath(t, home, "test-mp")
}

func assertMarketplaceAt(t *testing.T, home, want string) {
	t.Helper()
	if got := marketplaceSourcePath(t, home, "test-mp"); got != want {
		t.Errorf("known_marketplaces.json source = %q, want %q", got, want)
	}
	if got := declaredMarketplacePath(t, home, "test-mp"); got != want {
		t.Errorf("extraKnownMarketplaces source = %q, want %q", got, want)
	}
}

func TestDev_directoryMarketplace_repointsMarketplaceAtCheckout(t *testing.T) {
	home, _ := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	checkout := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})

	out := mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))

	assertMarketplaceAt(t, home, checkout)
	assertContains(t, out, checkout)
}

func TestUndev_directoryMarketplace_restoresOrigin(t *testing.T) {
	home, origin := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	checkout := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))

	mustCplugins(t, home, "undev", "hello@test-mp")

	assertMarketplaceAt(t, home, origin)
	assertUnderCache(t, home, installPath(t, home, "hello@test-mp"))
}

func TestDev_directoryMarketplace_secondCheckoutKeepsOrigin(t *testing.T) {
	home, origin := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	first := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	second := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})

	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(first, "plugins", "hello"))
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(second, "plugins", "hello"))
	assertMarketplaceAt(t, home, second)

	mustCplugins(t, home, "undev", "hello@test-mp")
	assertMarketplaceAt(t, home, origin)
}

func TestDev_directoryMarketplace_backToOriginRestoresIt(t *testing.T) {
	home, origin := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	checkout := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))

	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(origin, "plugins", "hello"))

	assertMarketplaceAt(t, home, origin)
	os.RemoveAll(checkout)
	out := mustCplugins(t, home, "repair")
	assertNotContains(t, out, "marketplace")
}

func TestRepair_directoryMarketplace_checkoutGone_restoresOrigin(t *testing.T) {
	home, origin := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	checkout := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))

	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}
	mustCplugins(t, home, "repair")

	assertMarketplaceAt(t, home, origin)
}

func TestDev_directoryMarketplace_standaloneDir_warnsAndKeepsMarketplace(t *testing.T) {
	home, origin := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	src := newPluginSource(t, "hello", "0.1.0")

	stdout, stderr, err := runCplugins(t, home, "dev", "hello@test-mp", src)
	mustSucceed(t, "cplugins dev", stdout, stderr, err)

	assertContains(t, stderr, "loads from")
	assertMarketplaceAt(t, home, origin)
}

func TestDev_directoryMarketplace_otherPluginInAnotherCheckout_refuses(t *testing.T) {
	plugins := []pluginSpec{{"hello", "0.1.0"}, {"bye", "0.1.0"}}
	home, _ := setupDirectoryMarketplace(t, plugins)
	first := newCheckout(t, "test-mp", plugins)
	second := newCheckout(t, "test-mp", plugins)
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(first, "plugins", "hello"))

	_, _, err := runCplugins(t, home, "dev", "bye@test-mp", filepath.Join(second, "plugins", "bye"))

	if err == nil {
		t.Fatal("expected dev to refuse a second checkout of the same marketplace")
	}
	assertMarketplaceAt(t, home, first)
}

func TestRepair_directoryMarketplace_standaloneDevKeyDoesNotBlockRestore(t *testing.T) {
	plugins := []pluginSpec{{"hello", "0.1.0"}, {"bye", "0.1.0"}}
	home, origin := setupDirectoryMarketplace(t, plugins)
	checkout := newCheckout(t, "test-mp", plugins)
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))
	mustCplugins(t, home, "dev", "bye@test-mp", newPluginSource(t, "bye", "0.1.0"))

	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}
	mustCplugins(t, home, "repair")

	assertMarketplaceAt(t, home, origin)
}

func TestDev_directoryMarketplace_fromRemovedCheckoutToAnother(t *testing.T) {
	home, origin := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	first := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	second := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(first, "plugins", "hello"))
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}

	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(second, "plugins", "hello"))
	assertMarketplaceAt(t, home, second)

	mustCplugins(t, home, "undev", "hello@test-mp")
	assertMarketplaceAt(t, home, origin)
}

func TestRepair_directoryMarketplace_repointedByUser_leftAlone(t *testing.T) {
	home, _ := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	checkout := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	elsewhere := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))
	mustClaudeOK(t, home, "plugin", "marketplace", "add", elsewhere)
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}

	mustCplugins(t, home, "repair")

	assertMarketplaceAt(t, home, elsewhere)
}

func TestRepair_directoryMarketplace_removedByUser_notAddedBack(t *testing.T) {
	home, _ := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	checkout := newCheckout(t, "test-mp", []pluginSpec{{"hello", "0.1.0"}})
	mustCplugins(t, home, "dev", "hello@test-mp", filepath.Join(checkout, "plugins", "hello"))
	mustClaudeOK(t, home, "plugin", "marketplace", "remove", "test-mp")
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}

	mustCplugins(t, home, "repair")

	if got := marketplaceSourcePath(t, home, "test-mp"); got != "" {
		t.Errorf("repair added back a removed marketplace at %q", got)
	}
}

func TestDev_unreadableMarketplaces_stillPatchesInstallPath(t *testing.T) {
	home, _ := setupDirectoryMarketplace(t, []pluginSpec{{"hello", "0.1.0"}})
	km := filepath.Join(home, ".claude", "plugins", "known_marketplaces.json")
	if err := os.WriteFile(km, []byte("{truncated"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := newPluginSource(t, "hello", "0.1.0")

	mustCplugins(t, home, "dev", "hello@test-mp", src)

	resolved, _ := filepath.EvalSymlinks(src)
	if got := installPath(t, home, "hello@test-mp"); got != resolved {
		t.Errorf("installPath = %q, want %q", got, resolved)
	}
}
