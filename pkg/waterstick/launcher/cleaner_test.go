package launcher

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MedCy1/WaterStick/pkg/waterstick/adb"
	"github.com/MedCy1/WaterStick/pkg/waterstick/packages"
)

func TestDefaultCleanOptions(t *testing.T) {
	opts := DefaultCleanOptions()
	if !opts.DisableAutoplay {
		t.Errorf("expected DisableAutoplay to be true")
	}
	if !opts.MuteBanner {
		t.Errorf("expected MuteBanner to be true")
	}
	if !opts.FreezeAdRows {
		t.Errorf("expected FreezeAdRows to be true")
	}
	if !opts.SpeedupUI {
		t.Errorf("expected SpeedupUI to be true")
	}
	if opts.AnimationScale != 0.5 {
		t.Errorf("expected AnimationScale to be 0.5, got %f", opts.AnimationScale)
	}
	if !opts.ClearCache {
		t.Errorf("expected ClearCache to be true")
	}
}

func TestCommercialAdPackagesList(t *testing.T) {
	if len(CommercialAdPackages) == 0 {
		t.Fatalf("expected CommercialAdPackages to contain packages")
	}

	expected := map[string]bool{
		"com.amazon.kso.blackbird":         true,
		"com.amazon.media.recommendations": true,
		"com.amazon.shoptv.client":         true,
		"com.amazon.shoptv.firetv.client":  true,
		"com.amazon.gamehub":               true,
		"com.amazon.ftvads.deeplinking":     true,
	}

	for _, pkg := range CommercialAdPackages {
		if !expected[pkg] {
			t.Errorf("unexpected package in CommercialAdPackages: %s", pkg)
		}
	}
}

// An animator scale below 1.0 stops the stock side menu from opening Settings (Fire OS 8.1.8.6).
func TestCleanKeepsAnimatorScale(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake adb is a shell script")
	}
	dir := t.TempDir()
	fake, log := filepath.Join(dir, "adb"), filepath.Join(dir, "log")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	client := adb.NewClient(fake)
	pkgMgr, err := packages.NewManager(client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewCleaner(client, pkgMgr).Clean(context.Background(), "test", CleanOptions{SpeedupUI: true, AnimationScale: 0}); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"window_animation_scale 0.0", "transition_animation_scale 0.0", "animator_duration_scale 1.0"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("clean must run %q, got:\n%s", want, out)
		}
	}
}

func TestSideMenuBlocked(t *testing.T) {
	for scale, want := range map[string]bool{"0.5": true, "0.0": true, "1.0": false, "1": false, "null": false, "": false} {
		if got := sideMenuBlocked(scale); got != want {
			t.Errorf("sideMenuBlocked(%q) = %v, want %v", scale, got, want)
		}
	}
}
