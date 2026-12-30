package launcher

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Components involved in swapping the Fire OS home screen.
//
// Findings from the decompiled com.amazon.firehomestarter (research/decompiled/firehomestarter):
//   - HomeStarterActivity holds the HOME filter at priority 1. Fire OS's PackageManager returns the
//     highest-priority HOME candidate before consulting the user's preferred home, and it clamps
//     every non-system app's intent-filter priority to 0, so a sideloaded launcher can never win
//     while firehomestarter is enabled.
//   - HomeActivityResolver skips every MAIN_HOME activity whose priority is <= 0, then
//     EnableComponentStartStrategy re-enables com.amazon.tv.launcher's HomeActivity_vNext.
//     If that launcher is disabled, HomeStrategyExecutor shows a spinner and retries every
//     5 s forever: the "black screen / bootloop" seen when the stock launcher is disabled alone.
//
// Voice search: com.amazon.vizzini (LauncherSearchUtils / LauncherPackageRetriever) sends
// com.amazon.tv.action.SHOW_SEARCH_RESULTS (extras term/text/source) and SHOW_TEXT_SEARCH to the
// package named in Settings.Global NF_SEARCH_PACKAGE (remote mic) and FF_SEARCH_PACKAGE (far
// field), defaulting to com.amazon.tv.launcher, which rewrites the key on every start. Pointing
// both keys at WaterOS routes "Alexa, search ..." to WaterOS's own search screen.
// Fire OS 8.1.8.6 ignores these keys: Alexa targets the stock launcher even when it is disabled
// (docs/REVERSE_ENGINEERING.md, Fire OS 8.1.8.6 notes).
//
// The safe swap therefore disables firehomestarter AND the stock launcher (both user-space,
// reversible with `pm enable`), then pins WaterOS as the home activity. With both gone the HOME
// candidates are WaterOS (priority 0) and Settings' FallbackHome (priority -1000), so WaterOS
// wins on every Home press and at boot.
const (
	WaterOSPackage = "com.medcy1.wateros.launcher"
	WaterOSHome    = WaterOSPackage + "/.MainActivity"
	StockLauncher  = "com.amazon.tv.launcher"
	StockHome      = StockLauncher + "/.ui.HomeActivity_vNext"
	HomeStarter    = "com.amazon.firehomestarter"

	resolveHomeCmd = "cmd package resolve-activity --brief -a android.intent.action.MAIN -c android.intent.category.HOME"
)

// HomeStatus describes who owns the Home button.
type HomeStatus struct {
	WaterOSInstalled bool   `json:"wateros_installed"`
	StockDisabled    bool   `json:"stock_disabled"`
	StarterDisabled  bool   `json:"starter_disabled"`
	HomeActivity     string `json:"home_activity"`
	WaterOSIsHome    bool   `json:"wateros_is_home"`
}

// replaceSteps is the swap sequence. Order matters: the preferred home is recorded against the
// current candidate set, so it must be set after both disables or Android discards it.
func replaceSteps() []string {
	return []string{
		"pm disable-user --user 0 " + HomeStarter,
		"pm disable-user --user 0 " + StockLauncher,
		"cmd package set-home-activity " + WaterOSHome,
		"settings put global NF_SEARCH_PACKAGE " + WaterOSPackage,
		"settings put global FF_SEARCH_PACKAGE " + WaterOSPackage,
	}
}

// restoreSteps undoes replaceSteps: re-enable first, then hand Home back to Amazon.
func restoreSteps() []string {
	return []string{
		"pm enable " + StockLauncher,
		"pm enable " + HomeStarter,
		"cmd package set-home-activity " + StockHome,
		"settings put global NF_SEARCH_PACKAGE " + StockLauncher,
		"settings put global FF_SEARCH_PACKAGE " + StockLauncher,
	}
}

