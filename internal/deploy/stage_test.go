package deploy_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tachyon-installer/internal/deploy"
)

func TestStagingArea_Lifecycle(t *testing.T) {
	stage, err := deploy.NewStagingArea()
	if err != nil {
		t.Fatalf("NewStagingArea failed: %v", err)
	}
	defer stage.Cleanup()

	if _, err := os.Stat(stage.Dir); os.IsNotExist(err) {
		t.Errorf("staging directory does not exist: %s", stage.Dir)
	}

	path, err := stage.WriteRunnerScript("tachyon-core", false)
	if err != nil {
		t.Fatalf("WriteRunnerScript failed: %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read runner script failed: %v", err)
	}

	strContent := string(content)
	if !strings.Contains(strContent, "opkg install --force-reinstall") {
		t.Errorf("expected opkg command in runner script for isAPK=false")
	}
	if !strings.Contains(strContent, "tachyon-core") {
		t.Errorf("expected selected engine in runner script")
	}

	// Verify cleanup
	dirPath := stage.Dir
	stage.Cleanup()
	if _, err := os.Stat(dirPath); !os.IsNotExist(err) {
		t.Errorf("staging directory was not removed after cleanup: %s", dirPath)
	}
}

func TestGenerateRunnerScript_APK(t *testing.T) {
	script := deploy.GenerateRunnerScript("tachyon-core", true, true)
	if !strings.Contains(script, "apk add --allow-untrusted") {
		t.Errorf("expected apk command in runner script for isAPK=true")
	}
	if !strings.Contains(script, "tachyon-core") {
		t.Errorf("expected tachyon-core engine configured")
	}
	if !strings.Contains(script, "zram-swap") {
		t.Errorf("expected zram-swap configuration in runner script when installZRAM=true")
	}
	if strings.Contains(script, "\r\n") {
		t.Errorf("expected UNIX LF line endings only")
	}
}

func TestVariantMarkerForEngine(t *testing.T) {
	cases := map[string]string{
		"tachyon-core":      "tachyon-core",
		"sing-box-extended": "tachyon-core",
		"sing-box":          "tachyon-core",
		"skip":              "",
	}
	for eng, want := range cases {
		if got := deploy.VariantMarkerForEngine(eng); got != want {
			t.Errorf("VariantMarkerForEngine(%q) = %q, want %q", eng, got, want)
		}
	}

	script := deploy.GenerateRunnerScript("tachyon-core", false)
	if !strings.Contains(script, `VARIANT_MARKER="tachyon-core"`) {
		t.Errorf("expected VARIANT_MARKER in runner script for tachyon-core")
	}
	if !strings.Contains(script, "/etc/tachyon/tachyon-core-variant") {
		t.Errorf("expected variant marker file write in runner script")
	}
}

func TestGenerateUninstallScript(t *testing.T) {
	apkScript := deploy.GenerateUninstallScript(true)
	if !strings.Contains(apkScript, "apk del") {
		t.Errorf("expected apk del in APK uninstall script")
	}

	opkgScript := deploy.GenerateUninstallScript(false)
	if !strings.Contains(opkgScript, "opkg remove") {
		t.Errorf("expected opkg remove in opkg uninstall script")
	}
	if !strings.Contains(opkgScript, "rm -rf /etc/config/tachyon") {
		t.Errorf("expected tachyon config cleanup in uninstall script")
	}
	if !strings.Contains(opkgScript, "TachyonKillSwitch") {
		t.Errorf("expected TachyonKillSwitch cleanup in uninstall script")
	}
	if !strings.Contains(opkgScript, "tachyon-launcher.json") {
		t.Errorf("expected Tachyon 2.0 launcher cleanup in uninstall script")
	}

	runner := deploy.GenerateRunnerScript("tachyon-core", true)
	if !strings.Contains(runner, "IS_TACHYON_V2") || !strings.Contains(runner, "backup-pre-2.0") {
		t.Errorf("expected Tachyon 2.0 detection and 1.x->2.0 migration in runner script")
	}
}

func TestGenerateRunnerScript_TachyonV2DetectionAndUCISafe(t *testing.T) {
	script := deploy.GenerateRunnerScript("tachyon-core", true)

	if !strings.Contains(script, `STAGE_DIR="/tmp/tachyon-install"`) {
		t.Errorf("expected STAGE_DIR definition in runner script")
	}
	if !strings.Contains(script, deploy.DetectTachyonV2ShellSnippet) {
		t.Errorf("expected DetectTachyonV2ShellSnippet in runner script")
	}
	if strings.Contains(script, "ls /tmp/tachyon-install/tachyon-*-v*.apk /tmp/tachyon-install/tachyon-*-v*.ipk") {
		t.Errorf("runner script must not combine .apk and .ipk globs in a single ls invocation")
	}
	if !strings.Contains(script, `uci -q set tachyon.settings.engine="tachyon-core" || true`) {
		t.Errorf("expected uci -q set tachyon.settings.engine to be guarded with || true")
	}
	if !strings.Contains(script, `uci -q set tachyon.settings.subscription_engine="core" || true`) {
		t.Errorf("expected uci -q set tachyon.settings.subscription_engine to be guarded with || true")
	}
}

func TestDetectTachyonV2ShellSnippet(t *testing.T) {
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found in PATH")
	}

	cases := []struct {
		name  string
		files []string
		want  string
	}{
		{
			name:  "apk_only_v2",
			files: []string{"tachyon-aarch64-v2.0.0.apk"},
			want:  "1",
		},
		{
			name:  "ipk_only_v2",
			files: []string{"tachyon-aarch64-v2.0.0.ipk"},
			want:  "1",
		},
		{
			name:  "v1_with_luci_app",
			files: []string{"luci-app-tachyon_1.8.9.ipk", "tachyon-aarch64-v1.8.9.ipk"},
			want:  "0",
		},
		{
			name:  "empty_dir",
			files: nil,
			want:  "0",
		},
	}

	script := "set -e\n" + deploy.DetectTachyonV2ShellSnippet + "\nprintf '%s' \"$IS_TACHYON_V2\"\n"

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, f), nil, 0644); err != nil {
					t.Fatalf("create fixture %s: %v", f, err)
				}
			}

			cmd := exec.Command(shPath, "-c", script)
			cmd.Env = append(os.Environ(), "STAGE_DIR="+filepath.ToSlash(dir))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("sh execution failed: %v (output: %q)", err, string(out))
			}
			if got := string(out); got != tc.want {
				t.Errorf("IS_TACHYON_V2 = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGenerateRunnerScriptWithEdition_LightAndFull(t *testing.T) {
	lightScript := deploy.GenerateRunnerScriptWithEdition("tachyon-core", "light", true)
	if !strings.Contains(lightScript, `EDITION="light"`) {
		t.Errorf("expected EDITION=\"light\" in light runner script")
	}
	if !strings.Contains(lightScript, "/etc/tachyon/tachyon-core-edition") {
		t.Errorf("expected /etc/tachyon/tachyon-core-edition write in runner script")
	}
	if !strings.Contains(lightScript, "/var/run/tachyon/tachyon-core-edition") {
		t.Errorf("expected /var/run/tachyon/tachyon-core-edition write in runner script")
	}
	if !strings.Contains(lightScript, "/tmp/tachyon-rs/component-update-checks") {
		t.Errorf("expected component-update-checks cache cleanup in runner script")
	}

	fullScript := deploy.GenerateRunnerScriptWithEdition("tachyon-core", "unknown", false)
	if !strings.Contains(fullScript, `EDITION="full"`) {
		t.Errorf("expected unknown edition to normalize to EDITION=\"full\"")
	}
}
