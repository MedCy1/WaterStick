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

// Android records the preferred home against the candidate set at the time it is set, so the
// set-home step must come after the disables (replace) and after the enables (restore).
func TestSwapOrder(t *testing.T) {
	r := replaceSteps()
	home := indexOf(r, "cmd package set-home-activity "+WaterOSHome)
	if home < 0 {
		t.Fatalf("replace must set WaterOS as home, got %v", r)
	}
	for _, pkg := range []string{HomeStarter, StockLauncher} {
		found := false
		for _, s := range r[:home] {
			found = found || s == "pm disable-user --user 0 "+pkg
		}
		if !found {
			t.Errorf("replace must disable %s before set-home-activity: %v", pkg, r)
		}
	}
	s := restoreSteps()
	if s[0] != "pm enable "+StockLauncher || indexOf(s, "cmd package set-home-activity "+StockHome) < 1 {
		t.Fatalf("restore must enable the stock launcher before setting it home, got %v", s)
	}
	for _, key := range []string{"NF_SEARCH_PACKAGE", "FF_SEARCH_PACKAGE"} {
		if indexOf(r, "settings put global "+key+" "+WaterOSPackage) < 0 || indexOf(s, "settings put global "+key+" "+StockLauncher) < 0 {
			t.Errorf("voice search key %s must follow the home owner", key)
		}
	}
}

func indexOf(steps []string, want string) int {
	for i, s := range steps {
		if s == want {
			return i
		}
	}
	return -1
}

func TestHomeComponent(t *testing.T) {
	out := "priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=true\r\ncom.medcy1.wateros.launcher/.MainActivity\r\n"
	if got := homeComponent(out); got != WaterOSHome {
		t.Fatalf("got %q", got)
	}
}

// Fire OS 8.1.8.6 refuses to touch firehomestarter: the user must see why, and the refusal to
// re-enable it during rollback must not be reported as a failed restore.
func TestReplaceProtectedPackage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake adb is a shell script")
	}
	fake := filepath.Join(t.TempDir(), "adb")
	script := `#!/bin/sh
case "$*" in
*"pm path"*) echo "package:/data/app/base.apk" ;;
*"pm disable-user"*firehomestarter*|*"pm enable"*firehomestarter*)
	echo "java.lang.SecurityException: Cannot disable a protected package: com.amazon.firehomestarter" >&2
	exit 255 ;;
*resolve-activity*) echo "com.amazon.firehomestarter/.HomeStarterActivity" ;;
esac
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	client := adb.NewClient(fake)
	pkgMgr, err := packages.NewManager(client)
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewCleaner(client, pkgMgr).ReplaceWithWaterOS(context.Background(), "test")
	if err == nil {
		t.Fatal("replace must fail on a protected package")
	}
	for _, want := range []string{"protects a system package", "SecurityException", "; stock home restored"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must contain %q", err, want)
		}
	}
}