// homeComponent extracts the resolved component from `resolve-activity --brief` output
// (its last non-empty line, e.g. "com.medcy1.wateros.launcher/.MainActivity").
func homeComponent(out string) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r", "")), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// HomeStatus reports the current home owner and package states.
func (c *Cleaner) HomeStatus(ctx context.Context, serial string) (*HomeStatus, error) {
	st := &HomeStatus{}
	if out, err := c.client.Shell(ctx, serial, "pm path "+WaterOSPackage); err == nil && strings.Contains(out, "package:") {
		st.WaterOSInstalled = true
	}
	disabled, err := c.pkgMgr.ListDisabled(ctx, serial)
	if err != nil {
		return nil, err
	}
	st.StockDisabled = disabled[StockLauncher]
	st.StarterDisabled = disabled[HomeStarter]
	out, err := c.client.Shell(ctx, serial, resolveHomeCmd)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve home activity: %w", err)
	}
	st.HomeActivity = homeComponent(out)
	st.WaterOSIsHome = st.HomeActivity == WaterOSHome
	return st, nil
}

// ReplaceWithWaterOS makes WaterOS the only home screen and disables the stock launcher so it
// uses no RAM. Nothing is uninstalled; RestoreStockHome reverts every step. If Home does not
// resolve to WaterOS afterwards, the stock home is restored before returning the error.
func (c *Cleaner) ReplaceWithWaterOS(ctx context.Context, serial string) (*HomeStatus, error) {
	if out, err := c.client.Shell(ctx, serial, "pm path "+WaterOSPackage); err != nil || !strings.Contains(out, "package:") {
		return nil, fmt.Errorf("WaterOS Launcher is not installed: run 'waterstick install wateros-launcher' first")
	}
	for _, step := range replaceSteps() {
		if err := c.runStep(ctx, serial, step); err != nil {
			if isProtected(err) {
				err = fmt.Errorf("this Fire TV protects a system package, so WaterOS cannot replace the Amazon home here ('waterstick launcher clean' still works): %w", err)
			}
			return nil, c.rollback(ctx, serial, err)
		}
	}
	st, err := c.HomeStatus(ctx, serial)
	if err != nil {
		return nil, c.rollback(ctx, serial, err)
	}
	if !st.WaterOSIsHome {
		return nil, c.rollback(ctx, serial, fmt.Errorf("home resolved to %q instead of WaterOS", st.HomeActivity))
	}
	_, _ = c.client.Shell(ctx, serial, "input keyevent KEYCODE_HOME")
	return st, nil
}

// runStep runs one swap command. Some Fire OS commands report failure on stdout with exit code 0.
func (c *Cleaner) runStep(ctx context.Context, serial, step string) error {
	out, err := c.client.Shell(ctx, serial, step)
	if err == nil && (strings.Contains(strings.ToLower(out), "error") || strings.Contains(out, "Exception")) {
		err = fmt.Errorf("%s", strings.TrimSpace(out))
	}
	if err != nil {
		return fmt.Errorf("step %q failed: %w", step, err)
	}
	return nil
}

// isProtected reports Fire OS refusing to change a protected package's state.
func isProtected(err error) bool {
	return strings.Contains(err.Error(), "protected package")
}

// rollback restores the stock home after a failed swap and says whether that worked. It does not
// inherit ctx's deadline: a timed-out swap must still be undone.
func (c *Cleaner) rollback(ctx context.Context, serial string, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if _, err := c.RestoreStockHome(ctx, serial); err != nil {
		return fmt.Errorf("%w; restoring the stock home also failed: %v", cause, err)
	}
	return fmt.Errorf("%w; stock home restored", cause)
}

// RestoreStockHome re-enables the Amazon launcher and its home starter and gives Home back to it.
func (c *Cleaner) RestoreStockHome(ctx context.Context, serial string) (*HomeStatus, error) {
	var errs []string
	for _, step := range restoreSteps() {
		// A protected package can't have been disabled, so failing to enable it is harmless.
		if err := c.runStep(ctx, serial, step); err != nil && !isProtected(err) {
			errs = append(errs, err.Error())
		}
	}
	_, _ = c.client.Shell(ctx, serial, "input keyevent KEYCODE_HOME")
	st, err := c.HomeStatus(ctx, serial)
	if len(errs) > 0 {
		return st, fmt.Errorf("restore incomplete: %s", strings.Join(errs, "; "))
	}
	return st, err
}
